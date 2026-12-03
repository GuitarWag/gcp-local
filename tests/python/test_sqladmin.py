"""Integration tests for the sqladmin v1beta4 REST surface."""

import hashlib

import pytest
from google.auth.credentials import AnonymousCredentials
from googleapiclient.discovery import build
from googleapiclient.errors import HttpError

import requests

PROJECT = "local-project"


@pytest.fixture
def sqladmin(emulator_url):
    client = build(
        "sqladmin",
        "v1beta4",
        static_discovery=True,
        credentials=AnonymousCredentials(),
        client_options={"api_endpoint": emulator_url},
    )
    yield client


def make_instance(client, name):
    client.instances().insert(
        project=PROJECT, body={"name": name, "databaseVersion": "POSTGRES_15"}
    ).execute()


def insert_database(client, instance, name, charset="UTF8", collation="en_US.utf8"):
    return (
        client.databases()
        .insert(
            project=PROJECT,
            instance=instance,
            body={"name": name, "charset": charset, "collation": collation},
        )
        .execute()
    )


def test_database_insert_returns_create_operation(sqladmin):
    make_instance(sqladmin, "pydb-op")
    op = insert_database(sqladmin, "pydb-op", "app-db")
    assert op["kind"] == "sql#operation"
    assert op["status"] == "DONE"
    assert op["operationType"] == "CREATE_DATABASE"
    assert op["name"] == op["name"].strip()
    assert op["name"].startswith(f"projects/{PROJECT}/operations/op-")
    assert op["targetId"] == "app-db"
    assert op["targetProject"] == PROJECT
    assert op["targetLink"].endswith(
        f"/sql/v1beta4/projects/{PROJECT}/instances/pydb-op/databases/app-db"
    )
    assert op["insertTime"]
    assert op["startTime"]
    assert op["endTime"]
    assert op["user"]
    assert op["selfLink"].startswith("http://")


def test_database_get_fields(sqladmin):
    make_instance(sqladmin, "pydb-get")
    insert_database(sqladmin, "pydb-get", "app-db")
    db = sqladmin.databases().get(
        project=PROJECT, instance="pydb-get", database="app-db"
    ).execute()
    assert db["kind"] == "sql#database"
    assert db["name"] == "app-db"
    assert db["charset"] == "UTF8"
    assert db["collation"] == "en_US.utf8"
    assert db["project"] == PROJECT
    assert db["instance"] == "pydb-get"
    assert db["selfLink"].endswith(
        f"/sql/v1beta4/projects/{PROJECT}/instances/pydb-get/databases/app-db"
    )


def test_database_list_sorted_and_empty(sqladmin):
    make_instance(sqladmin, "pydb-list")
    insert_database(sqladmin, "pydb-list", "zeta")
    insert_database(sqladmin, "pydb-list", "alpha")
    insert_database(sqladmin, "pydb-list", "mid")
    result = sqladmin.databases().list(
        project=PROJECT, instance="pydb-list"
    ).execute()
    assert result["kind"] == "sql#databasesList"
    names = [db["name"] for db in result["items"]]
    assert names == ["alpha", "mid", "zeta"]

    make_instance(sqladmin, "pydb-list-empty")
    result = sqladmin.databases().list(
        project=PROJECT, instance="pydb-list-empty"
    ).execute()
    assert result["kind"] == "sql#databasesList"
    assert result["items"] == []


def test_duplicate_database_insert_conflict(sqladmin):
    make_instance(sqladmin, "pydb-dup")
    insert_database(sqladmin, "pydb-dup", "app-db")
    with pytest.raises(HttpError) as exc:
        insert_database(sqladmin, "pydb-dup", "app-db")
    assert exc.value.resp.status == 409


def test_insert_database_without_name_bad_request(sqladmin):
    make_instance(sqladmin, "pydb-noname")
    with pytest.raises(HttpError) as exc:
        sqladmin.databases().insert(
            project=PROJECT, instance="pydb-noname", body={"charset": "UTF8"}
        ).execute()
    assert exc.value.resp.status == 400


