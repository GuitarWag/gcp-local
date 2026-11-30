import base64
import json
import time

import pytest
import requests
from google.api_core.exceptions import GoogleAPICallError


PROJECT = "local-project"
SERVICE_ACCOUNT = "test@x.iam.gserviceaccount.com"
NAME = f"projects/-/serviceAccounts/{SERVICE_ACCOUNT}"
KEY_ID = "gcp-local-key-1"


def _pad(s: str) -> str:
    return s + "=" * (-len(s) % 4)


@pytest.fixture
def client(emulator):
    # iamcredentials is served REST-only (no gRPC registration), so the
    # default gRPC transport hangs against the plain-HTTP emulator.
    from google.auth.credentials import AnonymousCredentials
    from google.cloud import iam_credentials_v1

    return iam_credentials_v1.IAMCredentialsClient(
        credentials=AnonymousCredentials(),
        transport="rest",
        client_options={"api_endpoint": f"http://{emulator['host']}"},
    )


def _jwks_public_key(host, kid):
    response = requests.get(f"http://{host}/computeMetadata/v1/jwks", timeout=10)
    assert response.status_code == 200
    jwks = response.json()
    key = next((k for k in jwks["keys"] if k["kid"] == kid), None)
    assert key is not None, f"JWKS has no key for kid {kid}"
    from cryptography.hazmat.primitives.asymmetric.rsa import RSAPublicNumbers
    from cryptography.hazmat.backends import default_backend

    n = int.from_bytes(base64.urlsafe_b64decode(_pad(key["n"])), "big")
    e = int.from_bytes(base64.urlsafe_b64decode(_pad(key["e"])), "big")
    return RSAPublicNumbers(e=e, n=n).public_key(default_backend())


def test_sign_jwt_roundtrip(client, emulator):
    payload = '{"sub":"user@example.com","iat":313435}'

    response = client.sign_jwt(name=NAME, payload=payload)

    assert response.key_id == KEY_ID
    parts = response.signed_jwt.split(".")
    assert len(parts) == 3

    header = json.loads(base64.urlsafe_b64decode(_pad(parts[0])))
    assert header["kid"] == KEY_ID
    assert header["alg"] == "RS256"

    # The payload is signed byte-for-byte, never re-serialized.
    decoded = base64.urlsafe_b64decode(_pad(parts[1])).decode()
    assert decoded == payload

    from cryptography.hazmat.primitives import hashes
    from cryptography.hazmat.primitives.asymmetric import padding

    pub = _jwks_public_key(emulator["host"], response.key_id)
    signing_input = f"{parts[0]}.{parts[1]}".encode()
    signature = base64.urlsafe_b64decode(_pad(parts[2]))
    pub.verify(signature, signing_input, padding.PKCS1v15(), hashes.SHA256())


def test_sign_blob_roundtrip(client, emulator):
    payload = b"top secret payload"
    response = client.sign_blob(name=NAME, payload=payload)

    assert response.key_id == KEY_ID
    assert isinstance(response.signed_blob, bytes)
    assert len(response.signed_blob) > 0

    from cryptography.hazmat.primitives import hashes
    from cryptography.hazmat.primitives.asymmetric import padding

    pub = _jwks_public_key(emulator["host"], response.key_id)
    pub.verify(response.signed_blob, payload, padding.PKCS1v15(), hashes.SHA256())


def test_sign_jwt_exp_in_past_rejected(client):
    payload = '{"sub":"user@example.com","exp":%d}' % (int(time.time()) - 3600)

    with pytest.raises(GoogleAPICallError) as exc_info:
        client.sign_jwt(name=NAME, payload=payload)

    err = exc_info.value
    assert err.code == 400
    assert err.response.json()["error"]["status"] == "INVALID_ARGUMENT"


def test_sign_jwt_exp_too_far_in_future_rejected(client):
    payload = '{"sub":"user@example.com","exp":%d}' % (int(time.time()) + 13 * 3600)

    with pytest.raises(GoogleAPICallError) as exc_info:
        client.sign_jwt(name=NAME, payload=payload)

    err = exc_info.value
    assert err.code == 400
    assert err.response.json()["error"]["status"] == "INVALID_ARGUMENT"


def test_sign_jwt_null_payload_rejected(client):
    with pytest.raises(GoogleAPICallError) as exc_info:
        client.sign_jwt(name=NAME, payload="null")

    err = exc_info.value
    assert err.code == 400
    assert err.response.json()["error"]["status"] == "INVALID_ARGUMENT"
    assert err.response.json()["error"]["message"] == "payload must be a JSON object"


def test_sign_blob_empty_payload_rejected(client):
    with pytest.raises(GoogleAPICallError) as exc_info:
        client.sign_blob(name=NAME, payload=b"")

    err = exc_info.value
    assert err.code == 400
    assert err.response.json()["error"]["status"] == "INVALID_ARGUMENT"
