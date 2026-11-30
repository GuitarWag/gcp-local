"""Python SDK tests for the Bigtable table admin surface (#335).

Covers the admin RPCs the high-level SDK does not fully exercise:
UpdateTable (deletion_protection, change_stream_config, row_key_schema),
GenerateConsistencyToken + CheckConsistency, backups (create, get, list,
update, delete, copy), RestoreTable and the IAM policy surface
(get/set/test_iam_permissions on tables and backups).

The emulator is deliberately minimal: restore replays the source table's
rows when the source table still exists and creates an empty table otherwise,
and the admin surface and the metadata round-trip are real, so the tests
assert on the documented API behaviour, not just on the happy path.

Deletion protection is exercised on dedicated tables. Backups use an
`expire_time` of 48h, comfortably inside the emulator's 6h-to-90d window.
"""

import os
from datetime import datetime, timedelta, timezone

import pytest
from google.api_core.exceptions import (
    AlreadyExists,
    FailedPrecondition,
    InvalidArgument,
    MethodNotImplemented,
    NotFound,
)
from google.auth.credentials import AnonymousCredentials
from google.cloud.bigtable.client import Client
from google.cloud.bigtable_admin_v2.types import Backup, RestoreSourceType
from google.cloud.bigtable_admin_v2.types import table as gba_types
from google.cloud.bigtable_admin_v2.types.types import Type
from google.iam.v1 import policy_pb2
from google.protobuf.duration_pb2 import Duration
from google.type import expr_pb2
from google.protobuf.field_mask_pb2 import FieldMask
from google.protobuf.timestamp_pb2 import Timestamp

PROJECT = "local-project"
INSTANCE_ID = "testinst"
CLUSTER_1 = "cluster1"
CLUSTER_2 = "cluster2"


@pytest.fixture()
def client(emulator):
    """High-level bigtable client pointed at the emulator.

    The SDK reads BIGTABLE_EMULATOR_HOST at client construction time, so the
    variable is set here (inside the module) and restored on teardown.
    """
    old = os.environ.get("BIGTABLE_EMULATOR_HOST")
    os.environ["BIGTABLE_EMULATOR_HOST"] = emulator["host"]
    try:
        yield Client(project=PROJECT, credentials=AnonymousCredentials(), admin=True)
    finally:
        if old is not None:
            os.environ["BIGTABLE_EMULATOR_HOST"] = old
        else:
            os.environ.pop("BIGTABLE_EMULATOR_HOST", None)


def _table_name(instance, table_id):
    return instance.name + "/tables/" + table_id


def _cluster_parent(instance, cluster_id=CLUSTER_1):
    return instance.name + "/clusters/" + cluster_id


def _make_table(client, table_id, column_families=("cf",)):
    instance = client.instance(INSTANCE_ID)
    table = instance.table(table_id)
    table.create(column_families={cf: None for cf in column_families})
    return instance, table


def _expire(hours=48):
    return datetime.now(timezone.utc) + timedelta(hours=hours)


def _backup_name(instance, backup_id, cluster_id=CLUSTER_1):
    return _cluster_parent(instance, cluster_id) + "/backups/" + backup_id


def _make_backup(instance, table_id, backup_id, hours=48):
    return instance.table(table_id).backup(
        backup_id, cluster_id=CLUSTER_1, expire_time=_expire(hours)
    )


def _copy_request(instance, cluster_id, backup_id, source_backup, hours=48):
    return {
        "parent": _cluster_parent(instance, cluster_id),
        "backup_id": backup_id,
        "source_backup": source_backup,
        "expire_time": Timestamp(seconds=int(_expire(hours).timestamp())),
    }


# ---- UpdateTable ---------------------------------------------------------