def test_update_replaces_charset_and_collation(sqladmin):
    make_instance(sqladmin, "pydb-update")
    insert_database(sqladmin, "pydb-update", "app-db")
    op = (
        sqladmin.databases()
        .update(
            project=PROJECT,
            instance="pydb-update",
            database="app-db",
            body={
                "name": "app-db",
                "charset": "LATIN1",
                "collation": "sv_SE.utf8",
            },
        )
        .execute()
    )
    assert op["operationType"] == "UPDATE_DATABASE"
    assert op["status"] == "DONE"
    db = sqladmin.databases().get(
        project=PROJECT, instance="pydb-update", database="app-db"
    ).execute()
    assert db["charset"] == "LATIN1"
    assert db["collation"] == "sv_SE.utf8"
    assert db["name"] == "app-db"


def test_patch_merges_only_carried_fields(sqladmin):
    make_instance(sqladmin, "pydb-patch")
    insert_database(sqladmin, "pydb-patch", "app-db")
    op = (
        sqladmin.databases()
        .patch(
            project=PROJECT,
            instance="pydb-patch",
            database="app-db",
            body={"charset": "UTF8"},
        )
        .execute()
    )
    assert op["operationType"] == "UPDATE_DATABASE"
    db = sqladmin.databases().get(
        project=PROJECT, instance="pydb-patch", database="app-db"
    ).execute()
    assert db["charset"] == "UTF8"
    assert db["collation"] == "en_US.utf8"


def test_database_delete_then_reusable_name(sqladmin):
    make_instance(sqladmin, "pydb-del")
    insert_database(sqladmin, "pydb-del", "app-db")
    op = (
        sqladmin.databases()
        .delete(project=PROJECT, instance="pydb-del", database="app-db")
        .execute()
    )
    assert op["operationType"] == "DELETE_DATABASE"
    assert op["status"] == "DONE"
    with pytest.raises(HttpError) as exc:
        sqladmin.databases().get(
            project=PROJECT, instance="pydb-del", database="app-db"
        ).execute()
    assert exc.value.resp.status == 404
    result = sqladmin.databases().list(
        project=PROJECT, instance="pydb-del"
    ).execute()
    assert result["items"] == []
    op = insert_database(sqladmin, "pydb-del", "app-db", charset="LATIN1")
    assert op["operationType"] == "CREATE_DATABASE"
    db = sqladmin.databases().get(
        project=PROJECT, instance="pydb-del", database="app-db"
    ).execute()
    assert db["charset"] == "LATIN1"


def test_unknown_database_errors(sqladmin):
    make_instance(sqladmin, "pydb-unknowndb")
    with pytest.raises(HttpError) as exc:
        sqladmin.databases().get(
            project=PROJECT, instance="pydb-unknowndb", database="nope"
        ).execute()
    assert exc.value.resp.status == 404
    with pytest.raises(HttpError) as exc:
        sqladmin.databases().update(
            project=PROJECT,
            instance="pydb-unknowndb",
            database="nope",
            body={"charset": "UTF8"},
        ).execute()
    assert exc.value.resp.status == 404
    with pytest.raises(HttpError) as exc:
        sqladmin.databases().patch(
            project=PROJECT,
            instance="pydb-unknowndb",
            database="nope",
            body={"charset": "UTF8"},
        ).execute()
    assert exc.value.resp.status == 404
    with pytest.raises(HttpError) as exc:
        sqladmin.databases().delete(
            project=PROJECT, instance="pydb-unknowndb", database="nope"
        ).execute()
    assert exc.value.resp.status == 404


def test_unknown_instance_errors(sqladmin):
    with pytest.raises(HttpError) as exc:
        sqladmin.databases().insert(
            project=PROJECT, instance="pydb-missing", body={"name": "x"}
        ).execute()
    assert exc.value.resp.status == 404
    with pytest.raises(HttpError) as exc:
        sqladmin.databases().list(project=PROJECT, instance="pydb-missing").execute()
    assert exc.value.resp.status == 404
    with pytest.raises(HttpError) as exc:
        sqladmin.backupRuns().insert(
            project=PROJECT, instance="pydb-missing", body={}
        ).execute()
    assert exc.value.resp.status == 404
    with pytest.raises(HttpError) as exc:
        sqladmin.backupRuns().list(project=PROJECT, instance="pydb-missing").execute()
    assert exc.value.resp.status == 404


