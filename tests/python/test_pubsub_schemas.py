import os

import pytest
import requests

import google.pubsub_v1.types.schema as st

PROJECT = "local-project"
PROJECT_PATH = f"projects/{PROJECT}"
AVRO_DEFINITION = '{"type":"record","name":"GeoPoint","fields":[{"name":"latitude","type":"double"}]}'


@pytest.fixture
def schema_client(emulator):
    from google.cloud import pubsub_v1

    os.environ["PUBSUB_EMULATOR_HOST"] = emulator["host"]
    os.environ["PUBSUB_PROJECT_ID"] = PROJECT
    yield pubsub_v1.SchemaServiceClient()
    os.environ.pop("PUBSUB_EMULATOR_HOST", None)


def test_pubsub_schemas_sdk(schema_client):
    from google.api_core.exceptions import AlreadyExists, InvalidArgument, NotFound

    # Create
    created = schema_client.create_schema(
        parent=PROJECT_PATH,
        schema=st.Schema(type_=st.Schema.Type.AVRO, definition=AVRO_DEFINITION),
        schema_id="py-lifecycle",
    )
    assert created.name == f"{PROJECT_PATH}/schemas/py-lifecycle"
    assert created.type_ == st.Schema.Type.AVRO
    assert created.definition == AVRO_DEFINITION
    assert created.revision_id
    original_revision = created.revision_id

    # Duplicate create fails ALREADY_EXISTS
    with pytest.raises(AlreadyExists):
        schema_client.create_schema(
            parent=PROJECT_PATH,
            schema=st.Schema(type_=st.Schema.Type.AVRO, definition=AVRO_DEFINITION),
            schema_id="py-lifecycle",
        )

    # Get: unset view returns FULL (definition present)
    full = schema_client.get_schema(name=f"{PROJECT_PATH}/schemas/py-lifecycle")
    assert full.name == f"{PROJECT_PATH}/schemas/py-lifecycle"
    assert full.type_ == st.Schema.Type.AVRO
    assert full.definition == AVRO_DEFINITION
    assert full.revision_id == original_revision

    # Get BASIC: definition omitted
    basic = schema_client.get_schema(
        request=st.GetSchemaRequest(
            name=f"{PROJECT_PATH}/schemas/py-lifecycle", view=st.SchemaView.BASIC
        )
    )
    assert basic.name == f"{PROJECT_PATH}/schemas/py-lifecycle"
    assert basic.definition in ("", None)

    # List: unset view returns BASIC (definition omitted)
    listed = schema_client.list_schemas(
        request=st.ListSchemasRequest(parent=PROJECT_PATH)
    )
    names = [s.name for s in listed.schemas]
    assert f"{PROJECT_PATH}/schemas/py-lifecycle" in names
    for s in listed.schemas:
        if s.name == f"{PROJECT_PATH}/schemas/py-lifecycle":
            assert s.definition in ("", None)
            assert s.revision_id == original_revision

    # Cross-project list must not leak local-project schemas
    cross = schema_client.list_schemas(
        request=st.ListSchemasRequest(parent="projects/other-project")
    )
    assert not any(s.name.startswith("projects/local-project/") for s in cross.schemas)

    # Commit a new revision; it becomes the head
    committed = schema_client.commit_schema(
        name=f"{PROJECT_PATH}/schemas/py-lifecycle",
        schema=st.Schema(
            type_=st.Schema.Type.PROTOCOL_BUFFER,
            definition='syntax = "proto3"; message Point { double lat = 1; }',
        ),
    )
    assert committed.revision_id
    assert committed.revision_id != original_revision
    assert committed.type_ == st.Schema.Type.PROTOCOL_BUFFER
    assert committed.definition

    # ListSchemaRevisions: newest first, head is the committed revision
    revisions = schema_client.list_schema_revisions(
        request=st.ListSchemaRevisionsRequest(
            name=f"{PROJECT_PATH}/schemas/py-lifecycle"
        )
    )
    assert len(revisions.schemas) == 2
    assert revisions.schemas[0].revision_id == committed.revision_id
    assert revisions.schemas[1].revision_id == original_revision

    # Rollback to the original revision; a fresh revision is created and becomes head
    rolled_back = schema_client.rollback_schema(
        name=f"{PROJECT_PATH}/schemas/py-lifecycle",
        revision_id=original_revision,
    )
    assert rolled_back.revision_id
    assert rolled_back.revision_id != original_revision
    assert rolled_back.revision_id != committed.revision_id
    assert rolled_back.type_ == st.Schema.Type.AVRO
    assert rolled_back.definition == AVRO_DEFINITION

    revisions = schema_client.list_schema_revisions(
        request=st.ListSchemaRevisionsRequest(
            name=f"{PROJECT_PATH}/schemas/py-lifecycle"
        )
    )
    assert len(revisions.schemas) == 3
    assert revisions.schemas[0].revision_id == rolled_back.revision_id

    # Get a specific revision by @revisionId
    specific = schema_client.get_schema(
        name=f"{PROJECT_PATH}/schemas/py-lifecycle@{original_revision}"
    )
    assert specific.revision_id == original_revision
    assert specific.definition == AVRO_DEFINITION

    # Delete the head revision (the rolled-back one); the committed revision
    # becomes the head again
    remaining = schema_client.delete_schema_revision(
        name=f"{PROJECT_PATH}/schemas/py-lifecycle",
        revision_id=rolled_back.revision_id,
    )
    assert remaining.revision_id == committed.revision_id

    revisions = schema_client.list_schema_revisions(
        request=st.ListSchemaRevisionsRequest(
            name=f"{PROJECT_PATH}/schemas/py-lifecycle"
        )
    )
    assert len(revisions.schemas) == 2
    assert rolled_back.revision_id not in {s.revision_id for s in revisions.schemas}

    # Delete removes the schema; later get fails NOT_FOUND
    schema_client.delete_schema(name=f"{PROJECT_PATH}/schemas/py-lifecycle")
    with pytest.raises(NotFound):
        schema_client.get_schema(name=f"{PROJECT_PATH}/schemas/py-lifecycle")


