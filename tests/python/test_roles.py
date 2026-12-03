"""Integration tests for custom roles (iam v1 projects.roles, roles) and
service-account disable/enable plus the iamcredentials signJwt refusal.

Uses the real googleapiclient discovery client with static_discovery=True
(works offline) and the google.cloud.iam_credentials_v1 REST client. The
conftest spins the emulator per session.
"""

import secrets

import pytest
import requests
from google.auth.credentials import AnonymousCredentials
from googleapiclient.discovery import build
from googleapiclient.errors import HttpError
from google.cloud.iam_credentials_v1 import IAMCredentialsClient
from google.api_core.exceptions import GoogleAPICallError

PROJECT = "local-project"
PERMS = ["resourcemanager.projects.get", "resourcemanager.projects.setIamPolicy"]


def _sfx() -> str:
    return secrets.token_hex(4)


def _role_id() -> str:
    return f"r{_sfx()}"


def _account_id() -> str:
    return f"acct{secrets.token_hex(3)}"


@pytest.fixture
def iam(emulator_url):
    return build(
        "iam",
        "v1",
        static_discovery=True,
        credentials=AnonymousCredentials(),
        client_options={"api_endpoint": emulator_url},
    )


@pytest.fixture
def cred_client(emulator):
    # iamcredentials is served REST-only (no gRPC), so the default gRPC
    # transport hangs against the plain-HTTP emulator.
    return IAMCredentialsClient(
        credentials=AnonymousCredentials(),
        transport="rest",
        client_options={"api_endpoint": f"http://{emulator['host']}"},
    )


def _parent() -> str:
    return f"projects/{PROJECT}"


def _create(iam, role_id, title="Test Role", description="A test role",
            stage="BETA", permissions=None):
    body = {
        "role": {
            "title": title,
            "description": description,
            "includedPermissions": list(PERMS if permissions is None else permissions),
            "stage": stage,
        },
        "roleId": role_id,
    }
    return iam.projects().roles().create(parent=_parent(), body=body).execute()


def _role_name(role_id):
    return f"{_parent()}/roles/{role_id}"


def _base_url(emulator):
    return f"http://{emulator['host']}"


def _create_account(emulator, account_id=None, display_name="Test SA"):
    account_id = account_id or _account_id()
    r = requests.post(
        f"{_base_url(emulator)}/v1/projects/{PROJECT}/serviceAccounts",
        json={
            "accountId": account_id,
            "serviceAccount": {"displayName": display_name},
        },
        timeout=10,
    )
    assert r.status_code == 200
    return r.json()


def _disable_account(emulator, email):
    return requests.post(
        f"{_base_url(emulator)}/v1/projects/{PROJECT}/serviceAccounts/{email}:disable",
        json={},
        timeout=10,
    )


def _enable_account(emulator, email):
    return requests.post(
        f"{_base_url(emulator)}/v1/projects/{PROJECT}/serviceAccounts/{email}:enable",
        json={},
        timeout=10,
    )


# --- custom roles: full round trip ------------------------------------------


def test_role_create_get_list_patch_delete_undelete(iam):
    role_id = _role_id()
    created = _create(iam, role_id)
    assert created["name"] == _role_name(role_id)
    assert created["title"] == "Test Role"
    assert created["description"] == "A test role"
    assert created["stage"] == "BETA"
    assert sorted(created["includedPermissions"]) == sorted(PERMS)
    assert created["etag"]

    fetched = iam.projects().roles().get(name=_role_name(role_id)).execute()
    assert fetched["title"] == "Test Role"
    assert "includedPermissions" in fetched

    listed = iam.projects().roles().list(parent=_parent()).execute()["roles"]
    entry = next(r for r in listed if r["name"] == _role_name(role_id))
    assert "includedPermissions" not in entry  # BASIC view default

    patched = iam.projects().roles().patch(
        name=_role_name(role_id),
        body={"title": "Patched Role", "description": "Patched description"},
        updateMask="title,description",
    ).execute()
    assert patched["title"] == "Patched Role"
    assert patched["description"] == "Patched description"
    assert patched["etag"] != created["etag"]
    # Unlisted fields survive the masked patch.
    assert sorted(patched["includedPermissions"]) == sorted(PERMS)

    assert iam.projects().roles().get(name=_role_name(role_id)).execute()[
        "description"
    ] == "Patched description"

    deleted = iam.projects().roles().delete(
        name=_role_name(role_id), etag=patched["etag"]
    ).execute()
    assert deleted["deleted"] is True
    deleted_etag = deleted["etag"]
    assert deleted_etag != patched["etag"]

    # Soft delete: hidden from the normal list, present with showDeleted.
    visible = iam.projects().roles().list(parent=_parent()).execute()["roles"]
    assert all(r["name"] != _role_name(role_id) for r in visible)

    show = iam.projects().roles().list(
        parent=_parent(), showDeleted=True
    ).execute()["roles"]
    entry = next(r for r in show if r["name"] == _role_name(role_id))
    assert entry["deleted"] is True

    undeleted = iam.projects().roles().undelete(
        name=_role_name(role_id), body={"etag": deleted_etag}
    ).execute()
    assert "deleted" not in undeleted
    assert undeleted["etag"] != deleted_etag

    back = iam.projects().roles().get(name=_role_name(role_id)).execute()
    assert "deleted" not in back


