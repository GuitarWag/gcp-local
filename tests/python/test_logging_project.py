import json

import pytest
import requests
from google.auth.credentials import AnonymousCredentials
from googleapiclient.discovery import build
from googleapiclient.errors import HttpError

PROJECT = "local-project"
PARENT = f"projects/{PROJECT}"


def _client(emulator_url):
    return build(
        "logging",
        "v2",
        static_discovery=True,
        credentials=AnonymousCredentials(),
        client_options={"api_endpoint": emulator_url},
    )


def _error(e):
    body = json.loads(e.content)
    return e.resp.status, body


def test_logs_list_and_delete(emulator_url):
    api = _client(emulator_url)
    for log_id in ("logs-alpha", "logs-beta"):
        api.entries().write(body={
            "logName": f"{PARENT}/logs/{log_id}",
            "resource": {"type": "global"},
            "entries": [{"severity": "INFO", "textPayload": log_id}],
        }).execute()

    resp = api.projects().logs().list(parent=PARENT).execute()
    names = resp.get("logNames") or []
    assert f"{PARENT}/logs/logs-alpha" in names
    assert f"{PARENT}/logs/logs-beta" in names
    assert names == sorted(names)

    api.projects().logs().delete(logName=f"{PARENT}/logs/logs-alpha").execute()
    resp = api.projects().logs().list(parent=PARENT).execute()
    names = resp.get("logNames") or []
    assert f"{PARENT}/logs/logs-alpha" not in names
    assert f"{PARENT}/logs/logs-beta" in names

    with pytest.raises(HttpError) as excinfo:
        api.projects().logs().delete(logName=f"{PARENT}/logs/logs-missing").execute()
    status, body = _error(excinfo.value)
    assert status == 404
    assert body["error"]["code"] == 404
    assert body["error"]["message"]

    api.projects().logs().delete(logName=f"{PARENT}/logs/logs-beta").execute()


def test_sinks_crud_and_patch(emulator_url):
    api = _client(emulator_url)
    resp = api.projects().sinks().create(parent=PARENT, body={
        "name": "s-a",
        "destination": "storage.googleapis.com/bkt",
        "filter": "severity>=ERROR",
        "description": "desc",
        "disabled": False,
        "includeChildren": True,
    }).execute()
    assert resp["name"] == "s-a"
    assert resp["destination"] == "storage.googleapis.com/bkt"
    assert resp["filter"] == "severity>=ERROR"
    assert resp["description"] == "desc"
    assert resp["disabled"] is False
    assert resp["includeChildren"] is True
    assert resp["resourceName"] == f"{PARENT}/sinks/s-a"
    assert resp["writerIdentity"]
    assert resp["createTime"]
    assert resp["updateTime"]

    got = api.projects().sinks().get(sinkName=f"{PARENT}/sinks/s-a").execute()
    assert got["name"] == "s-a"
    assert got["destination"] == "storage.googleapis.com/bkt"
    assert got["filter"] == "severity>=ERROR"
    assert got["description"] == "desc"
    assert got["disabled"] is False
    assert got["includeChildren"] is True
    assert got["resourceName"] == f"{PARENT}/sinks/s-a"
    assert got["writerIdentity"]
    assert got["createTime"]
    assert got["updateTime"]

    resp = api.projects().sinks().list(parent=PARENT).execute()
    assert any(s["name"] == "s-a" for s in resp["sinks"])

    # Explicit mask: only masked fields change; unmasked fields stay.
    resp = api.projects().sinks().patch(
        sinkName=f"{PARENT}/sinks/s-a",
        updateMask="filter,description",
        body={"filter": "severity>=CRITICAL", "description": "desc2"},
    ).execute()
    assert resp["filter"] == "severity>=CRITICAL"
    assert resp["description"] == "desc2"
    assert resp["destination"] == "storage.googleapis.com/bkt"
    assert resp["includeChildren"] is True
    assert resp["disabled"] is False
    assert resp["resourceName"] == f"{PARENT}/sinks/s-a"
    assert resp["createTime"] == got["createTime"]

    with pytest.raises(HttpError) as excinfo:
        api.projects().sinks().create(parent=PARENT, body={
            "name": "s-a",
            "destination": "x",
        }).execute()
    status, body = _error(excinfo.value)
    assert status == 409
    assert body["error"]["code"] == 409
    assert body["error"]["message"]

    api.projects().sinks().delete(sinkName=f"{PARENT}/sinks/s-a").execute()
    with pytest.raises(HttpError) as excinfo:
        api.projects().sinks().get(sinkName=f"{PARENT}/sinks/s-a").execute()
    status, body = _error(excinfo.value)
    assert status == 404
    assert body["error"]["code"] == 404
    assert body["error"]["message"]