def test_update_table_deletion_protection(client):
    instance, table = _make_table(client, "upd-del-prot")
    name = _table_name(instance, "upd-del-prot")
    api = client.table_admin_client

    op = api.update_table(
        request={
            "table": gba_types.Table(name=name, deletion_protection=True),
            "update_mask": FieldMask(paths=["deletion_protection"]),
        }
    )
    assert op.done()
    assert op.result().deletion_protection
    assert api.get_table(request={"name": name}).deletion_protection

    op = api.update_table(
        request={
            "table": gba_types.Table(name=name, deletion_protection=False),
            "update_mask": FieldMask(paths=["deletion_protection"]),
        }
    )
    assert op.done()
    assert not op.result().deletion_protection
    assert not api.get_table(request={"name": name}).deletion_protection


def test_update_table_missing_table_not_found(client):
    instance = client.instance(INSTANCE_ID)
    with pytest.raises(NotFound):
        client.table_admin_client.update_table(
            request={
                "table": gba_types.Table(
                    name=_table_name(instance, "nope-missing"),
                    deletion_protection=True,
                ),
                "update_mask": FieldMask(paths=["deletion_protection"]),
            }
        )


def test_update_table_unsupported_mask_path(client):
    instance, table = _make_table(client, "upd-bad-mask")
    with pytest.raises(MethodNotImplemented):
        client.table_admin_client.update_table(
            request={
                "table": gba_types.Table(
                    name=_table_name(instance, "upd-bad-mask")
                ),
                "update_mask": FieldMask(paths=["bogus_path"]),
            }
        )


def test_update_table_empty_mask_rejected(client):
    instance, table = _make_table(client, "upd-empty-mask")
    with pytest.raises(InvalidArgument):
        client.table_admin_client.update_table(
            request={
                "table": gba_types.Table(
                    name=_table_name(instance, "upd-empty-mask")
                ),
                "update_mask": FieldMask(paths=[]),
            }
        )


def test_update_table_change_stream_config_retention(client):
    instance, table = _make_table(client, "upd-retention")
    name = _table_name(instance, "upd-retention")
    api = client.table_admin_client

    op = api.update_table(
        request={
            "table": gba_types.Table(
                name=name,
                change_stream_config=gba_types.ChangeStreamConfig(
                    retention_period=Duration(seconds=3600)
                ),
            ),
            "update_mask": FieldMask(paths=["change_stream_config.retention_period"]),
        }
    )
    assert op.done()
    assert op.result().change_stream_config.retention_period.seconds == 3600

    fetched = api.get_table(request={"name": name})
    assert fetched.change_stream_config.retention_period.seconds == 3600


def test_update_table_row_key_schema(client):
    instance, table = _make_table(client, "upd-schema")
    name = _table_name(instance, "upd-schema")
    api = client.table_admin_client

    schema = Type.Struct(
        fields=[
            Type.Struct.Field(
                field_name="uid", type_=Type(bytes_type=Type.Bytes())
            )
        ]
    )

    op = api.update_table(
        request={
            "table": gba_types.Table(name=name, row_key_schema=schema),
            "update_mask": FieldMask(paths=["row_key_schema"]),
        }
    )
    assert op.done()
    assert op.result().row_key_schema.fields[0].field_name == "uid"

    fetched = api.get_table(request={"name": name})
    assert fetched.row_key_schema.fields[0].field_name == "uid"

    # removing the schema without ignore_warnings is rejected
    with pytest.raises(InvalidArgument):
        api.update_table(
            request={
                "table": gba_types.Table(name=name),
                "update_mask": FieldMask(paths=["row_key_schema"]),
            }
        )

    # explicit removal with ignore_warnings succeeds
    op = api.update_table(
        request={
            "table": gba_types.Table(name=name),
            "update_mask": FieldMask(paths=["row_key_schema"]),
            "ignore_warnings": True,
        }
    )
    assert op.done()
    assert not op.result().row_key_schema

    fetched = api.get_table(request={"name": name})
    assert not fetched.row_key_schema