def test_stage_alpha_is_omitted(iam):
    role_id = _role_id()
    created = _create(iam, role_id, stage="ALPHA")
    assert "stage" not in created


def test_view_full_returns_included_permissions(iam):
    role_id = _role_id()
    _create(iam, role_id)
    listed = iam.projects().roles().list(
        parent=_parent(), view="FULL"
    ).execute()["roles"]
    entry = next(r for r in listed if r["name"] == _role_name(role_id))
    assert sorted(entry["includedPermissions"]) == sorted(PERMS)


def test_patch_without_mask_replaces_fields(iam):
    role_id = _role_id()
    _create(iam, role_id)
    patched = iam.projects().roles().patch(
        name=_role_name(role_id),
        body={"title": "Replaced", "includedPermissions": ["resourcemanager.projects.get"]},
    ).execute()
    assert patched["title"] == "Replaced"
    assert patched["includedPermissions"] == ["resourcemanager.projects.get"]
    assert "description" not in patched


def test_create_duplicate_role_id_rejected(iam):
    role_id = _role_id()
    _create(iam, role_id)
    with pytest.raises(HttpError) as exc:
        _create(iam, role_id)
    assert exc.value.resp.status == 409


def test_create_invalid_role_id_rejected(iam):
    for bad_id in ("ab", "bad:id", "bad-id"):
        with pytest.raises(HttpError) as exc:
            _create(iam, bad_id)
        assert exc.value.resp.status == 400


def test_mixed_case_role_id_accepted(iam):
    role_id = f"myCustomRole_{secrets.token_hex(3)}"
    created = _create(iam, role_id)
    assert created["name"] == _role_name(role_id)

    fetched = iam.projects().roles().get(name=_role_name(role_id)).execute()
    assert fetched["title"] == "Test Role"


def test_invalid_role_id_raw_response_status(emulator):
    base = f"{_base_url(emulator)}/v1/projects/{PROJECT}/roles"
    for bad_id in ("bad-id", "ab"):
        r = requests.post(
            base,
            json={"roleId": bad_id, "role": {"title": "x"}},
            timeout=10,
        )
        assert r.status_code == 400
        assert r.json()["error"]["status"] == "INVALID_ARGUMENT"


def test_create_validation_errors_rejected(iam):
    with pytest.raises(HttpError) as exc:
        _create(iam, _role_id(), title="x" * 101)
    assert exc.value.resp.status == 400

    with pytest.raises(HttpError) as exc:
        _create(iam, _role_id(), description="x" * 301)
    assert exc.value.resp.status == 400

    with pytest.raises(HttpError) as exc:
        _create(iam, _role_id(), permissions=["resourcemanager.projects.*"])
    assert exc.value.resp.status == 400


def test_reuse_of_deleted_role_id_rejected(iam):
    role_id = _role_id()
    created = _create(iam, role_id)
    iam.projects().roles().delete(
        name=_role_name(role_id), etag=created["etag"]
    ).execute()
    with pytest.raises(HttpError) as exc:
        _create(iam, role_id)
    assert exc.value.resp.status == 409


def test_get_unknown_role_404(iam):
    with pytest.raises(HttpError) as exc:
        iam.projects().roles().get(name=_role_name(_role_id())).execute()
    assert exc.value.resp.status == 404


def test_patch_delete_undelete_error_paths(iam, emulator):
    role_id = _role_id()
    created = _create(iam, role_id)

    # Patch with a stale etag → 409 (patch has no etag param in the
    # discovery doc, so this goes through raw REST)
    r = requests.patch(
        f"{_base_url(emulator)}/v1/projects/{PROJECT}/roles/{role_id}"
        "?etag=stale-etag&updateMask=title",
        json={"title": "New"},
        timeout=10,
    )
    assert r.status_code == 409

    # Undelete of an active role → 409
    with pytest.raises(HttpError) as exc:
        iam.projects().roles().undelete(
            name=_role_name(role_id), body={"etag": created["etag"]}
        ).execute()
    assert exc.value.resp.status == 409

    # Delete with a stale etag → 409
    with pytest.raises(HttpError) as exc:
        iam.projects().roles().delete(
            name=_role_name(role_id), etag="stale-etag"
        ).execute()
    assert exc.value.resp.status == 409

    # Correct delete → then patch / delete / undelete rejected
    deleted = iam.projects().roles().delete(
        name=_role_name(role_id), etag=created["etag"]
    ).execute()
    with pytest.raises(HttpError) as exc:
        iam.projects().roles().patch(
            name=_role_name(role_id), body={"title": "New"}, updateMask="title"
        ).execute()
    assert exc.value.resp.status == 409

    with pytest.raises(HttpError) as exc:
        iam.projects().roles().delete(
            name=_role_name(role_id), etag=deleted["etag"]
        ).execute()
    assert exc.value.resp.status == 409

    # Undelete with a stale etag → 409
    with pytest.raises(HttpError) as exc:
        iam.projects().roles().undelete(
            name=_role_name(role_id), body={"etag": "stale-etag"}
        ).execute()
    assert exc.value.resp.status == 409


