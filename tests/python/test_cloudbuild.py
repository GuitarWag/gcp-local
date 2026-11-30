"""Python SDK tests for the Cloud Build emulator surface (issue #116).

Uses the real google-cloud-build REST client against the emulator. The
session `emulator` fixture runs the default config (1s queued, 1s
working). Tests that need a long cancel window start their own emulator
with a config file, following the conftest Popen pattern.
"""

import socket
import subprocess
import time
from pathlib import Path

import pytest
import requests

import google.api_core.exceptions as gexc
from google.api_core.operation import Operation
from google.auth.credentials import AnonymousCredentials
from google.cloud.devtools.cloudbuild_v1.services.cloud_build.client import (
    CloudBuildClient,
)
from google.cloud.devtools.cloudbuild_v1.services.cloud_build.transports import (
    CloudBuildRestTransport,
)
from google.cloud.devtools.cloudbuild_v1.types import cloudbuild


PROJECT = "local-project"
REPO_ROOT = Path(__file__).resolve().parents[2]


def _make_client(host: str) -> CloudBuildClient:
    return CloudBuildClient(
        transport=CloudBuildRestTransport(
            host=f"http://{host}", credentials=AnonymousCredentials()
        ),
        client_options={"api_endpoint": f"http://{host}"},
    )


@pytest.fixture
def cb_client(emulator) -> CloudBuildClient:
    return _make_client(emulator["host"])


def _free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def _wait_ready(host: str, timeout: float = 10.0) -> None:
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            r = requests.get(f"http://{host}/healthz", timeout=0.5)
            if r.status_code == 200:
                return
        except requests.RequestException:
            pass
        time.sleep(0.05)
    raise RuntimeError(f"gcp-local not ready at {host} within {timeout}s")