def test_delete_table_blocked_by_deletion_protection(client):
    instance, table = _make_table(client, "dp-delete")
    name = _table_name(instance, "dp-delete")
    api = client.table_admin_client

    api.update_table(
        request={
            "table": gba_types.Table(name=name, deletion_protection=True),
            "update_mask": FieldMask(paths=["deletion_protection"]),
        }
    )

    with pytest.raises(FailedPrecondition):
        api.delete_table(request={"name": name})

    # family create is still allowed
    assert (
        api.modify_column_families(
            request={
                "name": name,
                "modifications": [
                    {"id": "cf2", "create": gba_types.ColumnFamily()}
                ],
            }
        ).name
        == name
    )

    # family drop blocked by protection
    with pytest.raises(FailedPrecondition):
        api.modify_column_families(
            request={
                "name": name,
                "modifications": [{"id": "cf2", "drop": True}],
            }
        )

    # unprotect: family drop succeeds and delete_table succeeds
    api.update_table(
        request={
            "table": gba_types.Table(name=name, deletion_protection=False),
            "update_mask": FieldMask(paths=["deletion_protection"]),
        }
    )
    res = api.modify_column_families(
        request={
            "name": name,
            "modifications": [{"id": "cf2", "drop": True}],
        }
    )
    assert "cf2" not in res.column_families
    api.delete_table(request={"name": name})


# ---- Consistency tokens --------------------------------------------------


def test_consistency_token_lifecycle(client):
    instance, table = _make_table(client, "tok-life")
    name = _table_name(instance, "tok-life")
    api = client.table_admin_client

    token = api.generate_consistency_token(request={"name": name}).consistency_token
    assert token

    # both oneof modes are accepted and reported consistent
    for mode in ("standard_read_remote_writes", "data_boost_read_local_writes"):
        check = api.check_consistency(
            request={"name": name, "consistency_token": token, mode: {}}
        )
        assert check.consistent

    # empty token rejected
    with pytest.raises(InvalidArgument):
        api.check_consistency(
            request={"name": name, "consistency_token": ""}
        )

    # missing table rejected (generate and check)
    missing = _table_name(instance, "tok-missing")
    with pytest.raises(NotFound):
        api.generate_consistency_token(request={"name": missing})
    with pytest.raises(NotFound):
        api.check_consistency(request={"name": missing, "consistency_token": "cst-1"})


# ---- Backups -------------------------------------------------------------


def test_create_backup_and_get(client):
    instance, table = _make_table(client, "bkp-get")

    # write a row so the backup carries a non-zero size_bytes
    row = table.direct_row("size-row")
    row.set_cell("cf", b"q", b"v", timestamp=_expire(0))
    row.commit()

    backup = _make_backup(instance, "bkp-get", "bk-1")

    op = backup.create(cluster_id=CLUSTER_1)
    assert op.done()

    md = op.metadata
    assert md.name == _backup_name(instance, "bk-1")
    assert md.source_table == _table_name(instance, "bkp-get")
    assert md.start_time is not None
    assert md.end_time is not None

    proto = backup.get()
    assert proto is not None
    assert proto.name == _backup_name(instance, "bk-1")
    assert proto.source_table == _table_name(instance, "bkp-get")
    assert proto.state == Backup.State.READY
    assert proto.size_bytes == 1
    # expire_time is stored in the emulator as an absolute timestamp
    assert proto.expire_time is not None
    assert proto.expire_time - _expire(0) > timedelta(hours=40)


def test_create_backup_rejects_past_expire_time(client):
    instance, table = _make_table(client, "bkp-past")
    with pytest.raises(InvalidArgument):
        client.table_admin_client.create_backup(
            request={
                "parent": _cluster_parent(instance),
                "backup_id": "past-1",
                "backup": gba_types.Backup(
                    source_table=_table_name(instance, "bkp-past"),
                    expire_time=_expire(-1),
                ),
            }
        )


def test_update_expire_time(client):
    instance, table = _make_table(client, "bkp-expire")
    api = client.table_admin_client
    backup = _make_backup(instance, "bkp-expire", "bk-expire")
    backup.create(cluster_id=CLUSTER_1)

    new_expire = _expire(72)
    backup.update_expire_time(new_expire)

    proto = backup.get()
    got = proto.expire_time.astimezone(timezone.utc).replace(microsecond=0)
    want = new_expire.astimezone(timezone.utc).replace(microsecond=0)
    assert abs((got - want).total_seconds()) < 2

    # an expire time in the past is rejected
    with pytest.raises(InvalidArgument):
        api.update_backup(
            request={
                "backup": gba_types.Backup(
                    name=_backup_name(instance, "bk-expire"),
                    expire_time=_expire(-1),
                ),
                "update_mask": FieldMask(paths=["expire_time"]),
            }
        )