def test_backuprun_insert_and_get(sqladmin):
    make_instance(sqladmin, "pydb-bkp")
    op = (
        sqladmin.backupRuns()
        .insert(
            project=PROJECT,
            instance="pydb-bkp",
            body={"id": "99999", "description": "nightly", "databaseVersion": "POSTGRES_15"},
        )
        .execute()
    )
    assert op["kind"] == "sql#operation"
    assert op["operationType"] == "BACKUP_VOLUME"
    assert op["status"] == "DONE"
    backup_id = op["targetLink"].rsplit("/", 1)[-1]
    assert backup_id != "99999"
    assert backup_id != "pydb-bkp"
    run = sqladmin.backupRuns().get(
        project=PROJECT, instance="pydb-bkp", id=backup_id
    ).execute()
    assert run["kind"] == "sql#backupRun"
    assert run["id"] == backup_id
    assert run["instance"] == "pydb-bkp"
    assert run["type"] == "ON_DEMAND"
    assert run["status"] == "SUCCESSFUL"
    assert run["description"] == "nightly"
    assert run["databaseVersion"] == "POSTGRES_15"
    assert run["enqueuedTime"]
    assert run["windowStartTime"]
    assert run["startTime"]
    assert run["endTime"]
    assert "project" not in run


def test_backuprun_list_newest_first(sqladmin):
    make_instance(sqladmin, "pydb-bkplist")
    ids = []
    for i in range(3):
        op = (
            sqladmin.backupRuns()
            .insert(
                project=PROJECT,
                instance="pydb-bkplist",
                body={"description": f"run-{i}"},
            )
            .execute()
        )
        ids.append(op["targetLink"].rsplit("/", 1)[-1])
    result = sqladmin.backupRuns().list(
        project=PROJECT, instance="pydb-bkplist"
    ).execute()
    assert result["kind"] == "sql#backupRunsList"
    listed = [run["id"] for run in result["items"]]
    assert listed == list(reversed(ids))


def test_backuprun_pagination(sqladmin):
    make_instance(sqladmin, "pydb-bkppage")
    for i in range(3):
        sqladmin.backupRuns().insert(
            project=PROJECT, instance="pydb-bkppage", body={"description": f"p-{i}"}
        ).execute()
    page1 = sqladmin.backupRuns().list(
        project=PROJECT, instance="pydb-bkppage", maxResults=2
    ).execute()
    assert len(page1["items"]) == 2
    assert page1["nextPageToken"]
    page2 = sqladmin.backupRuns().list(
        project=PROJECT,
        instance="pydb-bkppage",
        maxResults=2,
        pageToken=page1["nextPageToken"],
    ).execute()
    assert len(page2["items"]) == 1
    assert "nextPageToken" not in page2
    all_ids = [run["id"] for run in page1["items"] + page2["items"]]
    assert len(set(all_ids)) == 3


def test_backuprun_delete(sqladmin):
    make_instance(sqladmin, "pydb-bkpdel")
    op = (
        sqladmin.backupRuns()
        .insert(project=PROJECT, instance="pydb-bkpdel", body={})
        .execute()
    )
    backup_id = op["targetLink"].rsplit("/", 1)[-1]
    op = (
        sqladmin.backupRuns()
        .delete(project=PROJECT, instance="pydb-bkpdel", id=backup_id)
        .execute()
    )
    assert op["operationType"] == "DELETE_BACKUP"
    assert op["status"] == "DONE"
    with pytest.raises(HttpError) as exc:
        sqladmin.backupRuns().get(
            project=PROJECT, instance="pydb-bkpdel", id=backup_id
        ).execute()
    assert exc.value.resp.status == 404
    with pytest.raises(HttpError) as exc:
        sqladmin.backupRuns().delete(
            project=PROJECT, instance="pydb-bkpdel", id="424242"
        ).execute()
    assert exc.value.resp.status == 404


