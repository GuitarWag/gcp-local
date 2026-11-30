import base64
import json
import time

import pytest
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


def test_sign_jwt_roundtrip(client):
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


def test_sign_blob_roundtrip(client):
    response = client.sign_blob(name=NAME, payload=b"top secret payload")

    assert response.key_id == KEY_ID
    assert isinstance(response.signed_blob, bytes)
    assert len(response.signed_blob) > 0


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


def test_sign_blob_empty_payload_rejected(client):
    with pytest.raises(GoogleAPICallError) as exc_info:
        client.sign_blob(name=NAME, payload=b"")

    err = exc_info.value
    assert err.code == 400
    assert err.response.json()["error"]["status"] == "INVALID_ARGUMENT"
