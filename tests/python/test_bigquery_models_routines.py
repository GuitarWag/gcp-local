"""BigQuery models, routines and service account email.

Uses the real google-cloud-bigquery SDK against the emulator. A model is
seeded via the admin-only route POST /admin/bigquery/models (raw requests),
then models and routines are exercised through the SDK: list / get / update /
delete, with NotFound after delete. The service account email is checked with
get_service_account_email(). Raw-request checks cover PATCH on a missing model
and duplicate routine insert.

Routine IAM verbs have no Python SDK surface; they are covered by Go and raw
REST tests, so they are not faked here.
"""

import pytest
import requests
from google.auth.credentials import AnonymousCredentials
from google.cloud import bigquery
from google.cloud.exceptions import NotFound

PROJECT = "local-project"
DATASET = "models-routines-ds"
MODEL_ID = "test-model"
ROUTINE_ID = "test-routine"


def _client(url):
    return bigquery.Client(
        project=PROJECT,
        credentials=AnonymousCredentials(),
        client_options={"api_endpoint": url},
    )


@pytest.fixture
def emulator_url_and_client(emulator_url):
    client = _client(emulator_url)
    client.create_dataset(
        bigquery.Dataset(bigquery.DatasetReference(PROJECT, DATASET)),
        exists_ok=True,
    )
    return emulator_url, client


def _seed_model(url, model_id, friendly_name=None, description=None, labels=None):
    body = {"datasetId": DATASET, "modelId": model_id}
    if friendly_name is not None:
        body["friendlyName"] = friendly_name
    if description is not None:
        body["description"] = description
    if labels is not None:
        body["labels"] = labels
    r = requests.post(f"{url}/admin/bigquery/models", json=body)
    assert r.status_code == 200, r.text
    return r.json()


def test_model_lifecycle(emulator_url_and_client):
    url, client = emulator_url_and_client

    seed = _seed_model(
        url,
        MODEL_ID,
        friendly_name="seed-model",
        description="seed description",
        labels={"team": "data"},
    )
    assert seed["kind"] == "bigquery#model"
    assert seed["modelReference"]["projectId"] == PROJECT
    assert seed["modelReference"]["datasetId"] == DATASET
    assert seed["modelReference"]["modelId"] == MODEL_ID

    ref = f"{PROJECT}.{DATASET}.{MODEL_ID}"

    models = list(client.list_models(bigquery.DatasetReference(PROJECT, DATASET)))
    assert any(m.model_id == MODEL_ID for m in models), (
        f"model not in list_models: {[m.model_id for m in models]}"
    )

    model = client.get_model(ref)
    assert model.model_id == MODEL_ID
    assert model.project == PROJECT
    assert model.dataset_id == DATASET
    assert model.friendly_name == "seed-model"
    assert model.description == "seed description"
    assert model.labels == {"team": "data"}

    model.friendly_name = "renamed-model"
    model.description = "updated description"
    model.labels = {"team": "ml", "env": "test"}
    updated = client.update_model(
        model, ["friendly_name", "description", "labels"]
    )

    assert updated.friendly_name == "renamed-model"
    assert updated.description == "updated description"
    assert updated.labels == {"team": "ml", "env": "test"}

    refetched = client.get_model(ref)
    assert refetched.friendly_name == "renamed-model"
    assert refetched.description == "updated description"
    assert refetched.labels == {"team": "ml", "env": "test"}
    assert refetched.model_id == MODEL_ID

    client.delete_model(ref)
    with pytest.raises(NotFound):
        client.get_model(ref)

    remaining = list(client.list_models(bigquery.DatasetReference(PROJECT, DATASET)))
    assert not any(m.model_id == MODEL_ID for m in remaining)


def test_routine_lifecycle(emulator_url_and_client):
    url, client = emulator_url_and_client

    routine = bigquery.Routine(f"{PROJECT}.{DATASET}.{ROUTINE_ID}")
    routine.type_ = "FUNCTION"
    routine.language = "SQL"
    routine.body = "SELECT 1"
    routine.description = "test routine"

    created = client.create_routine(routine)
    assert created.routine_id == ROUTINE_ID
    assert created.project == PROJECT
    assert created.dataset_id == DATASET
    assert created.type_ == "FUNCTION"
    assert created.body == "SELECT 1"
    assert created.description == "test routine"

    routines = list(client.list_routines(bigquery.DatasetReference(PROJECT, DATASET)))
    assert any(r.routine_id == ROUTINE_ID for r in routines), (
        f"routine not in list_routines: {[r.routine_id for r in routines]}"
    )

    ref = f"{PROJECT}.{DATASET}.{ROUTINE_ID}"
    fetched = client.get_routine(ref)
    assert fetched.routine_id == ROUTINE_ID
    assert fetched.type_ == "FUNCTION"
    assert fetched.language == "SQL"
    assert fetched.body == "SELECT 1"
    assert fetched.description == "test routine"
    assert fetched.reference is not None
    assert fetched.reference.dataset_id == DATASET

    fetched.description = "updated routine"
    updated = client.update_routine(
        fetched, ["type_", "language", "body", "description"]
    )
    assert updated.description == "updated routine"
    assert updated.type_ == "FUNCTION"
    assert updated.language == "SQL"
    assert updated.body == "SELECT 1"

    refetched = client.get_routine(ref)
    assert refetched.description == "updated routine"
    assert refetched.type_ == "FUNCTION"
    assert refetched.body == "SELECT 1"

    client.delete_routine(ref)
    with pytest.raises(NotFound):
        client.get_routine(ref)

    remaining = list(client.list_routines(bigquery.DatasetReference(PROJECT, DATASET)))
    assert not any(r.routine_id == ROUTINE_ID for r in remaining)


def test_service_account_email(emulator_url_and_client):
    _, client = emulator_url_and_client

    email = client.get_service_account_email()
    assert email == f"gcp-local@{PROJECT}.iam.gserviceaccount.com"


def test_raw_requests_missing_model_and_duplicate_routine(emulator_url_and_client):
    url, client = emulator_url_and_client
    base = f"{url}/bigquery/v2/projects/{PROJECT}"

    missing_model = "missing-model"
    r = requests.patch(
        f"{base}/datasets/{DATASET}/models/{missing_model}",
        json={"description": "nope"},
    )
    assert r.status_code == 404, r.text

    dup_id = "duplicate-routine"
    routine = bigquery.Routine(f"{PROJECT}.{DATASET}.{dup_id}")
    routine.type_ = "FUNCTION"
    routine.body = "SELECT 1"
    routine.description = "duplicate probe"
    client.create_routine(routine)
    try:
        r = requests.post(
            f"{base}/datasets/{DATASET}/routines",
            json={
                "routineReference": {
                    "projectId": PROJECT,
                    "datasetId": DATASET,
                    "routineId": dup_id,
                },
                "routineType": "FUNCTION",
                "definitionBody": "SELECT 1",
                "description": "duplicate",
            },
        )
        assert r.status_code == 409, r.text
    finally:
        client.delete_routine(f"{PROJECT}.{DATASET}.{dup_id}", not_found_ok=True)