def test_flags_list_all(sqladmin):
    result = sqladmin.flags().list().execute()
    assert result["kind"] == "sql#flagsList"
    by_name = {f["name"]: f for f in result["items"]}
    for expected in [
        "max_connections",
        "autocommit",
        "character_set_server",
        "sql_mode",
        "wait_timeout",
        "standard_conforming_strings",
        "log_min_duration_statement",
    ]:
        assert expected in by_name
    flag = by_name["max_connections"]
    assert flag["kind"] == "sql#flag"
    assert flag["type"] == "INTEGER"
    assert flag["appliesTo"]
    assert flag["requiresRestart"] is True
    assert by_name["autocommit"]["type"] == "BOOLEAN"
    assert by_name["character_set_server"]["type"] == "STRING"
    assert by_name["sql_mode"]["type"] == "STRING"
    assert by_name["standard_conforming_strings"]["type"] == "BOOLEAN"
    assert by_name["log_min_duration_statement"]["type"] == "INTEGER"
    assert by_name["wait_timeout"]["type"] == "INTEGER"


def test_flags_list_filtered_by_version(sqladmin):
    result = sqladmin.flags().list(databaseVersion="POSTGRES_15").execute()
    names = {f["name"] for f in result["items"]}
    assert "autocommit" in names
    assert "standard_conforming_strings" in names
    assert "log_min_duration_statement" in names
    assert "max_connections" not in names
    assert "character_set_server" not in names

    result = sqladmin.flags().list(databaseVersion="NOT_A_VERSION").execute()
    assert result["items"] == []


def test_operations_get_full_name_and_bare_id(sqladmin):
    make_instance(sqladmin, "pydb-ops")
    op = insert_database(sqladmin, "pydb-ops", "app-db")
    full = op["name"]

    got = sqladmin.operations().get(project=PROJECT, operation=full).execute()
    assert got["name"] == full
    assert got["status"] == "DONE"
    assert got["operationType"] == "CREATE_DATABASE"

    bare = full.split("/")[-1]
    got = sqladmin.operations().get(project=PROJECT, operation=bare).execute()
    assert got["name"] == full
    assert got["status"] == "DONE"


def test_operations_readable_after_instance_delete(sqladmin):
    make_instance(sqladmin, "pydb-opsgone")
    op = insert_database(sqladmin, "pydb-opsgone", "app-db")
    full = op["name"]
    sqladmin.instances().delete(project=PROJECT, instance="pydb-opsgone").execute()
    got = sqladmin.operations().get(project=PROJECT, operation=full).execute()
    assert got["name"] == full
    assert got["status"] == "DONE"


def test_cascade_recreated_instance_has_no_databases(sqladmin):
    make_instance(sqladmin, "pydb-cascade")
    insert_database(sqladmin, "pydb-cascade", "app-db")
    sqladmin.instances().delete(project=PROJECT, instance="pydb-cascade").execute()
    make_instance(sqladmin, "pydb-cascade")
    result = sqladmin.databases().list(
        project=PROJECT, instance="pydb-cascade"
    ).execute()
    assert result["items"] == []


# ---------------------------------------------------------------------------
# Users
# ---------------------------------------------------------------------------


def insert_user(client, instance, name, password="s3cret", host=None, db_roles=None):
    body = {"name": name, "password": password}
    if host is not None:
        body["host"] = host
    if db_roles is not None:
        body["databaseRoles"] = db_roles
    return (
        client.users()
        .insert(project=PROJECT, instance=instance, body=body)
        .execute()
    )


def test_user_insert_and_get_fields(sqladmin):
    make_instance(sqladmin, "pyu-insert")
    op = insert_user(
        sqladmin, "pyu-insert", "app-user", host="%", db_roles=["db_read"]
    )
    assert op["kind"] == "sql#operation"
    assert op["operationType"] == "CREATE_USER"
    assert op["status"] == "DONE"
    assert op["targetId"] == "app-user"
    got = sqladmin.users().get(
        project=PROJECT, instance="pyu-insert", name="app-user"
    ).execute()
    assert got["kind"] == "sql#user"
    assert got["name"] == "app-user"
    assert got["host"] == "%"
    assert got["project"] == PROJECT
    assert got["instance"] == "pyu-insert"
    assert got["databaseRoles"] == ["db_read"]
    assert got["serverRoles"] == []
    assert got["selfLink"].endswith(
        f"/sql/v1beta4/projects/{PROJECT}/instances/pyu-insert/users/app-user"
    )
    assert "password" not in got


