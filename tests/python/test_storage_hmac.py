import requests
import pytest
from google.cloud.exceptions import NotFound


PROJECT = "local-project"
HMAC_BASE = f"/storage/v1/projects/{PROJECT}/hmacKeys"


def test_create_hmac_key_returns_active_metadata_and_secret(storage_client, emulator_url):
    email = "sa-create@test.iam.gserviceaccount.com"
    hmac_key, secret = storage_client.create_hmac_key(email)

    assert hmac_key.state == "ACTIVE"
    assert hmac_key.service_account_email == email
    assert hmac_key.access_id
    assert secret

    # The secret is returned only at create time.
    resp = requests.get(f"{emulator_url}{HMAC_BASE}/{hmac_key.access_id}")
    assert resp.status_code == 200
    assert "secret" not in resp.json()


def test_list_hmac_keys_filters_and_omits_deleted(storage_client):
    email = "sa-list@test.iam.gserviceaccount.com"
    other = "sa-list-other@test.iam.gserviceaccount.com"
    key_mine, _ = storage_client.create_hmac_key(email)
    key_other, _ = storage_client.create_hmac_key(other)

    all_ids = {k.access_id for k in storage_client.list_hmac_keys()}
    assert key_mine.access_id in all_ids
    assert key_other.access_id in all_ids

    filtered = {
        k.access_id
        for k in storage_client.list_hmac_keys(service_account_email=email)
    }
    assert key_mine.access_id in filtered
    assert key_other.access_id not in filtered

    # The default list omits a deleted key.
    key_other.state = "INACTIVE"
    key_other.update()
    key_other.delete()
    after = {k.access_id for k in storage_client.list_hmac_keys()}
    assert key_other.access_id not in after
    assert key_mine.access_id in after


def test_get_hmac_key_metadata_has_no_secret(storage_client):
    email = "sa-get@test.iam.gserviceaccount.com"
    hmac_key, _ = storage_client.create_hmac_key(email)

    meta = storage_client.get_hmac_key_metadata(hmac_key.access_id)
    assert meta.access_id == hmac_key.access_id
    assert meta.state == "ACTIVE"
    assert meta.service_account_email == email
    assert "secret" not in meta._properties


def test_hmac_key_lifecycle_update_and_delete(storage_client):
    email = "sa-lifecycle@test.iam.gserviceaccount.com"
    hmac_key, _ = storage_client.create_hmac_key(email)

    hmac_key.state = "INACTIVE"
    hmac_key.update()
    assert hmac_key.state == "INACTIVE"

    refetched = storage_client.get_hmac_key_metadata(hmac_key.access_id)
    assert refetched.state == "INACTIVE"

    refetched.state = "ACTIVE"
    refetched.update()
    assert refetched.state == "ACTIVE"

    refetched.delete()
    with pytest.raises(NotFound):
        storage_client.get_hmac_key_metadata(hmac_key.access_id)


def test_get_service_account_email(storage_client):
    email = storage_client.get_service_account_email()
    assert email == f"gcp-local@{PROJECT}.iam.gserviceaccount.com"


def test_error_paths_raw_http(emulator_url):
    # Create without a service account email.
    resp = requests.post(
        f"{emulator_url}{HMAC_BASE}", params={"serviceAccountEmail": ""}
    )
    assert resp.status_code == 400

    # Get, delete, and update an unknown access id.
    unknown = f"{emulator_url}{HMAC_BASE}/unknown"
    assert requests.get(unknown).status_code == 404
    assert requests.delete(unknown).status_code == 404
    # State validation runs before the key lookup, so a bad state is 400.
    put_resp = requests.put(unknown, json={"state": "BOGUS"})
    assert put_resp.status_code == 400
