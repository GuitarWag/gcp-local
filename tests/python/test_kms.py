import base64
import hashlib

import pytest
import requests

from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec, padding
from cryptography.hazmat.primitives.asymmetric.utils import Prehashed


PROJECT = "local-project"


def test_kms_encrypt_decrypt_roundtrip(emulator_url):
    base = f"{emulator_url}/v1/projects/{PROJECT}/locations/us/keyRings"

    r = requests.post(f"{base}?keyRingId=py-ring")
    assert r.status_code == 200, r.text

    r = requests.post(
        f"{base}/py-ring/cryptoKeys?cryptoKeyId=py-key",
        json={"purpose": "ENCRYPT_DECRYPT"},
    )
    assert r.status_code == 200

    plain = base64.b64encode(b"top secret py").decode()
    r = requests.post(f"{base}/py-ring/cryptoKeys/py-key:encrypt", json={"plaintext": plain})
    assert r.status_code == 200
    ct = r.json()["ciphertext"]

    r = requests.post(f"{base}/py-ring/cryptoKeys/py-key:decrypt", json={"ciphertext": ct})
    assert r.status_code == 200
    assert base64.b64decode(r.json()["plaintext"]) == b"top secret py"


def test_kms_tampered_ciphertext_rejected(emulator_url):
    base = f"{emulator_url}/v1/projects/{PROJECT}/locations/us/keyRings"
    requests.post(f"{base}?keyRingId=py-tamper")
    requests.post(f"{base}/py-tamper/cryptoKeys?cryptoKeyId=k", json={})
    r = requests.post(
        f"{base}/py-tamper/cryptoKeys/k:encrypt",
        json={"plaintext": base64.b64encode(b"x").decode()},
    )
    ct = base64.b64decode(r.json()["ciphertext"])
    tampered = base64.b64encode(ct[:-1] + bytes([ct[-1] ^ 0xFF])).decode()
    r = requests.post(
        f"{base}/py-tamper/cryptoKeys/k:decrypt",
        json={"ciphertext": tampered},
    )
    assert r.status_code != 200


# --- SDK-backed tests -------------------------------------------------------
#
# The google-cloud-kms REST transport hardcodes rest_numeric_enums=True, so it
# sends "$alt=json;enum-encoding=int" and numeric enum values in request
# bodies. The real KMS API accepts both encodings (see the discovery doc, the
# algorithm/state/purpose enums are type string with named enum values). These
# tests use the real SDK client; enum values come from the SDK's own enum
# descriptors, so the mapping stays correct when the SDK updates.


@pytest.fixture(scope="module")
def kms_client(emulator):
    from google.auth.credentials import AnonymousCredentials
    from google.cloud import kms

    return kms.KeyManagementServiceClient(
        credentials=AnonymousCredentials(),
        client_options={"api_endpoint": f"http://{emulator['host']}"},
        transport="rest",
    )


def _algorithm_num(name):
    from google.cloud.kms_v1.types import resources

    return resources.CryptoKeyVersion.CryptoKeyVersionAlgorithm[name].value


def _purpose_num(name):
    from google.cloud.kms_v1.types import resources

    return resources.CryptoKey.CryptoKeyPurpose[name].value


def _sdk_key(kms_client, ring_id, key_id, purpose):
    loc = kms_client.common_location_path(PROJECT, "us")
    kms_client.create_key_ring(request={"parent": loc, "key_ring_id": ring_id})
    return kms_client.create_crypto_key(request={
        "parent": f"{loc}/keyRings/{ring_id}",
        "crypto_key_id": key_id,
        "crypto_key": {"purpose": _purpose_num(purpose)},
    })


def _sdk_version(kms_client, key_name, algorithm):
    return kms_client.create_crypto_key_version(request={
        "parent": key_name,
        "crypto_key_version": {"algorithm": _algorithm_num(algorithm)},
    })