def test_duplicate_user_insert_conflict(sqladmin):
    make_instance(sqladmin, "pyu-dup")
    insert_user(sqladmin, "pyu-dup", "dup-user")
    with pytest.raises(HttpError) as exc:
        insert_user(sqladmin, "pyu-dup", "dup-user", password="other")
    assert exc.value.resp.status == 409


def test_user_update_roles_from_query_params(sqladmin):
    make_instance(sqladmin, "pyu-roles")
    insert_user(sqladmin, "pyu-roles", "app-user")
    op = (
        sqladmin.users()
        .update(
            project=PROJECT,
            instance="pyu-roles",
            body={"name": "app-user"},
            databaseRoles=["db_read", "db_write"],
            serverRoles=["server_role_a"],
        )
        .execute()
    )
    assert op["kind"] == "sql#operation"
    assert op["operationType"] == "UPDATE_USER"
    assert op["status"] == "DONE"
    got = sqladmin.users().get(
        project=PROJECT, instance="pyu-roles", name="app-user"
    ).execute()
    assert got["databaseRoles"] == ["db_read", "db_write"]
    assert got["serverRoles"] == ["server_role_a"]


def test_user_update_body_name_fallback(sqladmin):
    make_instance(sqladmin, "pyu-fallback")
    insert_user(sqladmin, "pyu-fallback", "fallback-user")
    # no name in the query: the body carries it
    op = (
        sqladmin.users()
        .update(
            project=PROJECT,
            instance="pyu-fallback",
            body={"name": "fallback-user"},
            databaseRoles=["db_admin"],
        )
        .execute()
    )
    assert op["operationType"] == "UPDATE_USER"
    got = sqladmin.users().get(
        project=PROJECT, instance="pyu-fallback", name="fallback-user"
    ).execute()
    assert got["databaseRoles"] == ["db_admin"]


def test_user_update_creates_missing_user(sqladmin):
    make_instance(sqladmin, "pyu-create-via-update")
    op = (
        sqladmin.users()
        .update(
            project=PROJECT,
            instance="pyu-create-via-update",
            body={"name": "new-user", "password": "x"},
            databaseRoles=["db_read"],
        )
        .execute()
    )
    assert op["operationType"] == "UPDATE_USER"
    got = sqladmin.users().get(
        project=PROJECT, instance="pyu-create-via-update", name="new-user"
    ).execute()
    assert got["name"] == "new-user"
    assert got["databaseRoles"] == ["db_read"]


def test_user_host_immutable(sqladmin):
    make_instance(sqladmin, "pyu-host")
    insert_user(sqladmin, "pyu-host", "app-user", host="%")
    with pytest.raises(HttpError) as exc:
        sqladmin.users().update(
            project=PROJECT,
            instance="pyu-host",
            body={"name": "app-user"},
            host="10.0.0.0/8",
        ).execute()
    assert exc.value.resp.status == 400
    # same host is accepted
    op = sqladmin.users().update(
        project=PROJECT,
        instance="pyu-host",
        body={"name": "app-user"},
        host="%",
    ).execute()
    assert op["status"] == "DONE"
    got = sqladmin.users().get(
        project=PROJECT, instance="pyu-host", name="app-user"
    ).execute()
    assert got["host"] == "%"


def test_user_delete_then_get_404(sqladmin):
    make_instance(sqladmin, "pyu-del")
    insert_user(sqladmin, "pyu-del", "gone-user")
    op = sqladmin.users().delete(
        project=PROJECT, instance="pyu-del", name="gone-user"
    ).execute()
    assert op["operationType"] == "DELETE_USER"
    assert op["status"] == "DONE"
    with pytest.raises(HttpError) as exc:
        sqladmin.users().get(
            project=PROJECT, instance="pyu-del", name="gone-user"
        ).execute()
    assert exc.value.resp.status == 404


