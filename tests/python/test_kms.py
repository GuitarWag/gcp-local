import base64
import requests

from google.auth.credentials import AnonymousCredentials
from google.cloud.kms import KeyManagementServiceClient
from google.cloud.kms_v1.types import CryptoKey, CryptoKeyVersion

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


SDK_PARENT = f"projects/{PROJECT}/locations/us-central1"


def _kms_sdk_client(emulator_url):
    return KeyManagementServiceClient(
        credentials=AnonymousCredentials(),
        client_options={"api_endpoint": emulator_url},
        transport="rest",
    )


def _create_mac_version(client, ring_id, key_id):
    ring = client.create_key_ring(
        request={"parent": SDK_PARENT, "key_ring_id": ring_id}
    )
    key = client.create_crypto_key(
        request={
            "parent": ring.name,
            "crypto_key_id": key_id,
            "crypto_key": {"purpose": "MAC"},
        }
    )
    version = client.create_crypto_key_version(
        request={
            "parent": key.name,
            "crypto_key_version": {"algorithm": "HMAC_SHA256"},
        }
    )
    return key, version


def test_kms_sdk_mac_create_version(emulator_url):
    client = _kms_sdk_client(emulator_url)
    key, version = _create_mac_version(client, "py-sdk-create-ring", "py-sdk-create-mac")

    assert key.purpose == CryptoKey.CryptoKeyPurpose.MAC
    assert version.algorithm == CryptoKeyVersion.CryptoKeyVersionAlgorithm.HMAC_SHA256


def test_kms_sdk_mac_sign(emulator_url):
    client = _kms_sdk_client(emulator_url)
    _, version = _create_mac_version(client, "py-sdk-sign-ring", "py-sdk-sign-mac")

    sign = client.mac_sign(
        request={"name": version.name, "data": b"mac payload py"}
    )

    assert isinstance(sign.mac, bytes)
    assert len(sign.mac) == 32


def test_kms_sdk_mac_verify(emulator_url):
    client = _kms_sdk_client(emulator_url)
    _, version = _create_mac_version(client, "py-sdk-verify-ring", "py-sdk-verify-mac")

    data = b"mac payload py"
    sign = client.mac_sign(request={"name": version.name, "data": data})
    verify = client.mac_verify(
        request={"name": version.name, "data": data, "mac": sign.mac}
    )

    assert verify.success is True


def test_kms_sdk_mac_verify_tampered(emulator_url):
    client = _kms_sdk_client(emulator_url)
    _, version = _create_mac_version(client, "py-sdk-tamper-ring", "py-sdk-tamper-mac")

    data = b"mac payload py"
    sign = client.mac_sign(request={"name": version.name, "data": data})
    tampered = bytearray(sign.mac)
    tampered[0] ^= 0xFF

    verify = client.mac_verify(
        request={"name": version.name, "data": data, "mac": bytes(tampered)}
    )

    assert verify.success is False