def test_hot_to_standard_time_rejected_on_standard_backup(client):
    instance, table = _make_table(client, "bkp-hot")
    backup = _make_backup(instance, "bkp-hot", "bk-hot")
    backup.create(cluster_id=CLUSTER_1)

    with pytest.raises(FailedPrecondition):
        client.table_admin_client.update_backup(
            request={
                "backup": gba_types.Backup(
                    name=_backup_name(instance, "bk-hot"),
                    hot_to_standard_time=_expire(0),
                ),
                "update_mask": FieldMask(paths=["hot_to_standard_time"]),
            }
        )


def test_copy_backup(client):
    instance, table = _make_table(client, "bkp-copy")
    backup = _make_backup(instance, "bkp-copy", "src-copy")
    backup.create(cluster_id=CLUSTER_1)
    api = client.table_admin_client

    op = api.copy_backup(
        request=_copy_request(instance, CLUSTER_2, "dst-copy", backup.name)
    )
    assert op.done()

    md = op.metadata
    assert md.name == _backup_name(instance, "dst-copy", CLUSTER_2)
    assert md.source_backup_info.backup == backup.name

    # taken destination rejected
    with pytest.raises(AlreadyExists):
        api.copy_backup(
            request=_copy_request(instance, CLUSTER_2, "dst-copy", backup.name)
        )

    # copying a copied backup is rejected
    with pytest.raises(FailedPrecondition):
        api.copy_backup(
            request=_copy_request(
                instance,
                CLUSTER_2,
                "dst-copy-2",
                _backup_name(instance, "dst-copy", CLUSTER_2),
            )
        )

    # missing source is rejected
    with pytest.raises(NotFound):
        api.copy_backup(
            request=_copy_request(
                instance,
                CLUSTER_2,
                "dst-missing",
                _backup_name(instance, "nope-missing"),
            )
        )

    # out-of-range expire time rejected
    with pytest.raises(InvalidArgument):
        api.copy_backup(
            request=_copy_request(
                instance, CLUSTER_2, "dst-range", backup.name, hours=-1
            )
        )


def test_list_backups_pagination(client):
    instance, table = _make_table(client, "bkp-list")
    # unique cluster so other tables' backups do not pollute this list
    list_parent = instance.name + "/clusters/cluster-list"

    for i in ("bk-a", "bk-b"):
        client.table_admin_client.create_backup(
            request={
                "parent": list_parent,
                "backup_id": i,
                "backup": gba_types.Backup(
                    source_table=_table_name(instance, "bkp-list"),
                    expire_time=_expire(48),
                ),
            }
        )

    api = client.table_admin_client
    page1 = api.list_backups(request={"parent": list_parent, "page_size": 1})
    assert len(page1.backups) == 1
    assert page1.next_page_token

    page2 = api.list_backups(
        request={
            "parent": list_parent,
            "page_size": 1,
            "page_token": page1.next_page_token,
        }
    )
    assert len(page2.backups) == 1

    names = [
        b.name.rsplit("/", 1)[-1]
        for b in list(page1.backups) + list(page2.backups)
    ]
    assert names == sorted(names)
    assert set(names) == {"bk-a", "bk-b"}


def test_delete_backup_missing_not_found(client):
    instance = client.instance(INSTANCE_ID)
    with pytest.raises(NotFound):
        client.table_admin_client.delete_backup(
            request={"name": _backup_name(instance, "nope-missing")}
        )


# ---- RestoreTable --------------------------------------------------------


