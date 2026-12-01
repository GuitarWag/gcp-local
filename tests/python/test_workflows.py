import json
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest
from google.auth.credentials import AnonymousCredentials
from google.cloud import workflows_v1
from googleapiclient.discovery import build
from googleapiclient.errors import HttpError

PROJECT = "local-project"
LOCATION = "us-central1"
PARENT = f"projects/{PROJECT}/locations/{LOCATION}"

TERMINAL = ("SUCCEEDED", "FAILED", "CANCELLED")


class _Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path.startswith("/slow"):
            time.sleep(3)
        body = b'{"word":"hello","count":7}'
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_get(self):
        self.do_GET()

    def log_message(self, *args):
        pass


@pytest.fixture(scope="module")
def backend():
    server = ThreadingHTTPServer(("127.0.0.1", 0), _Handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    yield f"http://127.0.0.1:{server.server_address[1]}"
    server.shutdown()
    thread.join(timeout=5)


def _workflows_client(emulator_url):
    return workflows_v1.WorkflowsClient(
        credentials=AnonymousCredentials(),
        client_options={"api_endpoint": emulator_url},
        transport="rest",
    )


def _executions_client(emulator_url):
    return build(
        "workflowexecutions",
        "v1",
        static_discovery=True,
        credentials=AnonymousCredentials(),
        client_options={"api_endpoint": emulator_url},
    )


def _executions(client):
    return client.projects().locations().workflows().executions()


def _deploy(emulator_url, workflow_id, source):
    op = _workflows_client(emulator_url).create_workflow(
        parent=PARENT,
        workflow_id=workflow_id,
        workflow=workflows_v1.Workflow(source_contents=source),
    )
    op.result(timeout=30)


def _workflow_name(workflow_id):
    return f"{PARENT}/workflows/{workflow_id}"


def _create_execution(emulator_url, workflow_id, argument):
    return _executions(_executions_client(emulator_url)).create(
        parent=_workflow_name(workflow_id),
        body={"argument": argument},
    ).execute()


def _execution_record(emulator_url, execution_name):
    return _executions(_executions_client(emulator_url)).get(name=execution_name).execute()


def _wait_for_terminal(emulator_url, execution_name, timeout=30.0):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        rec = _execution_record(emulator_url, execution_name)
        if rec.get("state") in TERMINAL:
            return rec
        time.sleep(0.1)
    raise AssertionError(f"execution {execution_name} did not reach a terminal state")


def test_workflow_happy_path(emulator_url, backend):
    source = (
        "main:\n"
        "  params: [args]\n"
        "  steps:\n"
        "    - init:\n"
        "        assign:\n"
        "          - greeting: \"hi ${args.name}\"\n"
        "    - fetch:\n"
        "        call: http.get\n"
        "        result: resp\n"
        "        args:\n"
        "          url: \"${args.base}/greet\"\n"
        "    - loop:\n"
        "        for:\n"
        "          value: i\n"
        "          in: ${range(1, args.limit)}\n"
        "          steps:\n"
        "            - step:\n"
        "                assign:\n"
        "                  - last: ${i}\n"
        "    - check:\n"
        "        switch:\n"
        "          - condition: \"${resp.code} == 200\"\n"
        "            return: \"${greeting} (${resp.body.word}) last=${last}\"\n"
        "          - condition: \"${true}\"\n"
        "            return: \"unexpected ${resp.code}\"\n"
    )
    _deploy(emulator_url, "py-happy", source)
    argument = json.dumps({"base": backend, "name": "world", "limit": 3})
    created = _create_execution(emulator_url, "py-happy", argument)
    rec = _wait_for_terminal(emulator_url, created["name"])
    assert rec["state"] == "SUCCEEDED", rec
    assert rec["result"], rec
    assert json.loads(rec["result"]) == "hi world (hello) last=2"
    assert rec["workflowRevisionId"], rec


def test_workflow_failure_path_unsupported_construct(emulator_url):
    source = (
        "main:\n"
        "  steps:\n"
        "    - init:\n"
        "        assign:\n"
        "          - x: 1\n"
        "    - bad:\n"
        "        parallel:\n"
        "          steps:\n"
        "            - a:\n"
        "                assign:\n"
        "                  - y: 2\n"
    )
    _deploy(emulator_url, "py-fail", source)
    argument = json.dumps({"unused": 1})
    created = _create_execution(emulator_url, "py-fail", argument)
    rec = _wait_for_terminal(emulator_url, created["name"])
    assert rec["state"] == "FAILED", rec
    assert rec["error"]["payload"], rec
    payload = json.loads(rec["error"]["payload"])
    assert "parallel" in payload["message"]


def test_workflow_cancel_active_execution(emulator_url, backend):
    source = (
        "main:\n"
        "  params: [args]\n"
        "  steps:\n"
        "    - fetch:\n"
        "        call: http.get\n"
        "        result: resp\n"
        "        args:\n"
        "          url: \"${args.url}/slow\"\n"
        "    - done:\n"
        "        return: \"done\"\n"
    )
    _deploy(emulator_url, "py-cancel", source)
    argument = json.dumps({"url": backend})
    created = _create_execution(emulator_url, "py-cancel", argument)
    state = created["state"]
    assert state == "ACTIVE", state
    cancelled = _executions(_executions_client(emulator_url)).cancel(
        name=created["name"]
    ).execute()
    assert cancelled["state"] == "CANCELLED", cancelled
    payload = json.loads(cancelled["error"]["payload"])
    assert payload["tags"] == ["Cancelled"]
    rec = _execution_record(emulator_url, created["name"])
    assert rec["state"] == "CANCELLED", rec


def test_workflow_get_unknown_execution_is_404(emulator_url):
    _deploy(emulator_url, "py-missing", "main:\n  steps:\n    - init:\n        assign:\n          - x: 1\n")
    unknown_name = _workflow_name("py-missing") + "/executions/000000009999"
    with pytest.raises(HttpError) as exc_info:
        _executions(_executions_client(emulator_url)).get(name=unknown_name).execute()
    assert exc_info.value.resp.status == 404