def test_users_list_sorted_and_empty(sqladmin):
    make_instance(sqladmin, "pyu-list")
    for name in ["zeta", "alpha", "mid"]:
        insert_user(sqladmin, "pyu-list", name)
    result = sqladmin.users().list(project=PROJECT, instance="pyu-list").execute()
    assert result["kind"] == "sql#usersList"
    names = [u["name"] for u in result["items"]]
    assert names == ["alpha", "mid", "zeta"]

    make_instance(sqladmin, "pyu-list-empty")
    result = sqladmin.users().list(
        project=PROJECT, instance="pyu-list-empty"
    ).execute()
    assert result["kind"] == "sql#usersList"
    assert result["items"] == []


def test_users_unknown_instance_and_user(sqladmin):
    make_instance(sqladmin, "pyu-unknown")
    with pytest.raises(HttpError) as exc:
        sqladmin.users().get(
            project=PROJECT, instance="pyu-unknown", name="nope"
        ).execute()
    assert exc.value.resp.status == 404
    with pytest.raises(HttpError) as exc:
        sqladmin.users().list(project=PROJECT, instance="pyu-missing").execute()
    assert exc.value.resp.status == 404
    with pytest.raises(HttpError) as exc:
        sqladmin.users().delete(
            project=PROJECT, instance="pyu-unknown", name="nope"
        ).execute()
    assert exc.value.resp.status == 404


def test_user_insert_without_name_bad_request(sqladmin):
    make_instance(sqladmin, "pyu-noname")
    with pytest.raises(HttpError) as exc:
        sqladmin.users().insert(
            project=PROJECT, instance="pyu-noname", body={"password": "x"}
        ).execute()
    assert exc.value.resp.status == 400


# ---------------------------------------------------------------------------
# SSL certificates
# ---------------------------------------------------------------------------


def test_sslcert_insert_and_get_fields(sqladmin):
    make_instance(sqladmin, "pys-insert")
    resp = (
        sqladmin.sslCerts()
        .insert(project=PROJECT, instance="pys-insert", body={"commonName": "my-cert"})
        .execute()
    )
    assert resp["kind"] == "sql#sslCertsInsert"
    cert = resp["clientCert"]["certInfo"]
    assert cert["kind"] == "sql#sslCert"
    assert cert["commonName"] == "my-cert"
    assert cert["instance"] == "pys-insert"
    assert cert["cert"].startswith("-----BEGIN CERTIFICATE-----")
    pem = cert["cert"]
    assert cert["sha1Fingerprint"] == hashlib.sha1(pem.encode("utf-8")).hexdigest()
    assert resp["serverCaCert"]["kind"] == "sql#sslCert"
    assert resp["serverCaCert"]["cert"].startswith("-----BEGIN CERTIFICATE-----")
    assert resp["operation"]["status"] == "DONE"

    got = sqladmin.sslCerts().get(
        project=PROJECT,
        instance="pys-insert",
        sha1Fingerprint=cert["sha1Fingerprint"],
    ).execute()
    assert got["sha1Fingerprint"] == cert["sha1Fingerprint"]
    assert got["commonName"] == "my-cert"
    assert got["cert"] == cert["cert"]


def test_sslcert_insert_without_common_name_bad_request(sqladmin):
    make_instance(sqladmin, "pys-noname")
    with pytest.raises(HttpError) as exc:
        sqladmin.sslCerts().insert(
            project=PROJECT, instance="pys-noname", body={}
        ).execute()
    assert exc.value.resp.status == 400


def test_sslcerts_list_sorted_and_empty(sqladmin):
    make_instance(sqladmin, "pys-list")
    fps = []
    for name in ["cert-a", "cert-b", "cert-c"]:
        resp = (
            sqladmin.sslCerts()
            .insert(project=PROJECT, instance="pys-list", body={"commonName": name})
            .execute()
        )
        fps.append(resp["clientCert"]["certInfo"]["sha1Fingerprint"])
    result = sqladmin.sslCerts().list(
        project=PROJECT, instance="pys-list"
    ).execute()
    assert result["kind"] == "sql#sslCertsList"
    listed = [c["sha1Fingerprint"] for c in result["items"]]
    assert sorted(listed) == listed
    assert set(listed) == set(fps)

    make_instance(sqladmin, "pys-list-empty")
    result = sqladmin.sslCerts().list(
        project=PROJECT, instance="pys-list-empty"
    ).execute()
    assert result["kind"] == "sql#sslCertsList"
    assert result["items"] == []