def test_kms_sdk_list_crypto_key_versions(kms_client):
    key = _sdk_key(kms_client, "py-sdk-list", "list-key", "ASYMMETRIC_SIGN")
    v1 = _sdk_version(kms_client, key.name, "EC_SIGN_P256_SHA256")
    v2 = _sdk_version(kms_client, key.name, "EC_SIGN_P384_SHA384")

    versions = list(kms_client.list_crypto_key_versions(request={"parent": key.name}))
    names = [v.name for v in versions]
    assert v1.name in names and v2.name in names


def test_kms_sdk_ec_sign_verify_roundtrip(kms_client):
    key = _sdk_key(kms_client, "py-sdk-ec", "ec-key", "ASYMMETRIC_SIGN")
    ver = _sdk_version(kms_client, key.name, "EC_SIGN_P256_SHA256")

    data = b"payload to sign"
    digest = hashlib.sha256(data).digest()
    resp = kms_client.asymmetric_sign(request={
        "name": ver.name,
        "digest": {"sha256": base64.b64encode(digest).decode()},
    })
    sig = resp.signature

    # Verify the signature locally against the public key from get_public_key.
    pub = kms_client.get_public_key(request={"name": ver.name})
    assert pub.pem.startswith("-----BEGIN PUBLIC KEY-----")
    pub_key = serialization.load_pem_public_key(pub.pem.encode())
    # The digest path signs the caller's digest directly, so the local verify
    # uses Prehashed.
    pub_key.verify(sig, digest, ec.ECDSA(Prehashed(hashes.SHA256())))

    # A wrong digest must not verify.
    with pytest.raises(Exception):
        pub_key.verify(sig, hashlib.sha256(b"other").digest(), ec.ECDSA(Prehashed(hashes.SHA256())))


def test_kms_sdk_rsa_asymmetric_decrypt_roundtrip(kms_client):
    key = _sdk_key(kms_client, "py-sdk-rsa", "rsa-key", "ASYMMETRIC_DECRYPT")
    ver = _sdk_version(kms_client, key.name, "RSA_DECRYPT_OAEP_4096_SHA256")

    pub = kms_client.get_public_key(request={"name": ver.name})
    pub_key = serialization.load_pem_public_key(pub.pem.encode())

    plaintext = b"rsa roundtrip payload"
    ct = pub_key.encrypt(
        plaintext,
        padding.OAEP(
            mgf=padding.MGF1(algorithm=hashes.SHA256()),
            algorithm=hashes.SHA256(),
            label=None,
        ),
    )
    resp = kms_client.asymmetric_decrypt(request={
        "name": ver.name,
        "ciphertext": base64.b64encode(ct).decode(),
    })
    assert resp.plaintext == plaintext


def test_kms_sdk_mac_sign_verify_roundtrip(kms_client):
    key = _sdk_key(kms_client, "py-sdk-mac", "mac-key", "MAC")
    ver = _sdk_version(kms_client, key.name, "HMAC_SHA256")

    data = b"mac payload"
    resp = kms_client.mac_sign(request={
        "name": ver.name,
        "data": base64.b64encode(data).decode(),
    })
    tag = resp.mac
    assert len(tag) == 32

    ok = kms_client.mac_verify(request={
        "name": ver.name,
        "data": base64.b64encode(data).decode(),
        "mac": resp.mac,
    })
    assert ok.success is True

    bad = kms_client.mac_verify(request={
        "name": ver.name,
        "data": base64.b64encode(b"tampered").decode(),
        "mac": resp.mac,
    })
    assert bad.success is False


def test_kms_sdk_sign_accepts_raw_data_path(kms_client):
    key = _sdk_key(kms_client, "py-sdk-data", "data-key", "ASYMMETRIC_SIGN")
    ver = _sdk_version(kms_client, key.name, "EC_SIGN_P256_SHA256")

    data = b"raw data sign"
    resp = kms_client.asymmetric_sign(request={
        "name": ver.name,
        "data": base64.b64encode(data).decode(),
    })
    assert resp.signature

    pub = kms_client.get_public_key(request={"name": ver.name})
    pub_key = serialization.load_pem_public_key(pub.pem.encode())
    # The data path hashes the data with the algorithm's hash before signing.
    pub_key.verify(
        resp.signature,
        data,
        ec.ECDSA(hashes.SHA256()),
    )