def test_pubsub_schemas_validation_errors(schema_client):
    from google.api_core.exceptions import InvalidArgument, NotFound

    # Get of a missing schema fails NOT_FOUND
    with pytest.raises(NotFound):
        schema_client.get_schema(name=f"{PROJECT_PATH}/schemas/py-missing")

    # ValidateSchema with an empty definition fails INVALID_ARGUMENT
    with pytest.raises(InvalidArgument):
        schema_client.validate_schema(
            request=st.ValidateSchemaRequest(
                parent=PROJECT_PATH,
                schema=st.Schema(type_=st.Schema.Type.AVRO, definition=""),
            )
        )

    # ValidateSchema with an unspecified type fails INVALID_ARGUMENT
    with pytest.raises(InvalidArgument):
        schema_client.validate_schema(
            request=st.ValidateSchemaRequest(
                parent=PROJECT_PATH,
                schema=st.Schema(
                    type_=st.Schema.Type.TYPE_UNSPECIFIED,
                    definition=AVRO_DEFINITION,
                ),
            )
        )

    # ValidateMessage ad-hoc with an empty definition fails INVALID_ARGUMENT
    with pytest.raises(InvalidArgument):
        schema_client.validate_message(
            {
                "parent": PROJECT_PATH,
                "schema": st.Schema(
                    type_=st.Schema.Type.AVRO, definition=""
                ),
                "message": b"hello",
                "encoding": 1,
            }
        )

    # ValidateMessage by ID with a missing schema fails NOT_FOUND
    with pytest.raises(NotFound):
        schema_client.validate_message(
            {
                "parent": PROJECT_PATH,
                "name": f"{PROJECT_PATH}/schemas/py-missing",
                "message": b"hello",
                "encoding": 1,
            }
        )

    # ValidateSchema on a valid config succeeds
    schema_client.validate_schema(
        request=st.ValidateSchemaRequest(
            parent=PROJECT_PATH,
            schema=st.Schema(type_=st.Schema.Type.AVRO, definition=AVRO_DEFINITION),
        )
    )

    # ValidateMessage by ID on an existing schema succeeds
    created = schema_client.create_schema(
        parent=PROJECT_PATH,
        schema=st.Schema(type_=st.Schema.Type.AVRO, definition=AVRO_DEFINITION),
        schema_id="py-validate",
    )
    schema_client.validate_message(
        {
            "parent": PROJECT_PATH,
            "name": created.name,
            "message": b"hello",
            "encoding": 1,
        }
    )

    # ValidateMessage ad-hoc with a valid definition succeeds
    schema_client.validate_message(
        {
            "parent": PROJECT_PATH,
            "schema": st.Schema(
                type_=st.Schema.Type.AVRO, definition=AVRO_DEFINITION
            ),
            "message": b"hello",
            "encoding": 1,
        }
    )

    # Delete the only revision of the schema; fails INVALID_ARGUMENT
    revision_id = created.revision_id
    with pytest.raises(InvalidArgument):
        schema_client.delete_schema_revision(
            name=created.name, revision_id=revision_id
        )


