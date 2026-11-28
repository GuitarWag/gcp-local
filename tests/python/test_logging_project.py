"""Python SDK tests for the logging project config surface (#135).

Covers projects.logs list/delete, and sinks, metrics and exclusions
CRUD, plus the GCP error bodies (404 notFound, 409 alreadyExists).

The high-level google.cloud.logging.Client with ``_use_grpc=False``
talks JSON REST and hits exactly the emulator paths. The generated
logging_v2 gapic clients ship no REST transport in any released
version (checked 3.10.0-3.17.1), so ``transport="rest"`` is not
available; the high-level client is the real-SDK REST surface. The
high-level client has no logs.list and no exclusions API, so those
use requests on the same wire paths (same pattern as
test_logging_monitoring.py). Error bodies are asserted with requests
because the SDK hides the response body inside the exception.
"""

import requests
import pytest
from google.api_core.exceptions import NotFound
from google.auth.credentials import AnonymousCredentials
from google.cloud import logging_v2


PROJECT = "local-project"


@pytest.fixture
def logging_client(emulator_url):
    return logging_v2.Client(
        project=PROJECT,
        credentials=AnonymousCredentials(),
        _use_grpc=False,
        client_options={"api_endpoint": emulator_url},
    )


def _write_log(emulator_url, log_id, texts):
    client = logging_v2.Client(
        project=PROJECT,
        credentials=AnonymousCredentials(),
        _use_grpc=False,
        client_options={"api_endpoint": emulator_url},
    )
    logger = client.logger(log_id)
    for t in texts:
        logger.log_text(t)


def _logs_list(emulator_url, project=PROJECT):
    r = requests.get(f"{emulator_url}/v2/projects/{project}/logs")
    assert r.status_code == 200, r.text
    return r.json()


def _assert_error_body(r, code):
    assert r.status_code == code, r.text
    err = r.json()["error"]
    assert err["code"] == code
    assert err["message"]


def test_logs_list_and_delete_lifecycle(emulator_url):
    log = f"projects/{PROJECT}/logs/py-proj-log"

    _write_log(emulator_url, "py-proj-log", ["one", "two"])

    body = _logs_list(emulator_url)
    assert log in body.get("logNames", [])

    r = requests.delete(f"{emulator_url}/v2/projects/{PROJECT}/logs/py-proj-log")
    assert r.status_code == 204, r.text
    assert r.text == ""

    body = _logs_list(emulator_url)
    assert log not in body.get("logNames", [])

    # The log reappears when it receives new entries.
    _write_log(emulator_url, "py-proj-log", ["three"])
    body = _logs_list(emulator_url)
    assert log in body.get("logNames", [])


def test_logs_list_full_resource_names_sorted(emulator_url):
    _write_log(emulator_url, "py-aaa", ["x"])
    _write_log(emulator_url, "py-bbb", ["y"])

    body = _logs_list(emulator_url)
    names = body.get("logNames", [])
    a = f"projects/{PROJECT}/logs/py-aaa"
    b = f"projects/{PROJECT}/logs/py-bbb"
    assert a in names and b in names
    assert names.index(a) < names.index(b)


def test_logs_delete_missing_log_404(emulator_url):
    r = requests.delete(f"{emulator_url}/v2/projects/{PROJECT}/logs/py-no-such-log")
    _assert_error_body(r, 404)


def test_sink_crud_roundtrip(logging_client):
    sink = logging_client.sink(
        "py-sink",
        filter_='severity="ERROR"',
        destination="storage.googleapis.com/py-bucket",
    )
    sink.create()

    assert sink.exists()
    assert sink.destination == "storage.googleapis.com/py-bucket"
    assert sink.filter_ == 'severity="ERROR"'
    assert sink.writer_identity

    fresh = logging_v2.Sink.from_api_repr(
        logging_client.sinks_api.sink_get(sink.full_name), logging_client
    )
    assert fresh.name == "py-sink"
    assert fresh.destination == "storage.googleapis.com/py-bucket"
    assert fresh.filter_ == 'severity="ERROR"'

    sinks = list(logging_client.list_sinks())
    assert "py-sink" in [s.name for s in sinks]

    sink.filter_ = 'severity="WARNING"'
    sink.update()
    assert sink.filter_ == 'severity="WARNING"'

    reloaded = logging_client.sink("py-sink")
    reloaded.reload()
    assert reloaded.filter_ == 'severity="WARNING"'
    assert reloaded.writer_identity == sink.writer_identity

    sink.delete()
    assert not sink.exists()


def test_sink_create_duplicate_conflict_409(emulator_url):
    r = requests.post(
        f"{emulator_url}/v2/projects/{PROJECT}/sinks",
        json={
            "name": "py-dup-sink",
            "destination": "storage.googleapis.com/py-bucket",
            "filter": 'severity="ERROR"',
        },
    )
    assert r.status_code == 200, r.text
    created = r.json()
    assert created["name"] == "py-dup-sink"
    assert created["writerIdentity"]
    assert created["resourceName"] == f"projects/{PROJECT}/sinks/py-dup-sink"

    r = requests.post(
        f"{emulator_url}/v2/projects/{PROJECT}/sinks",
        json={"name": "py-dup-sink", "destination": "storage.googleapis.com/py-bucket"},
    )
    _assert_error_body(r, 409)


def test_sink_get_missing_404(emulator_url):
    r = requests.get(f"{emulator_url}/v2/projects/{PROJECT}/sinks/py-no-such-sink")
    _assert_error_body(r, 404)


def test_sink_delete_missing_404(emulator_url):
    r = requests.delete(f"{emulator_url}/v2/projects/{PROJECT}/sinks/py-no-such-sink")
    _assert_error_body(r, 404)


