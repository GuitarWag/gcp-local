"""Integration tests for the sqladmin v1beta4 REST surface."""

import pytest
from google.auth.credentials import AnonymousCredentials
from googleapiclient.discovery import build
from googleapiclient.errors import HttpError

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
    assert op["targetId"] == "pydb-op"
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
