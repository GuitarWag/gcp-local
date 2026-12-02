"""Python SDK tests for the Spanner admin surface (#507).

Covers the admin RPCs the high-level SDK does not fully exercise:
ListDatabases (sorted by name, page_size + next_page_token), backups
(create, get, list with filter subset, update expire_time, delete),
RestoreDatabase (data preservation, target conflict, missing backup)
and ListDatabaseOperations (done flag, filter subset, bad filter).

The seed path is the real high-level client: the database is created with
the DatabaseAdminClient, then rows are written through the data path. The
optional pytest marker `spanner_admin` keeps this file focused; the suite
runs it under `pytest tests/python/spanner_admin_test.py`.
"""

import os
from datetime import datetime, timedelta, timezone

import grpc
import pytest
from google.api_core.exceptions import (
    FailedPrecondition,
    InvalidArgument,
    NotFound,
)
from google.cloud.spanner import Client
from google.cloud.spanner_admin_database_v1 import DatabaseAdminClient
from google.cloud.spanner_admin_database_v1.services.database_admin import transports
from google.protobuf.field_mask_pb2 import FieldMask
from google.protobuf.timestamp_pb2 import Timestamp

PROJECT = "local-project"
INSTANCE = "test"
INSTANCE_PARENT = f"projects/{PROJECT}/instances/{INSTANCE}"

SONGS_DDL = """
CREATE TABLE songs (
    songId INT64 NOT NULL,
    title STRING(1024),
    artist STRING(1024),
    playCount INT64
) PRIMARY KEY (songId)
"""

ARTISTS_DDL = """
CREATE TABLE artists (
    artistId INT64 NOT NULL,
    name STRING(1024)
) PRIMARY KEY (artistId)
"""

SEED_ROWS = [
    (1, "Song One", "The Emulators", 100),
    (2, "Song Two", "The Emulators", 200),
    (3, "Song Three", "Third Band", 300),
]


def _now_plus_hours(hours):
    return datetime.now(timezone.utc) + timedelta(hours=hours)


def _ts(dt):
    return Timestamp(seconds=int(dt.timestamp()))


def _db_path(db_id):
    return f"{INSTANCE_PARENT}/databases/{db_id}"


def _backup_path(backup_id):
    return f"{INSTANCE_PARENT}/backups/{backup_id}"


@pytest.fixture
def emulator_env(emulator):
    """Set SPANNER_EMULATOR_HOST for the high-level client.

    The high-level Client reads the variable at construction time, so it is
    set here and restored on teardown (same pattern as test_bigtable_admin.py).
    """
    old = os.environ.get("SPANNER_EMULATOR_HOST")
    os.environ["SPANNER_EMULATOR_HOST"] = emulator["host"]
    try:
        yield emulator
    finally:
        if old is not None:
            os.environ["SPANNER_EMULATOR_HOST"] = old
        else:
            os.environ.pop("SPANNER_EMULATOR_HOST", None)


@pytest.fixture
def admin_client(emulator):
    """DatabaseAdminClient over an insecure channel to the emulator.

    Mirrors the Go test harness (grpc.WithTransportCredentials(insecure)).
    """
    channel = grpc.insecure_channel(emulator["host"])
    transport = transports.DatabaseAdminGrpcTransport(channel=channel)
    client = DatabaseAdminClient(transport=transport)
    try:
        yield client
    finally:
        channel.close()


@pytest.fixture
def data_client(emulator_env):
    client = Client(project=PROJECT)
    try:
        yield client
    finally:
        client.close()


def _create_database(admin_client, db_id, extra_statements=None):
    request = {
        "parent": INSTANCE_PARENT,
        "create_statement": f"CREATE DATABASE `{db_id}`",
        "extra_statements": (
            extra_statements if extra_statements is not None else [SONGS_DDL, ARTISTS_DDL]
        ),
    }
    op = admin_client.create_database(request=request)
    assert op.done(), "CreateDatabase LRO should be done immediately"
    return op.result()


def _data_session(data_client, db_id):
    session = data_client.instance(INSTANCE).database(db_id).session()
    session.create()
    return session


def _insert_seed_rows(data_client, db_id):
    session = _data_session(data_client, db_id)
    try:
        for song_id, title, artist, play_count in SEED_ROWS:
            session.execute_sql(
                "INSERT INTO songs (songId, title, artist, playCount) VALUES (@songId, @title, @artist, @playCount)",
                {"songId": song_id, "title": title, "artist": artist, "playCount": play_count},
            ).to_dict_list()
    finally:
        session.delete()