def test_metric_crud_roundtrip(logging_client):
    metric = logging_client.metric(
        "py-metric", filter_='severity="ERROR"', description="count errors"
    )
    metric.create()
    assert metric.exists()

    data = logging_client.metrics_api.metric_get(PROJECT, "py-metric")
    assert data["name"] == "py-metric"
    assert data["filter"] == 'severity="ERROR"'
    assert data["description"] == "count errors"
    assert data["resourceName"] == f"projects/{PROJECT}/metrics/py-metric"

    metrics = list(logging_client.list_metrics())
    assert "py-metric" in [m.name for m in metrics]

    metric.filter_ = 'severity="WARNING"'
    metric.description = "count warnings"
    metric.update()

    reloaded = logging_client.metric("py-metric")
    reloaded.reload()
    assert reloaded.filter_ == 'severity="WARNING"'
    assert reloaded.description == "count warnings"

    metric.delete()
    assert not metric.exists()


def test_metric_get_missing_404(emulator_url):
    r = requests.get(f"{emulator_url}/v2/projects/{PROJECT}/metrics/py-no-such-metric")
    _assert_error_body(r, 404)


def test_metric_delete_missing_404(emulator_url):
    r = requests.delete(
        f"{emulator_url}/v2/projects/{PROJECT}/metrics/py-no-such-metric"
    )
    _assert_error_body(r, 404)


def test_metric_create_duplicate_conflict_409(emulator_url):
    r = requests.post(
        f"{emulator_url}/v2/projects/{PROJECT}/metrics",
        json={"name": "py-dup-metric", "filter": 'severity="ERROR"'},
    )
    assert r.status_code == 200, r.text
    r = requests.post(
        f"{emulator_url}/v2/projects/{PROJECT}/metrics",
        json={"name": "py-dup-metric", "filter": 'severity="ERROR"'},
    )
    _assert_error_body(r, 409)


def test_metric_update_name_mismatch_400(emulator_url):
    r = requests.put(
        f"{emulator_url}/v2/projects/{PROJECT}/metrics/py-mismatch",
        json={"name": "py-other-name", "filter": 'severity="ERROR"'},
    )
    _assert_error_body(r, 400)


def test_metric_percent_encoded_id(emulator_url):
    # Spec wire note: a metric id may contain '/', URL-encoded in the
    # path (id py/nginx/requests -> path py%2Fnginx%2Frequests) and
    # stored raw.
    base = f"{emulator_url}/v2/projects/{PROJECT}/metrics"
    r = requests.post(
        base, json={"name": "py/nginx/requests", "filter": "severity>=INFO"}
    )
    assert r.status_code == 200, r.text

    r = requests.get(f"{base}/py%2Fnginx%2Frequests")
    assert r.status_code == 200, r.text
    assert r.json()["name"] == "py/nginx/requests"
    assert r.json()["filter"] == "severity>=INFO"

    r = requests.put(
        f"{base}/py%2Fnginx%2Frequests",
        json={"name": "py/nginx/requests", "filter": "severity>=WARNING"},
    )
    assert r.status_code == 200, r.text
    assert r.json()["filter"] == "severity>=WARNING"

    r = requests.delete(f"{base}/py%2Fnginx%2Frequests")
    assert r.status_code == 204, r.text


def test_exclusion_crud_roundtrip(emulator_url):
    base = f"{emulator_url}/v2/projects/{PROJECT}/exclusions"
    r = requests.post(
        base,
        json={
            "name": "py-exclusion",
            "filter": 'severity="DEBUG"',
            "description": "drop debug",
        },
    )
    assert r.status_code == 200, r.text
    created = r.json()
    assert created["name"] == "py-exclusion"
    assert created["filter"] == 'severity="DEBUG"'
    assert created["description"] == "drop debug"
    assert created["createTime"]
    assert created["updateTime"]

    r = requests.get(f"{base}/py-exclusion")
    assert r.status_code == 200, r.text
    assert r.json()["filter"] == 'severity="DEBUG"'

    r = requests.get(base)
    assert r.status_code == 200, r.text
    names = [e["name"] for e in r.json().get("exclusions", [])]
    assert "py-exclusion" in names

    r = requests.patch(
        f"{base}/py-exclusion?updateMask=filter",
        json={"filter": 'severity="INFO"'},
    )
    assert r.status_code == 200, r.text
    assert r.json()["filter"] == 'severity="INFO"'
    # Fields outside the mask are preserved.
    assert r.json()["description"] == "drop debug"

    r = requests.delete(f"{base}/py-exclusion")
    assert r.status_code == 204, r.text
    assert r.text == ""

    r = requests.get(f"{base}/py-exclusion")
    _assert_error_body(r, 404)


def test_exclusion_create_requires_filter_400(emulator_url):
    r = requests.post(
        f"{emulator_url}/v2/projects/{PROJECT}/exclusions",
        json={"name": "py-bad-exclusion"},
    )
    _assert_error_body(r, 400)


def test_exclusion_get_missing_404(emulator_url):
    r = requests.get(f"{emulator_url}/v2/projects/{PROJECT}/exclusions/py-no-such")
    _assert_error_body(r, 404)


def test_exclusion_create_duplicate_conflict_409(emulator_url):
    base = f"{emulator_url}/v2/projects/{PROJECT}/exclusions"
    r = requests.post(
        base, json={"name": "py-dup-exclusion", "filter": 'severity="DEBUG"'}
    )
    assert r.status_code == 200, r.text
    r = requests.post(
        base, json={"name": "py-dup-exclusion", "filter": 'severity="INFO"'}
    )
    _assert_error_body(r, 409)