@pytest.fixture
def slow_emulator(tmp_path, gcp_local_binary):
    """A separate emulator with a long cancel window (30s/30s)."""
    cfg = tmp_path / "cloudbuild-slow.yaml"
    cfg.write_text(
        "services:\n"
        "  cloudbuild:\n"
        "    enabled: true\n"
        "    queued_seconds: 30\n"
        "    working_seconds: 30\n"
    )
    port = _free_port()
    host = f"localhost:{port}"
    proc = subprocess.Popen(
        [
            gcp_local_binary,
            "start",
            f"--port={port}",
            f"--config={cfg}",
            "--no-daemon",
        ],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    try:
        _wait_ready(host)
        yield {"host": host, "port": port}
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()


@pytest.fixture
def slow_client(slow_emulator) -> CloudBuildClient:
    return _make_client(slow_emulator["host"])


def _sample_build() -> cloudbuild.Build:
    return cloudbuild.Build(
        source=cloudbuild.Source(
            repo_source=cloudbuild.RepoSource(
                project_id=PROJECT, branch_name="main"
            )
        ),
        steps=[cloudbuild.BuildStep(name="gcr.io/foo", args=["build", "x"])],
        images=["gcr.io/foo/image:latest"],
        tags=["py-test"],
        substitutions={"_KEY": "value"},
    )


def test_create_build_operation_result_and_get(cb_client):
    op = cb_client.create_build(project_id=PROJECT, build=_sample_build())
    assert isinstance(op, Operation)
    build = op.result(timeout=30)
    assert build.status == cloudbuild.Build.Status.SUCCESS
    assert len(build.id) == 64
    assert build.id == build.id.lower()
    assert build.project_id == PROJECT
    assert build.name.startswith(f"projects/{PROJECT}/locations/global/builds/")
    assert build.create_time is not None
    assert build.start_time is not None
    assert build.finish_time is not None
    # Real default per the discovery document: 60 minutes.
    assert build.timeout.total_seconds() == 3600

    got = cb_client.get_build(project_id=PROJECT, id=build.id)
    assert got.status == cloudbuild.Build.Status.SUCCESS
    assert got.steps == build.steps
    assert got.images == build.images
    assert got.tags == build.tags
    assert got.substitutions == build.substitutions


def test_cancel_build_returns_cancelled(slow_client):
    op = slow_client.create_build(project_id=PROJECT, build=_sample_build())
    build_id = op.operation.name.split("/")[-1]
    cancelled = slow_client.cancel_build(project_id=PROJECT, id=build_id)
    assert cancelled.status == cloudbuild.Build.Status.CANCELLED
    assert cancelled.finish_time is not None

    got = slow_client.get_build(project_id=PROJECT, id=build_id)
    assert got.status == cloudbuild.Build.Status.CANCELLED


def test_trigger_crud_round_trip(cb_client):
    # filename and build sit in the proto build_template oneof, so a
    # client cannot set both; use triggerTemplate + filename here.
    trigger = cloudbuild.BuildTrigger(
        name="py-trigger",
        description="python sdk round trip",
        filename="cloudbuild.yaml",
        trigger_template=cloudbuild.RepoSource(
            project_id=PROJECT, branch_name="^main$"
        ),
    )
    created = cb_client.create_build_trigger(
        project_id=PROJECT, trigger=trigger
    )
    assert created.id
    assert created.name == "py-trigger"
    assert created.resource_name == (
        f"projects/{PROJECT}/locations/global/triggers/{created.id}"
    )
    assert created.create_time is not None
    assert created.filename == "cloudbuild.yaml"
    assert created.trigger_template.branch_name == "^main$"

    got = cb_client.get_build_trigger(project_id=PROJECT, trigger_id=created.id)
    assert got.id == created.id

    # The real API takes an id or name in the path; the SDK maps the
    # `name` kwarg to a full resource-name binding, so pass the
    # user-assigned name as trigger_id.
    by_name = cb_client.get_build_trigger(project_id=PROJECT, trigger_id="py-trigger")
    assert by_name.id == created.id

    listed = list(
        cb_client.list_build_triggers(project_id=PROJECT)
    )
    assert created.id in [t.id for t in listed]

    patch = cloudbuild.BuildTrigger(
        name="py-trigger",
        description="patched description",
        filename="cloudbuild.yaml",
        trigger_template=cloudbuild.RepoSource(
            project_id=PROJECT, branch_name="^dev$"
        ),
    )
    updated = cb_client.update_build_trigger(
        project_id=PROJECT, trigger_id=created.id, trigger=patch
    )
    assert updated.description == "patched description"
    assert updated.trigger_template.branch_name == "^dev$"

    cb_client.delete_build_trigger(project_id=PROJECT, trigger_id=created.id)
    with pytest.raises(gexc.NotFound):
        cb_client.get_build_trigger(project_id=PROJECT, trigger_id=created.id)


def test_run_build_trigger_yields_build_with_trigger_id(cb_client):
    trigger = cb_client.create_build_trigger(
        project_id=PROJECT,
        trigger=cloudbuild.BuildTrigger(
            name="py-run-trigger",
            substitutions={"_EXTRA": "sub"},
            build=cloudbuild.Build(
                steps=[cloudbuild.BuildStep(name="gcr.io/foo", args=["run"])]
            ),
        ),
    )
    op = cb_client.run_build_trigger(
        project_id=PROJECT,
        trigger_id=trigger.id,
        source=cloudbuild.RepoSource(project_id=PROJECT, branch_name="main"),
    )
    build = op.result(timeout=30)
    assert build.status == cloudbuild.Build.Status.SUCCESS
    assert build.build_trigger_id == trigger.id
    assert build.source.repo_source.branch_name == "main"
    assert build.steps[0].name == "gcr.io/foo"
    assert build.substitutions["_EXTRA"] == "sub"


def test_get_unknown_build_raises_not_found(cb_client):
    with pytest.raises(gexc.NotFound):
        cb_client.get_build(project_id=PROJECT, id="0" * 64)


def test_cancel_terminal_build_raises_bad_request(cb_client):
    op = cb_client.create_build(project_id=PROJECT, build=_sample_build())
    build = op.result(timeout=30)
    assert build.status == cloudbuild.Build.Status.SUCCESS
    with pytest.raises(gexc.BadRequest):
        cb_client.cancel_build(project_id=PROJECT, id=build.id)


def test_create_without_steps_raises_bad_request(cb_client):
    with pytest.raises(gexc.BadRequest):
        cb_client.create_build(
            project_id=PROJECT, build=cloudbuild.Build(images=["gcr.io/x"])
        )


def test_duplicate_trigger_name_raises_already_exists(emulator_url):
    # Create the duplicate with raw HTTP: the SDK raises the 409 as
    # AlreadyExists either way, and raw HTTP keeps the fixture simple.
    base = f"{emulator_url}/v1/projects/{PROJECT}/triggers"
    r = requests.post(base, json={"name": "py-dup"})
    assert r.status_code == 200, r.text
    r = requests.post(base, json={"name": "py-dup"})
    assert r.status_code == 409, r.text
    # The SDK maps a 409 to google.api_core.exceptions.Conflict
    # (AlreadyExists is an alias for Conflict in google.api_core, but
    # from_http_response raises Conflict directly).
    with pytest.raises(gexc.Conflict):
        _make_client(emulator_url.removeprefix("http://")).create_build_trigger(
            project_id=PROJECT,
            trigger=cloudbuild.BuildTrigger(name="py-dup"),
        )


def test_run_unknown_trigger_raises_not_found(cb_client):
    with pytest.raises(gexc.NotFound):
        cb_client.run_build_trigger(
            project_id=PROJECT,
            trigger_id="does-not-exist",
            source=cloudbuild.RepoSource(project_id=PROJECT, branch_name="main"),
        )