def _song_ids(data_client, db_id):
    session = _data_session(data_client, db_id)
    try:
        rows = session.execute_sql(
            "SELECT songId, title FROM songs ORDER BY songId"
        ).to_dict_list()
    finally:
        session.delete()
    return rows


def _seed(admin_client, data_client, db_id):
    """Create a database with the songs/artists schema and seed rows."""
    _create_database(admin_client, db_id)
    _insert_seed_rows(data_client, db_id)
    return _db_path(db_id)


# ---- ListDatabases ------------------------------------------------------


def test_list_databases_sorted_and_paginated(admin_client, data_client):
    for db_id in ("py-list-zeta", "py-list-alpha", "py-list-mid"):
        _create_database(admin_client, db_id)

    response = admin_client.list_databases(request={"parent": INSTANCE_PARENT})
    assert [db.name for db in response.databases] == [
        _db_path("py-list-alpha"),
        _db_path("py-list-mid"),
        _db_path("py-list-zeta"),
    ]

    # Page through with page_size=1 following next_page_token.
    names = []
    page_token = None
    while True:
        request = {"parent": INSTANCE_PARENT, "page_size": 1}
        if page_token:
            request["page_token"] = page_token
        page = admin_client.list_databases(request=request)
        names.extend(db.name for db in page.databases)
        if not page.next_page_token:
            break
        page_token = page.next_page_token
    assert names == sorted(names)
    assert set(names) == {
        _db_path("py-list-alpha"),
        _db_path("py-list-mid"),
        _db_path("py-list-zeta"),
    }


# ---- Backups ------------------------------------------------------------


def test_backup_lifecycle(admin_client, data_client):
    db_path = _seed(admin_client, data_client, "py-backup-lifecycle")

    # Create: LRO done, READY record with a real snapshot.
    expire = _now_plus_hours(48)
    op = admin_client.create_backup(
        request={
            "parent": INSTANCE_PARENT,
            "backup_id": "bk-lifecycle",
            "backup": {
                "database": db_path,
                "expire_time": _ts(expire),
            },
        }
    )
    assert op.done(), "CreateBackup LRO should be done immediately"
    assert op.metadata is not None
    # The raw LRO name is <backup>/operations/op-N.
    raw = op.operation
    assert raw is not None and "/operations/op-" in raw.name
    assert raw.name.startswith(_backup_path("bk-lifecycle"))

    # Get: state READY, timestamps and size set.
    got = admin_client.get_backup(request={"name": _backup_path("bk-lifecycle")})
    assert got.name == _backup_path("bk-lifecycle")
    assert got.state == got.State.READY
    assert got.database == db_path
    assert got.create_time is not None
    assert got.expire_time is not None
    assert got.version_time is not None
    assert got.size_bytes > 0
    assert got.max_expire_time is not None

    # List: contains filter for name (case-insensitive) and database.
    list_response = admin_client.list_backups(
        request={"parent": INSTANCE_PARENT, "filter": "name:bk-LIFECYCLE"}
    )
    assert [b.name for b in list_response.backups] == [_backup_path("bk-lifecycle")]

    list_response = admin_client.list_backups(
        request={"parent": INSTANCE_PARENT, "filter": "database:py-backup-lifecycle"}
    )
    assert [b.name for b in list_response.backups] == [_backup_path("bk-lifecycle")]

    # State equality filter.
    list_response = admin_client.list_backups(
        request={"parent": INSTANCE_PARENT, "filter": "state:READY"}
    )
    assert [b.name for b in list_response.backups] == [_backup_path("bk-lifecycle")]

    # Bad expression → INVALID_ARGUMENT.
    with pytest.raises(InvalidArgument):
        admin_client.list_backups(
            request={"parent": INSTANCE_PARENT, "filter": "name=bk-lifecycle"}
        )

    # Update: wrong mask path → INVALID_ARGUMENT.
    new_expire = _now_plus_hours(72)
    with pytest.raises(InvalidArgument):
        admin_client.update_backup(
            request={
                "backup": {"name": _backup_path("bk-lifecycle"), "expire_time": _ts(new_expire)},
                "update_mask": FieldMask(paths=["database"]),
            }
        )

    # Update: valid expire_time path.
    updated = admin_client.update_backup(
        request={
            "backup": {"name": _backup_path("bk-lifecycle"), "expire_time": _ts(new_expire)},
            "update_mask": FieldMask(paths=["expire_time"]),
        }
    )
    assert updated.expire_time is not None
    got = updated.expire_time
    if isinstance(got, datetime):
        got = got.timestamp()
    else:
        got = got.seconds
    assert abs(got - new_expire.timestamp()) < 2

    # Delete then get → NOT_FOUND.
    admin_client.delete_backup(request={"name": _backup_path("bk-lifecycle")})
    with pytest.raises(NotFound):
        admin_client.get_backup(request={"name": _backup_path("bk-lifecycle")})


