"""Integration tests for the monitoring v3 surface."""

import re

import pytest
import requests
from google.auth.credentials import AnonymousCredentials
from googleapiclient.discovery import build
from googleapiclient.errors import HttpError

PROJECT = "local-project"


@pytest.fixture
def monitoring(emulator_url):
    client = build(
        "monitoring",
        "v3",
        static_discovery=True,
        credentials=AnonymousCredentials(),
        client_options={"api_endpoint": emulator_url},
    )
    yield client


def test_metric_descriptors_create_and_list(monitoring):
    project = f"projects/{PROJECT}"
    descriptor = monitoring.projects().metricDescriptors().create(
        name=project,
        body={
            "type": "custom.googleapis.com/py/test",
            "metricKind": "GAUGE",
            "valueType": "DOUBLE",
            "displayName": "py smoke",
        },
    ).execute()
    assert (
        descriptor["name"]
        == f"projects/{PROJECT}/metricDescriptors/custom.googleapis.com/py/test"
    )
    assert descriptor["type"] == "custom.googleapis.com/py/test"
    assert descriptor["metricKind"] == "GAUGE"
    assert descriptor["valueType"] == "DOUBLE"
    assert descriptor["displayName"] == "py smoke"

    listing = monitoring.projects().metricDescriptors().list(name=project).execute()
    names = [d["name"] for d in listing["metricDescriptors"]]
    assert descriptor["name"] in names


def test_alert_policies_create_patch_delete(monitoring, emulator_url):
    project = f"projects/{PROJECT}"
    policy = monitoring.projects().alertPolicies().create(
        name=project,
        body={
            "displayName": "py alert policy",
            "combiner": "OR",
            "enabled": True,
            "conditions": [
                {
                    "displayName": "py condition",
                    "conditionThreshold": {
                        "filter": 'metric.type="custom.googleapis.com/py/test"',
                        "comparison": "COMPARISON_GT",
                        "threshold": 1.0,
                    },
                }
            ],
        },
    ).execute()
    name = policy["name"]
    numeric_id = name.rsplit("/", 1)[-1]
    assert re.fullmatch(r"[0-9]+", numeric_id)
    assert policy["displayName"] == "py alert policy"
    assert policy["combiner"] == "OR"
    assert policy["creationRecord"].get("mutateTime")
    assert policy["mutationRecord"].get("mutateTime")

    listing = monitoring.projects().alertPolicies().list(name=project).execute()
    names = [p["name"] for p in listing["alertPolicies"]]
    assert name in names
    assert listing["totalSize"] >= 1

    fetched = monitoring.projects().alertPolicies().get(name=name).execute()
    assert fetched["name"] == name
    assert fetched["combiner"] == "OR"

    updated = (
        monitoring.projects()
        .alertPolicies()
        .patch(name=name, updateMask="displayName", body={"displayName": "py renamed"})
        .execute()
    )
    assert updated["displayName"] == "py renamed"
    assert updated["combiner"] == "OR"

    monitoring.projects().alertPolicies().delete(name=name).execute()
    with pytest.raises(HttpError) as exc:
        monitoring.projects().alertPolicies().get(name=name).execute()
    assert exc.value.resp.status == 404

    policy2 = monitoring.projects().alertPolicies().create(
        name=project,
        body={
            "displayName": "py alert policy 2",
            "combiner": "OR",
            "enabled": True,
            "conditions": [
                {
                    "displayName": "py condition",
                    "conditionThreshold": {
                        "filter": 'metric.type="custom.googleapis.com/py/test"',
                        "comparison": "COMPARISON_GT",
                        "threshold": 1.0,
                    },
                }
            ],
        },
    ).execute()
    id2 = policy2["name"].rsplit("/", 1)[-1]
    resp = requests.delete(f"{emulator_url}/v3/projects/{PROJECT}/alertPolicies/{id2}")
    assert resp.status_code == 204
    assert resp.text == ""


def test_alerts_list_empty_shape(monitoring):
    project = f"projects/{PROJECT}"
    result = monitoring.projects().alerts().list(parent=project).execute()
    assert isinstance(result["alerts"], list)
    assert result["alerts"] == []
    assert result["totalSize"] == 0


def test_notification_channels_create_and_list(monitoring):
    project = f"projects/{PROJECT}"
    channel = monitoring.projects().notificationChannels().create(
        name=project,
        body={
            "type": "email",
            "labels": {"email_address": "py-alert@example.com"},
        },
    ).execute()
    name = channel["name"]
    numeric_id = name.rsplit("/", 1)[-1]
    assert re.fullmatch(r"[0-9]+", numeric_id)
    assert channel["type"] == "email"
    assert channel["labels"] == {"email_address": "py-alert@example.com"}
    assert channel["creationRecord"].get("mutateTime")
    assert channel["mutationRecords"]

    listing = monitoring.projects().notificationChannels().list(name=project).execute()
    names = [c["name"] for c in listing["notificationChannels"]]
    assert name in names