def test_metrics_crud_and_update(emulator_url):
    api = _client(emulator_url)
    resp = api.projects().metrics().create(parent=PARENT, body={
        "name": "m-a",
        "filter": "severity>=CRITICAL",
        "description": "d",
    }).execute()
    assert resp["name"] == "m-a"
    assert resp["filter"] == "severity>=CRITICAL"
    assert resp["description"] == "d"
    assert resp["resourceName"] == f"{PARENT}/metrics/m-a"
    assert resp["createTime"]
    assert resp["updateTime"]

    got = api.projects().metrics().get(metricName=f"{PARENT}/metrics/m-a").execute()
    assert got["name"] == "m-a"
    assert got["filter"] == "severity>=CRITICAL"
    assert got["resourceName"] == f"{PARENT}/metrics/m-a"
    assert got["createTime"]
    assert got["updateTime"]

    resp = api.projects().metrics().list(parent=PARENT).execute()
    assert any(m["name"] == "m-a" for m in resp["metrics"])

    with pytest.raises(HttpError) as excinfo:
        api.projects().metrics().create(parent=PARENT, body={
            "name": "m-a",
            "filter": "x",
        }).execute()
    status, body = _error(excinfo.value)
    assert status == 409
    assert body["error"]["code"] == 409
    assert body["error"]["message"]

    # PUT updates the existing metric; createTime is preserved.
    resp = api.projects().metrics().update(
        metricName=f"{PARENT}/metrics/m-a",
        body={"name": "m-a", "filter": "severity>=WARNING", "description": "d2"},
    ).execute()
    assert resp["name"] == "m-a"
    assert resp["filter"] == "severity>=WARNING"
    assert resp["description"] == "d2"
    assert resp["resourceName"] == f"{PARENT}/metrics/m-a"
    assert resp["createTime"] == got["createTime"]
    assert resp["updateTime"]

    # PUT creates a fresh metric when none exists.
    resp = api.projects().metrics().update(
        metricName=f"{PARENT}/metrics/m-new",
        body={"name": "m-new", "filter": "severity>=INFO"},
    ).execute()
    assert resp["name"] == "m-new"
    assert resp["filter"] == "severity>=INFO"
    assert resp["resourceName"] == f"{PARENT}/metrics/m-new"
    assert resp["createTime"]
    assert resp["updateTime"]

    api.projects().metrics().delete(metricName=f"{PARENT}/metrics/m-new").execute()
    with pytest.raises(HttpError) as excinfo:
        api.projects().metrics().get(metricName=f"{PARENT}/metrics/m-new").execute()
    status, body = _error(excinfo.value)
    assert status == 404
    assert body["error"]["code"] == 404
    assert body["error"]["message"]

    api.projects().metrics().delete(metricName=f"{PARENT}/metrics/m-a").execute()
    with pytest.raises(HttpError) as excinfo:
        api.projects().metrics().get(metricName=f"{PARENT}/metrics/m-a").execute()
    status, body = _error(excinfo.value)
    assert status == 404
    assert body["error"]["code"] == 404
    assert body["error"]["message"]