def test_sslcert_delete_then_get_404(sqladmin):
    make_instance(sqladmin, "pys-del")
    resp = (
        sqladmin.sslCerts()
        .insert(
            project=PROJECT, instance="pys-del", body={"commonName": "doomed"}
        )
        .execute()
    )
    fp = resp["clientCert"]["certInfo"]["sha1Fingerprint"]
    op = sqladmin.sslCerts().delete(
        project=PROJECT, instance="pys-del", sha1Fingerprint=fp
    ).execute()
    assert op["status"] == "DONE"
    assert op["targetId"] == fp
    with pytest.raises(HttpError) as exc:
        sqladmin.sslCerts().get(
            project=PROJECT, instance="pys-del", sha1Fingerprint=fp
        ).execute()
    assert exc.value.resp.status == 404


def test_sslcert_create_ephemeral_not_persisted(sqladmin):
    make_instance(sqladmin, "pys-eph")
    cert = (
        sqladmin.sslCerts()
        .createEphemeral(
            project=PROJECT,
            instance="pys-eph",
            body={"access_token": "tok", "public_key": "pubkey"},
        )
        .execute()
    )
    assert cert["kind"] == "sql#sslCert"
    assert cert["cert"].startswith("-----BEGIN CERTIFICATE-----")
    pem = cert["cert"]
    assert cert["sha1Fingerprint"] == hashlib.sha1(pem.encode("utf-8")).hexdigest()

    # ephemeral certs are not persisted: get and list must miss them
    with pytest.raises(HttpError) as exc:
        sqladmin.sslCerts().get(
            project=PROJECT,
            instance="pys-eph",
            sha1Fingerprint=cert["sha1Fingerprint"],
        ).execute()
    assert exc.value.resp.status == 404
    result = sqladmin.sslCerts().list(project=PROJECT, instance="pys-eph").execute()
    listed = [c["sha1Fingerprint"] for c in result["items"]]
    assert cert["sha1Fingerprint"] not in listed


def test_sslcert_unknown_instance_errors(sqladmin):
    with pytest.raises(HttpError) as exc:
        sqladmin.sslCerts().list(project=PROJECT, instance="pys-missing").execute()
    assert exc.value.resp.status == 404
    with pytest.raises(HttpError) as exc:
        sqladmin.sslCerts().get(
            project=PROJECT,
            instance="pys-missing",
            sha1Fingerprint="0" * 40,
        ).execute()
    assert exc.value.resp.status == 404


# ---------------------------------------------------------------------------
# Tiers
# ---------------------------------------------------------------------------


def test_tiers_list_well_formed(sqladmin):
    result = sqladmin.tiers().list(project=PROJECT).execute()
    assert result["kind"] == "sql#tiersList"
    items = result["items"]
    assert len(items) >= 5
    names = [t["tier"] for t in items]
    assert "shared-micro" in names
    for t in items:
        assert t["kind"] == "sql#tier"
        assert t["tier"]
        assert int(t["RAM"]) > 0
        assert int(t["DiskQuota"]) > 0
        assert isinstance(t["region"], list)
        assert len(t["region"]) > 0


# ---------------------------------------------------------------------------
# Instance lifecycle
# ---------------------------------------------------------------------------