# ---- RestoreDatabase ---------------------------------------------------


def test_restore_database(admin_client, data_client):
    db_path = _seed(admin_client, data_client, "py-restore-src")

    expire = _now_plus_hours(48)
    op = admin_client.create_backup(
        request={
            "parent": INSTANCE_PARENT,
            "backup_id": "bk-restore",
            "backup": {
                "database": db_path,
                "expire_time": _ts(expire),
            },
        }
    )
    assert op.done()

    # Restore into a fresh target.
    op = admin_client.restore_database(
        request={
            "parent": INSTANCE_PARENT,
            "database_id": "py-restore-target",
            "backup": _backup_path("bk-restore"),
        }
    )
    assert op.done(), "RestoreDatabase LRO should be done immediately"

    # The restored database is visible through the data path with its rows.
    assert _song_ids(data_client, "py-restore-target") == [
        {"songId": 1, "title": "Song One"},
        {"songId": 2, "title": "Song Two"},
        {"songId": 3, "title": "Song Three"},
    ]

    # Restore again into the same target → FAILED_PRECONDITION (409).
    with pytest.raises(FailedPrecondition):
        admin_client.restore_database(
            request={
                "parent": INSTANCE_PARENT,
                "database_id": "py-restore-target",
                "backup": _backup_path("bk-restore"),
            }
        )

    # After the backup is deleted, restore → NOT_FOUND.
    admin_client.delete_backup(request={"name": _backup_path("bk-restore")})
    with pytest.raises(NotFound):
        admin_client.restore_database(
            request={
                "parent": INSTANCE_PARENT,
                "database_id": "py-restore-missing-backup",
                "backup": _backup_path("bk-restore"),
            }
        )


# ---- ListDatabaseOperations --------------------------------------------


def test_list_database_operations(admin_client, data_client):
    _seed(admin_client, data_client, "py-ops-db")

    # A database-level LRO records a done operation.
    op = admin_client.update_database_ddl(
        request={
            "database": _db_path("py-ops-db"),
            "statements": [
                "CREATE TABLE songs2 (songId INT64 NOT NULL, title STRING(1024)) PRIMARY KEY (songId)"
            ],
        }
    )
    assert op.done()

    response = admin_client.list_database_operations(
        request={"parent": INSTANCE_PARENT}
    )
    assert response.operations, "expected at least one database operation"
    for operation in response.operations:
        assert operation.done, "all operations in the emulator are done"

    # Filter subset: done:true is respected.
    response = admin_client.list_database_operations(
        request={"parent": INSTANCE_PARENT, "filter": "done:true"}
    )
    assert response.operations
    assert all(operation.done for operation in response.operations)

    # Bad filter → INVALID_ARGUMENT.
    with pytest.raises(InvalidArgument):
        admin_client.list_database_operations(
            request={"parent": INSTANCE_PARENT, "filter": "bogus:term"}
        )


# ---- Invalid parent shape ----------------------------------------------


def test_list_operations_invalid_parent(admin_client):
    # Both operation-list RPCs reject a parent that is not an instance path.
    full_db_name = _db_path("py-ops-db")

    with pytest.raises(InvalidArgument):
        admin_client.list_database_operations(request={"parent": "bogus"})
    with pytest.raises(InvalidArgument):
        admin_client.list_database_operations(request={"parent": full_db_name})
    with pytest.raises(InvalidArgument):
        admin_client.list_backup_operations(request={"parent": "bogus"})
    with pytest.raises(InvalidArgument):
        admin_client.list_backup_operations(request={"parent": full_db_name})