def test_restore_table_preserves_data(client):
    instance, table = _make_table(client, "restore-src")

    row = table.direct_row("row1")
    row.set_cell("cf", b"q", b"v", timestamp=_expire(0))
    row.commit()

    backup = _make_backup(instance, "restore-src", "bk-restore")
    op = backup.create(cluster_id=CLUSTER_1)
    assert op.done()

    api = client.table_admin_client
    op = table.restore("restored-src", backup_name=backup.name)
    assert op.done()

    md = op.metadata
    assert md.name == _table_name(instance, "restored-src")
    assert md.source_type == RestoreSourceType.BACKUP

    restored_meta = api.get_table(
        request={"name": _table_name(instance, "restored-src")}
    )
    assert restored_meta.restore_info.source_type == RestoreSourceType.BACKUP
    assert restored_meta.restore_info.backup_info.backup == backup.name

    restored_row = instance.table("restored-src").read_row("row1")
    assert restored_row.cell_value("cf", b"q") == b"v"


def test_restore_table_existing_target_rejected(client):
    instance, table = _make_table(client, "restore-target")

    backup = _make_backup(instance, "restore-target", "bk-restore-existing")
    backup.create(cluster_id=CLUSTER_1)

    with pytest.raises(FailedPrecondition):
        table.restore("restore-target", backup_name=backup.name)


def test_restore_table_missing_backup_rejected(client):
    instance, table = _make_table(client, "restore-missing")

    with pytest.raises(NotFound):
        table.restore(
            "restored-missing", backup_name=_backup_name(instance, "nope-missing")
        )


def test_restore_table_after_source_deleted(client):
    instance, table = _make_table(client, "restore-deleted")

    row = table.direct_row("row1")
    row.set_cell("cf", b"q", b"v", timestamp=_expire(0))
    row.commit()

    backup = _make_backup(instance, "restore-deleted", "bk-restore-deleted")
    op = backup.create(cluster_id=CLUSTER_1)
    assert op.done()

    api = client.table_admin_client
    api.delete_table(request={"name": _table_name(instance, "restore-deleted")})

    op = table.restore("restored-deleted", backup_name=backup.name)
    assert op.done()

    md = op.metadata
    assert md.name == _table_name(instance, "restored-deleted")
    assert md.source_type == RestoreSourceType.BACKUP

    restored_meta = api.get_table(
        request={"name": _table_name(instance, "restored-deleted")}
    )
    assert restored_meta.restore_info.source_type == RestoreSourceType.BACKUP
    assert restored_meta.restore_info.backup_info.backup == backup.name

    assert instance.table("restored-deleted").read_row("row1") is None


# ---- IAM policy ------------------------------------------------------------

IAM_ROLE = "roles/bigtable.viewer"
IAM_MEMBER = "user:iam-policy@example.com"


def _set_one_binding(api, resource, role=IAM_ROLE, members=(IAM_MEMBER,)):
    policy = policy_pb2.Policy(
        bindings=[policy_pb2.Binding(role=role, members=list(members))]
    )
    return api.set_iam_policy(request={"resource": resource, "policy": policy})


def test_iam_policy_fresh_table(client):
    instance, table = _make_table(client, "iam-fresh-table")
    api = client.table_admin_client
    name = _table_name(instance, "iam-fresh-table")

    policy = api.get_iam_policy(request={"resource": name})
    assert policy.version == 1
    assert len(policy.bindings) == 0
    assert policy.etag


def test_iam_policy_fresh_backup(client):
    instance, table = _make_table(client, "iam-fresh-backup")
    backup = _make_backup(instance, "iam-fresh-backup", "bk-fresh")
    backup.create(cluster_id=CLUSTER_1)

    api = client.table_admin_client
    policy = api.get_iam_policy(request={"resource": backup.name})
    assert policy.version == 1
    assert len(policy.bindings) == 0
    assert policy.etag


def test_iam_policy_set_round_trip_table(client):
    instance, table = _make_table(client, "iam-set-table")
    api = client.table_admin_client
    name = _table_name(instance, "iam-set-table")

    returned = _set_one_binding(api, name)
    assert len(returned.bindings) == 1
    assert returned.bindings[0].role == IAM_ROLE
    assert list(returned.bindings[0].members) == [IAM_MEMBER]

    got = api.get_iam_policy(request={"resource": name})
    assert len(got.bindings) == 1
    assert got.bindings[0].role == IAM_ROLE
    assert list(got.bindings[0].members) == [IAM_MEMBER]