def test_lifecycle_restart_failover_promote_start_stop_ops(sqladmin):
    make_instance(sqladmin, "pyl-basic")
    ops = [
        ("RESTART", sqladmin.instances().restart(
            project=PROJECT, instance="pyl-basic").execute()),
        ("FAILOVER", sqladmin.instances().failover(
            project=PROJECT, instance="pyl-basic", body={}).execute()),
        ("PROMOTE_REPLICA", sqladmin.instances().promoteReplica(
            project=PROJECT, instance="pyl-basic", failover=True).execute()),
        ("START_REPLICA", sqladmin.instances().startReplica(
            project=PROJECT, instance="pyl-basic").execute()),
        ("STOP_REPLICA", sqladmin.instances().stopReplica(
            project=PROJECT, instance="pyl-basic").execute()),
    ]
    for op_type, op in ops:
        assert op["kind"] == "sql#operation"
        assert op["operationType"] == op_type
        assert op["status"] == "DONE"
        assert op["targetId"] == "pyl-basic"
        bare = op["name"].split("/")[-1]
        got = sqladmin.operations().get(
            project=PROJECT, operation=bare
        ).execute()
        assert got["status"] == "DONE"
        assert got["operationType"] == op_type


def test_instance_clone_done_and_unknown_instance_404(sqladmin):
    make_instance(sqladmin, "pyl-clone")
    op = (
        sqladmin.instances()
        .clone(
            project=PROJECT,
            instance="pyl-clone",
            body={"cloneContext": {"destinationInstanceName": "cloned-inst"}},
        )
        .execute()
    )
    assert op["operationType"] == "CLONE"
    assert op["status"] == "DONE"
    assert op["targetId"] == "cloned-inst"
    bare = op["name"].split("/")[-1]
    got = sqladmin.operations().get(project=PROJECT, operation=bare).execute()
    assert got["status"] == "DONE"
    assert got["operationType"] == "CLONE"

    # clone without a destination: the source name is the target
    op = sqladmin.instances().clone(
        project=PROJECT, instance="pyl-clone", body={}
    ).execute()
    assert op["operationType"] == "CLONE"
    assert op["targetId"] == "pyl-clone"

    # clone of an unknown instance → 404
    with pytest.raises(HttpError) as exc:
        sqladmin.instances().clone(
            project=PROJECT,
            instance="pyl-clone-missing",
            body={"cloneContext": {"destinationInstanceName": "x"}},
        ).execute()
    assert exc.value.resp.status == 404


def test_instance_reset_ssl_config_removes_stored_certs(sqladmin):
    make_instance(sqladmin, "pyl-reset")
    resp = (
        sqladmin.sslCerts()
        .insert(
            project=PROJECT, instance="pyl-reset", body={"commonName": "victim"}
        )
        .execute()
    )
    fp = resp["clientCert"]["certInfo"]["sha1Fingerprint"]
    listed = [
        c["sha1Fingerprint"]
        for c in sqladmin.sslCerts().list(
            project=PROJECT, instance="pyl-reset"
        ).execute()["items"]
    ]
    assert fp in listed

    op = sqladmin.instances().resetSslConfig(
        project=PROJECT, instance="pyl-reset", mode="ALL"
    ).execute()
    assert op["operationType"] == "SQL_OPERATION_TYPE_UNSPECIFIED"
    assert op["status"] == "DONE"

    result = sqladmin.sslCerts().list(
        project=PROJECT, instance="pyl-reset"
    ).execute()
    assert result["items"] == []
    with pytest.raises(HttpError) as exc:
        sqladmin.sslCerts().get(
            project=PROJECT, instance="pyl-reset", sha1Fingerprint=fp
        ).execute()
    assert exc.value.resp.status == 404


def test_lifecycle_operations_get_bare_and_full_id(sqladmin):
    make_instance(sqladmin, "pyl-ops")
    op = sqladmin.instances().restart(
        project=PROJECT, instance="pyl-ops"
    ).execute()
    full = op["name"]
    got = sqladmin.operations().get(project=PROJECT, operation=full).execute()
    assert got["name"] == full
    assert got["status"] == "DONE"
    bare = full.split("/")[-1]
    got = sqladmin.operations().get(project=PROJECT, operation=bare).execute()
    assert got["name"] == full
    assert got["status"] == "DONE"


def test_lifecycle_wrong_verb_405(sqladmin, emulator_url):
    make_instance(sqladmin, "pyl-405")
    r = requests.post(f"{emulator_url}/sql/v1beta4/projects/{PROJECT}/tiers")
    assert r.status_code == 405
    r = requests.get(
        f"{emulator_url}/sql/v1beta4/projects/{PROJECT}/instances/pyl-405/restart"
    )
    assert r.status_code == 405