def test_patch_unknown_update_mask_field_rejected(iam):
    role_id = _role_id()
    _create(iam, role_id)
    with pytest.raises(HttpError) as exc:
        iam.projects().roles().patch(
            name=_role_name(role_id),
            body={"title": "New"},
            updateMask="notAField",
        ).execute()
    assert exc.value.resp.status == 400


# --- predefined roles ---------------------------------------------------------


def test_predefined_roles_get(iam):
    got = iam.roles().get(name="roles/owner").execute()
    assert got["name"] == "roles/owner"
    assert got["title"] == "Project Owner"
    assert got["stage"] == "GA"
    assert "includedPermissions" in got

    with pytest.raises(HttpError) as exc:
        iam.roles().get(name="roles/does-not-exist").execute()
    assert exc.value.resp.status == 404


def test_predefined_roles_list(iam):
    listed = iam.roles().list(parent="").execute()
    roles = listed["roles"]
    names = [r["name"] for r in roles]
    assert "roles/owner" in names
    assert "roles/viewer" in names
    # BASIC view: includedPermissions omitted
    assert all("includedPermissions" not in r for r in roles)

    full = iam.roles().list(parent="", view="FULL").execute()
    assert all("includedPermissions" in r for r in full["roles"])


def test_query_grantable_roles(iam):
    result = iam.roles().queryGrantableRoles(
        body={"fullResourceName": _parent()}
    ).execute()
    roles = result["roles"]
    names = [r["name"] for r in roles]
    assert "roles/owner" in names
    assert all("includedPermissions" not in r for r in roles)

    full = iam.roles().queryGrantableRoles(
        body={"fullResourceName": _parent(), "view": "FULL"}
    ).execute()
    assert all("includedPermissions" in r for r in full["roles"])

    with pytest.raises(HttpError) as exc:
        iam.roles().queryGrantableRoles(body={}).execute()
    assert exc.value.resp.status == 400

    with pytest.raises(HttpError) as exc:
        iam.roles().queryGrantableRoles(body={"fullResourceName": ""}).execute()
    assert exc.value.resp.status == 400


def test_query_grantable_roles_pagination(iam):
    page = iam.roles().queryGrantableRoles(
        body={"fullResourceName": _parent(), "pageSize": 2}
    ).execute()
    assert len(page["roles"]) == 2
    assert page.get("nextPageToken")


# --- service-account disable/enable + iamcredentials -------------------------


def test_disable_enable_roundtrip_and_sign_jwt_refusal(cred_client, emulator):
    created = _create_account(emulator)
    email = created["email"]
    name = f"projects/-/serviceAccounts/{email}"
    payload = '{"sub":"user@example.com","iat":313435}'

    # Unknown-account disable via a concrete project → 404
    r = requests.post(
        f"{_base_url(emulator)}/v1/projects/{PROJECT}/serviceAccounts/ghost@{PROJECT}.iam.gserviceaccount.com:disable",
        json={},
        timeout=10,
    )
    assert r.status_code == 404

    # Unknown-account disable via the "-" wildcard → 403
    r = requests.post(
        f"{_base_url(emulator)}/v1/projects/-/serviceAccounts/ghost@{PROJECT}.iam.gserviceaccount.com:disable",
        json={},
        timeout=10,
    )
    assert r.status_code == 403

    # Disable → empty 200 body
    r = _disable_account(emulator, email)
    assert r.status_code == 200
    assert r.json() == {}

    # Idempotent: disable again → 200 no-op
    r = _disable_account(emulator, email)
    assert r.status_code == 200

    # signJwt on a disabled account → 404 NOT_FOUND
    with pytest.raises(GoogleAPICallError) as exc:
        cred_client.sign_jwt(name=name, payload=payload)
    assert exc.value.code == 404
    assert exc.value.response.json()["error"]["message"] == "Account disabled"

    # Re-enable → signJwt 200
    r = _enable_account(emulator, email)
    assert r.status_code == 200
    assert r.json() == {}

    resp = cred_client.sign_jwt(name=name, payload=payload)
    assert resp.key_id
    assert resp.signed_jwt


def test_disable_enable_unknown_account_concrete_project(cred_client, emulator):
    email = f"ghost-{secrets.token_hex(3)}@{PROJECT}.iam.gserviceaccount.com"
    r = _disable_account(emulator, email)
    assert r.status_code == 404

    r = _enable_account(emulator, email)
    assert r.status_code == 404
