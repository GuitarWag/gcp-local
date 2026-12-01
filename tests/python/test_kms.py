import base64
import hashlib

import pytest
import requests

from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec, padding
from cryptography.hazmat.primitives.asymmetric.utils import Prehashed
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


def test_kms_sdk_list_crypto_key_versions(emulator_url):
    client = _kms_sdk_client(emulator_url)
    ring = client.create_key_ring(
        request={"parent": SDK_PARENT, "key_ring_id": "py-sdk-list-ring"}
    )
    key = client.create_crypto_key(
        request={
            "parent": ring.name,
            "crypto_key_id": "list-key",
            "crypto_key": {"purpose": "ASYMMETRIC_SIGN"},
        }
    )
    v1 = client.create_crypto_key_version(
        request={
            "parent": key.name,
            "crypto_key_version": {"algorithm": "EC_SIGN_P256_SHA256"},
        }
    )
    v2 = client.create_crypto_key_version(
        request={
            "parent": key.name,
            "crypto_key_version": {"algorithm": "EC_SIGN_P384_SHA384"},
        }
    )

    versions = list(client.list_crypto_key_versions(request={"parent": key.name}))
    names = [v.name for v in versions]
    assert v1.name in names and v2.name in names


def test_kms_sdk_ec_sign_verify_roundtrip(emulator_url):
    client = _kms_sdk_client(emulator_url)
    ring = client.create_key_ring(
        request={"parent": SDK_PARENT, "key_ring_id": "py-sdk-ec-ring"}
    )
    key = client.create_crypto_key(
        request={
            "parent": ring.name,
            "crypto_key_id": "ec-key",
            "crypto_key": {"purpose": "ASYMMETRIC_SIGN"},
        }
    )
    version = client.create_crypto_key_version(
        request={
            "parent": key.name,
            "crypto_key_version": {"algorithm": "EC_SIGN_P256_SHA256"},
        }
    )

    data = b"payload to sign"
    digest = hashlib.sha256(data).digest()
    resp = client.asymmetric_sign(
        request={
            "name": version.name,
            "digest": {"sha256": base64.b64encode(digest).decode()},
        }
    )
    sig = resp.signature

    # Verify the signature locally against the public key from get_public_key.
    pub = client.get_public_key(request={"name": version.name})
    assert pub.pem.startswith("-----BEGIN PUBLIC KEY-----")
    pub_key = serialization.load_pem_public_key(pub.pem.encode())
    # The digest path signs the caller's digest directly, so the local verify
    # uses Prehashed.
    pub_key.verify(sig, digest, ec.ECDSA(Prehashed(hashes.SHA256())))

    # A wrong digest must not verify.
    with pytest.raises(Exception):
        pub_key.verify(
            sig, hashlib.sha256(b"other").digest(), ec.ECDSA(Prehashed(hashes.SHA256()))
        )


def test_kms_sdk_rsa_asymmetric_decrypt_roundtrip(emulator_url):
    client = _kms_sdk_client(emulator_url)
    ring = client.create_key_ring(
        request={"parent": SDK_PARENT, "key_ring_id": "py-sdk-rsa-ring"}
    )
    key = client.create_crypto_key(
        request={
            "parent": ring.name,
            "crypto_key_id": "rsa-key",
            "crypto_key": {"purpose": "ASYMMETRIC_DECRYPT"},
        }
    )
    version = client.create_crypto_key_version(
        request={
            "parent": key.name,
            "crypto_key_version": {"algorithm": "RSA_DECRYPT_OAEP_4096_SHA256"},
        }
    )

    pub = client.get_public_key(request={"name": version.name})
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
    resp = client.asymmetric_decrypt(
        request={
            "name": version.name,
            "ciphertext": base64.b64encode(ct).decode(),
        }
    )
    assert resp.plaintext == plaintext


def test_kms_sdk_sign_accepts_raw_data_path(emulator_url):
    client = _kms_sdk_client(emulator_url)
    ring = client.create_key_ring(
        request={"parent": SDK_PARENT, "key_ring_id": "py-sdk-data-ring"}
    )
    key = client.create_crypto_key(
        request={
            "parent": ring.name,
            "crypto_key_id": "data-key",
            "crypto_key": {"purpose": "ASYMMETRIC_SIGN"},
        }
    )
    version = client.create_crypto_key_version(
        request={
            "parent": key.name,
            "crypto_key_version": {"algorithm": "EC_SIGN_P256_SHA256"},
        }
    )

    data = b"raw data sign"
    resp = client.asymmetric_sign(
        request={
            "name": version.name,
            "data": base64.b64encode(data).decode(),
        }
    )
    assert resp.signature

    pub = client.get_public_key(request={"name": version.name})
    pub_key = serialization.load_pem_public_key(pub.pem.encode())
    # The data path hashes the data with the algorithm's hash before signing.
    pub_key.verify(resp.signature, data, ec.ECDSA(hashes.SHA256()))