def test_iam_policy_set_round_trip_backup(client):
    instance, table = _make_table(client, "iam-set-backup")
    backup = _make_backup(instance, "iam-set-backup", "bk-set")
    backup.create(cluster_id=CLUSTER_1)

    api = client.table_admin_client
    returned = _set_one_binding(api, backup.name)
    assert len(returned.bindings) == 1
    assert returned.bindings[0].role == IAM_ROLE
    assert list(returned.bindings[0].members) == [IAM_MEMBER]

    got = api.get_iam_policy(request={"resource": backup.name})
    assert len(got.bindings) == 1
    assert got.bindings[0].role == IAM_ROLE
    assert list(got.bindings[0].members) == [IAM_MEMBER]


def test_iam_policy_binding_condition_round_trip(client):
    instance, table = _make_table(client, "iam-cond")
    api = client.table_admin_client
    name = _table_name(instance, "iam-cond")
    expr = 'request.time < timestamp("2027-01-01T00:00:00Z")'

    policy = policy_pb2.Policy(
        bindings=[
            policy_pb2.Binding(
                role=IAM_ROLE,
                members=[IAM_MEMBER],
                condition=expr_pb2.Expr(expression=expr),
            )
        ]
    )
    api.set_iam_policy(request={"resource": name, "policy": policy})

    got = api.get_iam_policy(request={"resource": name})
    assert got.bindings[0].condition.expression == expr


def test_iam_permissions_table(client):
    instance, table = _make_table(client, "iam-perms")
    api = client.table_admin_client
    name = _table_name(instance, "iam-perms")
    perms = ["bigtable.tables.readRows", "bigtable.tables.get"]

    resp = api.test_iam_permissions(request={"resource": name, "permissions": perms})
    assert list(resp.permissions) == perms


def test_iam_permissions_backup(client):
    instance, table = _make_table(client, "iam-perms-backup")
    backup = _make_backup(instance, "iam-perms-backup", "bk-perms")
    backup.create(cluster_id=CLUSTER_1)

    api = client.table_admin_client
    perms = ["bigtable.tables.readRows", "bigtable.tables.get"]

    resp = api.test_iam_permissions(
        request={"resource": backup.name, "permissions": perms}
    )
    assert list(resp.permissions) == perms


def test_iam_policy_missing_table_not_found(client):
    instance = client.instance(INSTANCE_ID)
    api = client.table_admin_client
    missing = _table_name(instance, "iam-missing")

    with pytest.raises(NotFound):
        api.get_iam_policy(request={"resource": missing})
    with pytest.raises(NotFound):
        api.set_iam_policy(request={"resource": missing, "policy": policy_pb2.Policy()})
    with pytest.raises(NotFound):
        api.test_iam_permissions(
            request={"resource": missing, "permissions": ["bigtable.tables.get"]}
        )


def test_iam_policy_missing_backup_not_found(client):
    instance = client.instance(INSTANCE_ID)
    api = client.table_admin_client
    missing = _backup_name(instance, "bk-missing")

    with pytest.raises(NotFound):
        api.get_iam_policy(request={"resource": missing})
    with pytest.raises(NotFound):
        api.set_iam_policy(request={"resource": missing, "policy": policy_pb2.Policy()})
    with pytest.raises(NotFound):
        api.test_iam_permissions(
            request={"resource": missing, "permissions": ["bigtable.tables.get"]}
        )


def test_iam_policy_reset_after_backup_recreate(client):
    instance, table = _make_table(client, "iam-del-src")
    backup = _make_backup(instance, "iam-del-src", "bk-del")
    backup.create(cluster_id=CLUSTER_1)
    name = backup.name

    api = client.table_admin_client
    _set_one_binding(api, name)
    api.delete_backup(request={"name": name})

    backup2 = _make_backup(instance, "iam-del-src", "bk-del")
    backup2.create(cluster_id=CLUSTER_1)

    fresh = api.get_iam_policy(request={"resource": name})
    assert len(fresh.bindings) == 0