def test_metric_id_with_slash_round_trips(emulator_url):
    # The discovery client refuses metricName values with "/" client-side
    # (pattern "^projects/[^/]+/metrics/[^/]+$"), so the percent-encoded
    # path round-trip goes through requests.
    enc = "nginx%2Frequests"
    base = f"{emulator_url}/v2/projects/local-project/metrics/{enc}"
    resp = requests.post(
        f"{emulator_url}/v2/projects/local-project/metrics",
        json={"name": "nginx/requests", "filter": "resource.type=gce_instance"},
    )
    assert resp.status_code == 200, resp.text
    created = resp.json()
    assert created["name"] == "nginx/requests"
    assert created["resourceName"] == "projects/local-project/metrics/nginx/requests"
    assert created["createTime"]
    assert created["updateTime"]

    resp = requests.get(base)
    assert resp.status_code == 200, resp.text
    got = resp.json()
    assert got["name"] == "nginx/requests"
    assert got["filter"] == "resource.type=gce_instance"
    assert got["resourceName"] == "projects/local-project/metrics/nginx/requests"
    assert got["createTime"] == created["createTime"]
    assert got["updateTime"] == created["updateTime"]

    resp = requests.delete(base)
    assert resp.status_code == 204, resp.text
    resp = requests.get(base)
    assert resp.status_code == 404
    assert resp.json()["error"]["code"] == 404
    assert resp.json()["error"]["message"]


def test_exclusions_crud_and_patch(emulator_url):
    api = _client(emulator_url)
    resp = api.projects().exclusions().create(parent=PARENT, body={
        "name": "x-a",
        "filter": "severity<INFO",
        "description": "d",
        "disabled": False,
    }).execute()
    assert resp["name"] == "x-a"
    assert resp["filter"] == "severity<INFO"
    assert resp["description"] == "d"
    assert resp["disabled"] is False
    assert resp["createTime"]
    assert resp["updateTime"]
    # The wire shape has no resourceName field.
    assert "resourceName" not in resp

    got = api.projects().exclusions().get(name=f"{PARENT}/exclusions/x-a").execute()
    assert got["name"] == "x-a"
    assert got["filter"] == "severity<INFO"
    assert got["description"] == "d"
    assert got["disabled"] is False
    assert got["createTime"]
    assert got["updateTime"]
    assert "resourceName" not in got

    resp = api.projects().exclusions().list(parent=PARENT).execute()
    assert any(x["name"] == "x-a" for x in resp["exclusions"])

    # Name is optional; an unnamed create gets an auto-generated id.
    resp = api.projects().exclusions().create(parent=PARENT, body={
        "filter": "severity<WARNING",
    }).execute()
    assert resp["name"].startswith("exclusion-")
    assert resp["filter"] == "severity<WARNING"
    auto_name = resp["name"]

    # Explicit mask: masked fields change, unmasked fields stay.
    resp = api.projects().exclusions().patch(
        name=f"{PARENT}/exclusions/x-a",
        updateMask="filter,description",
        body={"filter": "severity<WARNING", "description": "d2"},
    ).execute()
    assert resp["filter"] == "severity<WARNING"
    assert resp["description"] == "d2"
    assert resp["disabled"] is False
    assert resp["name"] == "x-a"
    assert resp["createTime"] == got["createTime"]

    # Missing and empty masks are both rejected with a GCP-style 400.
    for kwargs in ({}, {"updateMask": ""}, {"updateMask": " , "}):
        with pytest.raises(HttpError) as excinfo:
            api.projects().exclusions().patch(
                name=f"{PARENT}/exclusions/x-a",
                body={"filter": "severity<WARNING"},
                **kwargs,
            ).execute()
        status, body = _error(excinfo.value)
        assert status == 400
        assert body["error"]["code"] == 400
        assert body["error"]["message"]

    # filter is required on create.
    with pytest.raises(HttpError) as excinfo:
        api.projects().exclusions().create(parent=PARENT, body={
            "name": "x-bad",
        }).execute()
    status, body = _error(excinfo.value)
    assert status == 400
    assert body["error"]["code"] == 400
    assert body["error"]["message"]

    api.projects().exclusions().delete(name=f"{PARENT}/exclusions/{auto_name}").execute()
    api.projects().exclusions().delete(name=f"{PARENT}/exclusions/x-a").execute()
    with pytest.raises(HttpError) as excinfo:
        api.projects().exclusions().get(name=f"{PARENT}/exclusions/x-a").execute()
    status, body = _error(excinfo.value)
    assert status == 404
    assert body["error"]["code"] == 404
    assert body["error"]["message"]
