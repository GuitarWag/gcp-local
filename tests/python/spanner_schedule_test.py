"""Python SDK tests for Spanner backup schedules (S6).

Covers the Create/Get/List/Update/DeleteBackupSchedule RPCs against the
emulator: create+get round-trip, AlreadyExists on duplicate create,
NotFound on missing database and deleted schedules, InvalidArgument on
malformed parents, incremental specs and bad retentions, sorted list with
page_size 1 and next_page_token follow-up, update via FieldMask, and
NotFound on delete of a missing schedule.
"""

import grpc
import pytest
from datetime import timedelta
from google.api_core.exceptions import AlreadyExists, InvalidArgument, NotFound
from google.cloud.spanner_admin_database_v1 import DatabaseAdminClient
from google.cloud.spanner_admin_database_v1.services.database_admin import transports
from google.cloud.spanner_admin_database_v1.types import (
    BackupSchedule,
    BackupScheduleSpec,
    CrontabSpec,
    FullBackupSpec,
    IncrementalBackupSpec,
)
from google.protobuf.duration_pb2 import Duration
from google.protobuf.field_mask_pb2 import FieldMask

INSTANCE_PARENT = "projects/local-project/instances/test"


def _client(emulator):
    channel = grpc.insecure_channel(emulator["host"])
    transport = transports.DatabaseAdminGrpcTransport(channel=channel)
    return DatabaseAdminClient(transport=transport)


def schedule(cron_text="30 08 * * *", retention_seconds=86400, full=True):
    sched = BackupSchedule(
        spec=BackupScheduleSpec(cron_spec=CrontabSpec(text=cron_text)),
        retention_duration=Duration(seconds=retention_seconds),
    )
    if full:
        sched.full_backup_spec = FullBackupSpec()
    else:
        sched.incremental_backup_spec = IncrementalBackupSpec()
    return sched


def create_database(client, db_id):
    op = client.create_database(request={
        "parent": INSTANCE_PARENT,
        "create_statement": f"CREATE DATABASE `{db_id}`",
    })
    op.result()
    return f"{INSTANCE_PARENT}/databases/{db_id}"


def test_spanner_schedule(emulator):
    client = _client(emulator)

    db = create_database(client, "sched-crud")

    # Create + get round-trip.
    created = client.create_backup_schedule(request={
        "parent": db,
        "backup_schedule_id": "b-sched",
        "backup_schedule": schedule(),
    })
    want_name = f"{db}/backupSchedules/b-sched"
    assert created.name == want_name
    assert created.spec.cron_spec.text == "30 08 * * *"
    assert created.retention_duration == timedelta(days=1)
    assert created.update_time is not None
    assert created.full_backup_spec is not None

    # Duplicate create → AlreadyExists.
    with pytest.raises(AlreadyExists):
        client.create_backup_schedule(request={
            "parent": db,
            "backup_schedule_id": "b-sched",
            "backup_schedule": schedule(),
        })

    # Fetch by name.
    fetched = client.get_backup_schedule(request={"name": want_name})
    assert fetched.name == want_name
    assert fetched.spec.cron_spec.text == "30 08 * * *"

    # Missing database → NotFound.
    with pytest.raises(NotFound):
        client.create_backup_schedule(request={
            "parent": f"{INSTANCE_PARENT}/databases/sched-missing",
            "backup_schedule_id": "b-sched",
            "backup_schedule": schedule(),
        })

    # Malformed parent: bogus string and an instance path without /databases/.
    for parent in ("bogus", INSTANCE_PARENT):
        with pytest.raises(InvalidArgument):
            client.create_backup_schedule(request={
                "parent": parent,
                "backup_schedule_id": "b-sched",
                "backup_schedule": schedule(),
            })

    # Incremental spec → InvalidArgument.
    with pytest.raises(InvalidArgument):
        client.create_backup_schedule(request={
            "parent": db,
            "backup_schedule_id": "b-inc",
            "backup_schedule": schedule(full=False),
        })

    # Retention 5h and 400d → InvalidArgument.
    for seconds in (5 * 3600, 400 * 86400):
        with pytest.raises(InvalidArgument):
            client.create_backup_schedule(request={
                "parent": db,
                "backup_schedule_id": "b-ret",
                "backup_schedule": schedule(retention_seconds=seconds),
            })

    # List of two sorted by name, page_size 1 with next_page_token follow-up.
    list_db = create_database(client, "sched-list")
    for sid in ("l-b", "l-a"):  # insert out of order
        client.create_backup_schedule(request={
            "parent": list_db,
            "backup_schedule_id": sid,
            "backup_schedule": schedule(),
        })
    pager = client.list_backup_schedules(request={"parent": list_db, "page_size": 1})
    pages = pager.pages
    first_page = next(pages)
    assert len(first_page.backup_schedules) == 1
    assert first_page.backup_schedules[0].name == f"{list_db}/backupSchedules/l-a"
    token = first_page.next_page_token
    assert token
    second_page = next(client.list_backup_schedules(
        request={"parent": list_db, "page_size": 1, "page_token": token}
    ).pages)
    assert second_page.backup_schedules[0].name == f"{list_db}/backupSchedules/l-b"

    # Update retention_duration via FieldMask.
    updated = client.update_backup_schedule(request={
        "backup_schedule": BackupSchedule(
            name=want_name,
            retention_duration=Duration(seconds=43200),
        ),
        "update_mask": FieldMask(paths=["retention_duration"]),
    })
    assert updated.retention_duration == timedelta(hours=12)

    # Bad mask path and missing mask → InvalidArgument.
    for mask in (
        FieldMask(paths=["bogus_path"]),
        FieldMask(),
    ):
        with pytest.raises(InvalidArgument):
            client.update_backup_schedule(request={
                "backup_schedule": BackupSchedule(
                    name=want_name,
                    retention_duration=Duration(seconds=43200),
                ),
                "update_mask": mask,
            })

    # Delete then get → NotFound; delete again → NotFound.
    client.delete_backup_schedule(request={"name": want_name})
    with pytest.raises(NotFound):
        client.get_backup_schedule(request={"name": want_name})
    with pytest.raises(NotFound):
        client.delete_backup_schedule(request={"name": want_name})


def test_dropped_database_deletes_schedule(emulator):
    client = _client(emulator)

    db = create_database(client, "sched-drop")
    client.create_backup_schedule(request={
        "parent": db,
        "backup_schedule_id": "b-drop",
        "backup_schedule": schedule(),
    })
    want_name = f"{db}/backupSchedules/b-drop"

    client.drop_database(request={"database": db})

    with pytest.raises(NotFound):
        client.get_backup_schedule(request={"name": want_name})

    db2 = create_database(client, "sched-drop")
    pages = client.list_backup_schedules(request={"parent": db2}).pages
    stale = [item for page in pages for item in page.backup_schedules]
    assert stale == []

    with pytest.raises(NotFound):
        client.get_backup_schedule(request={"name": want_name})
