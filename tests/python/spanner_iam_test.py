"""Python SDK tests for the Spanner database IAM surface.

Gets/sets/tests IAM policies on databases throughout the emulator, plus the
DropDatabase cleanup side effect (recreated databases start with an empty
policy). Mirrors the Go tests in tests/go/spanner_iam_test.go.
"""

import grpc
import pytest
from google.api_core.exceptions import InvalidArgument, NotFound
from google.cloud.spanner_admin_database_v1 import DatabaseAdminClient
from google.cloud.spanner_admin_database_v1.services.database_admin import transports
from google.iam.v1 import policy_pb2

PARENT = "projects/local-project/instances/test"
IAM_ROLE = "roles/spanner.databaseAdmin"
IAM_MEMBER = "user:iam-test@example.com"


@pytest.fixture()
def client(emulator):
    channel = grpc.insecure_channel(emulator["host"])
    transport = transports.DatabaseAdminGrpcTransport(channel=channel)
    yield DatabaseAdminClient(transport=transport)


def _create_database(client, db_id):
    op = client.create_database(
        request={"parent": PARENT, "create_statement": f"CREATE DATABASE `{db_id}`"}
    )
    op.result(timeout=30)
    return PARENT + "/databases/" + db_id


def _fresh_policy(client, db):
    return client.get_iam_policy(request={"resource": db})


def test_fresh_database_policy_is_empty(client):
    db = _create_database(client, "iam-fresh")
    policy = _fresh_policy(client, db)
    assert policy.version == 1
    assert len(policy.bindings) == 0
    assert policy.etag


def test_set_and_get_policy_round_trip(client):
    db = _create_database(client, "iam-roundtrip")
    fresh = _fresh_policy(client, db)

    policy = policy_pb2.Policy(
        version=1,
        bindings=[policy_pb2.Binding(role=IAM_ROLE, members=[IAM_MEMBER])],
    )
    returned = client.set_iam_policy(request={"resource": db, "policy": policy})
    assert len(returned.bindings) == 1
    assert returned.bindings[0].role == IAM_ROLE
    assert list(returned.bindings[0].members) == [IAM_MEMBER]
    assert bytes(returned.etag) != bytes(fresh.etag)

    got = client.get_iam_policy(request={"resource": db})
    assert len(got.bindings) == 1
    assert got.bindings[0].role == IAM_ROLE
    assert list(got.bindings[0].members) == [IAM_MEMBER]
    assert bytes(got.etag) == bytes(returned.etag)


def test_set_then_test_iam_permissions_echoes_list(client):
    db = _create_database(client, "iam-perms")
    policy = policy_pb2.Policy(
        version=1,
        bindings=[policy_pb2.Binding(role=IAM_ROLE, members=[IAM_MEMBER])],
    )
    client.set_iam_policy(request={"resource": db, "policy": policy})

    resp = client.test_iam_permissions(
        request={
            "resource": db,
            "permissions": ["spanner.databases.get", "spanner.databases.list"],
        }
    )
    assert list(resp.permissions) == ["spanner.databases.get", "spanner.databases.list"]


def test_dropped_database_is_not_found_and_recreated_is_empty(client):
    db = _create_database(client, "iam-drop")
    policy = policy_pb2.Policy(
        version=1,
        bindings=[policy_pb2.Binding(role=IAM_ROLE, members=[IAM_MEMBER])],
    )
    client.set_iam_policy(request={"resource": db, "policy": policy})

    client.drop_database(request={"database": db})

    with pytest.raises(NotFound):
        client.get_iam_policy(request={"resource": db})

    db2 = _create_database(client, "iam-drop")
    recreated = client.get_iam_policy(request={"resource": db2})
    assert len(recreated.bindings) == 0
    assert recreated.version == 1


def test_iam_on_missing_database_is_not_found(client):
    missing = PARENT + "/databases/iam-missing"
    with pytest.raises(NotFound):
        client.get_iam_policy(request={"resource": missing})
    with pytest.raises(NotFound):
        client.set_iam_policy(
            request={"resource": missing, "policy": policy_pb2.Policy(version=1)}
        )
    with pytest.raises(NotFound):
        client.test_iam_permissions(request={"resource": missing})


def test_iam_on_malformed_resource_is_invalid_argument(client):
    for resource in [
        "bogus",
        "projects/local-project/instances/test",
    ]:
        with pytest.raises(InvalidArgument):
            client.get_iam_policy(request={"resource": resource})
        with pytest.raises(InvalidArgument):
            client.set_iam_policy(
                request={"resource": resource, "policy": policy_pb2.Policy(version=1)}
            )
        with pytest.raises(InvalidArgument):
            client.test_iam_permissions(request={"resource": resource})