def test_pubsub_schemas_rest(emulator_url):
    base = f"{emulator_url}/v1/projects/{PROJECT}/schemas"

    # Create
    r = requests.post(
        f"{base}?schemaId=py-rest",
        json={"type": "AVRO", "definition": AVRO_DEFINITION},
    )
    assert r.status_code == 200, r.text
    created = r.json()
    assert created["name"] == f"{PROJECT_PATH}/schemas/py-rest"
    assert created["type"] == "AVRO"
    assert created["definition"] == AVRO_DEFINITION
    assert created["revisionId"]
    original_revision = created["revisionId"]

    # Duplicate create -> 409
    r = requests.post(
        f"{base}?schemaId=py-rest",
        json={"type": "AVRO", "definition": AVRO_DEFINITION},
    )
    assert r.status_code == 409, r.text

    # Get FULL (unset) and BASIC
    r = requests.get(f"{base}/py-rest")
    assert r.status_code == 200, r.text
    assert r.json()["definition"] == AVRO_DEFINITION

    r = requests.get(f"{base}/py-rest?view=BASIC")
    assert r.status_code == 200, r.text
    assert not r.json().get("definition")

    # List
    r = requests.get(base)
    assert r.status_code == 200, r.text
    names = [s["name"] for s in r.json()["schemas"]]
    assert f"{PROJECT_PATH}/schemas/py-rest" in names

    # Missing schema -> 404
    r = requests.get(f"{base}/py-rest-missing")
    assert r.status_code == 404, r.text

    # Commit
    r = requests.post(
        f"{base}/py-rest:commit",
        json={
            "schema": {
                "type": "AVRO",
                "definition": '{"type":"record","name":"Updated","fields":[]}',
            }
        },
    )
    assert r.status_code == 200, r.text
    committed = r.json()
    assert committed["revisionId"]
    assert committed["revisionId"] != original_revision

    # ListRevisions: newest first, head is the committed revision
    r = requests.get(f"{base}/py-rest:listRevisions")
    assert r.status_code == 200, r.text
    revisions = r.json()["schemas"]
    assert len(revisions) == 2
    assert revisions[0]["revisionId"] == committed["revisionId"]

    # Rollback to the original revision: fresh id, becomes head
    r = requests.post(
        f"{base}/py-rest:rollback",
        json={"revisionId": original_revision},
    )
    assert r.status_code == 200, r.text
    rolled_back = r.json()
    assert rolled_back["revisionId"]
    assert rolled_back["revisionId"] != original_revision
    assert rolled_back["revisionId"] != committed["revisionId"]

    # DeleteRevision of the head (rolled-back revision); the committed revision
    # becomes the head
    r = requests.delete(f"{base}/py-rest@{rolled_back['revisionId']}:deleteRevision")
    assert r.status_code == 200, r.text
    assert r.json()["revisionId"] == committed["revisionId"]

    # Validate
    r = requests.post(
        f"{emulator_url}/v1/projects/{PROJECT}/schemas:validate",
        json={
            "schema": {"type": "AVRO", "definition": AVRO_DEFINITION},
        },
    )
    assert r.status_code == 204, r.text

    # ValidateMessage (stored schema by name)
    r = requests.post(
        f"{emulator_url}/v1/projects/{PROJECT}/schemas:validateMessage",
        json={
            "name": f"{PROJECT_PATH}/schemas/py-rest",
            "message": "aGVsbG8=",
        },
    )
    assert r.status_code == 204, r.text

    # ValidateMessage with neither name nor schema -> 400
    r = requests.post(
        f"{emulator_url}/v1/projects/{PROJECT}/schemas:validateMessage",
        json={"message": "aGVsbG8="},
    )
    assert r.status_code == 400, r.text

    # Delete removes the schema; later get fails 404
    r = requests.delete(f"{base}/py-rest")
    assert r.status_code == 204, r.text
    r = requests.get(f"{base}/py-rest")
    assert r.status_code == 404, r.text

    # Create without schemaId assigns a generated id; GET returns it
    r = requests.post(
        base,
        json={"type": "AVRO", "definition": AVRO_DEFINITION},
    )
    assert r.status_code == 200, r.text
    generated = r.json()
    assert generated["name"].startswith(f"{PROJECT_PATH}/schemas/schema-")
    r = requests.get(f"{emulator_url}/v1/{generated['name']}")
    assert r.status_code == 200, r.text
