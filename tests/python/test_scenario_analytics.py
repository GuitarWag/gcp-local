"""Northwind Analytics scenario.

Northwind Analytics is a fictional data-team-shaped company. Every night its
app runs a small pipeline: a Cloud Scheduler job fires every 100 milliseconds,
a local handler reads the CSV files in the northwind-data bucket, creates one
Cloud Tasks task per file, and each task loads its rows into the events table
in northwind-analytics and writes a one-line log entry naming the file.

Services exercised: Scheduler (job trigger), Storage (CSV fixtures), Tasks
(task queue + HTTP dispatch), BigQuery (events table + aggregate query),
Logging (entries:write + entries:list).

The handler runs in the test process (stdlib http.server in a thread), so it
shares the same emulator wiring as the test: STORAGE_EMULATOR_HOST +
client_options for Storage, client_options for Scheduler/Tasks/BigQuery/Logging.
"""

import csv
import io
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest
from google.auth.credentials import AnonymousCredentials
from google.cloud import bigquery, logging_v2, scheduler_v1, storage, tasks_v2
from google.cloud.logging_v2 import Resource
from google.cloud.tasks_v2.types.target import HttpRequest
from google.cloud.tasks_v2.types.task import Task
from google.cloud.tasks_v2.types.queue import Queue

PROJECT = "local-project"
LOCATION = "us-central1"
BUCKET = "northwind-data"
DATASET = "northwind-analytics"
TABLE = "events"
QUEUE = "northwind-queue"
JOB = "northwind-pipeline"
TIMEOUT = 30.0

FILES = {
    "data-a.csv": b"1,alpha,2\n2,beta,4\n",
    "data-b.csv": b"3,gamma,2\n4,delta,4\n5,epsilon,2\n",
}
EXPECTED_COUNT = 5
EXPECTED_SUM = 14


def _rows_from_csv(text):
    rows = []
    for record in csv.reader(io.StringIO(text)):
        line = [p.strip() for p in record if p.strip()]
        if not line:
            continue
        if len(line) != 3:
            raise ValueError(f"bad csv row {line!r}")
        rows.append({"id": int(line[0]), "customer": line[1], "qty": int(line[2])})
    return rows


class _App:
    def __init__(self, url):
        self.url = url
        self.bucket_name = BUCKET
        self.dataset_id = DATASET
        self.table_id = TABLE
        self.queue_path = f"projects/{PROJECT}/locations/{LOCATION}/queues/{QUEUE}"
        self.storage = storage.Client(
            project=PROJECT,
            credentials=AnonymousCredentials(),
            client_options={"api_endpoint": url},
        )
        self.tasks = tasks_v2.CloudTasksClient(
            credentials=AnonymousCredentials(),
            client_options={"api_endpoint": url},
            transport="rest",
        )
        self.bigquery = bigquery.Client(
            project=PROJECT,
            credentials=AnonymousCredentials(),
            client_options={"api_endpoint": url},
        )
        self.logging = logging_v2.Client(
            project=PROJECT,
            credentials=AnonymousCredentials(),
            client_options={"api_endpoint": url},
            _use_grpc=False,
        )
        self.lock = threading.Lock()
        self.queued = set()
        self.inserted = set()
        self.logged = set()
        self.table = None

    def setup_storage(self):
        bucket = self.storage.bucket(self.bucket_name)
        try:
            bucket.create()
        except Exception as exc:
            if "duplicate" not in str(exc).lower() and "conflict" not in str(exc).lower():
                raise
        for name, content in FILES.items():
            bucket.blob(name).upload_from_string(content, content_type="text/csv")

    def setup_bigquery(self):
        dataset = bigquery.Dataset(
            bigquery.DatasetReference(PROJECT, self.dataset_id)
        )
        self.bigquery.create_dataset(dataset, exists_ok=True)
        table_ref = bigquery.TableReference.from_string(
            f"{self.dataset_id}.{self.table_id}", default_project=PROJECT
        )
        self.table = bigquery.Table(
            table_ref,
            schema=[
                bigquery.SchemaField("id", "INTEGER"),
                bigquery.SchemaField("customer", "STRING"),
                bigquery.SchemaField("qty", "INTEGER"),
            ],
        )
        self.bigquery.create_table(self.table, exists_ok=True)

    def setup_tasks(self):
        self.tasks.create_queue(
            parent=f"projects/{PROJECT}/locations/{LOCATION}",
            queue=Queue(name=self.queue_path.rsplit("/", 1)[1]),
        )

    def get_table(self):
        return self.table

    def trigger(self):
        with self.lock:
            pending = [b.name for b in self.storage.list_blobs(self.bucket_name)]
            for name in pending:
                if name in self.queued:
                    continue
                self.tasks.create_task(
                    parent=self.queue_path,
                    task=Task(
                        http_request=HttpRequest(
                            url=f"http://127.0.0.1:{self.port}/ingest",
                            http_method="POST",
                            body=name.encode("utf-8"),
                        )
                    ),
                )
                self.queued.add(name)

    def ingest(self, body):
        name = body.decode("utf-8").strip()
        with self.lock:
            text = self.storage.bucket(self.bucket_name).blob(name).download_as_bytes().decode("utf-8")
            rows = _rows_from_csv(text)
            if name not in self.inserted:
                errors = self.bigquery.insert_rows(self.get_table(), rows)
                if errors:
                    raise RuntimeError(f"insert failed: {errors}")
                self.inserted.add(name)
            if name not in self.logged:
                logger = self.logging.logger(
                    "northwind-pipeline",
                    resource=Resource(type="global", labels={}),
                )
                logger.log_text(f"processed {name}", severity="INFO")
                self.logged.add(name)

    def aggregate(self):
        try:
            job = self.bigquery.query(
                f"SELECT COUNT(*), SUM(qty) FROM {DATASET}.{TABLE}"
            )
            rows = list(job.result())
            if not rows:
                return None
            count = rows[0]["COUNT(*)"]
            total = rows[0]["SUM(qty)"]
            if count is None or total is None:
                return None
            if not isinstance(count, int) or not isinstance(total, int):
                return None
            return {"COUNT(*)": count, "SUM(qty)": total}
        except Exception:
            return None

    def list_log_payloads(self):
        try:
            entries = self.logging.list_entries(
                resource_names=[f"projects/{PROJECT}"],
                filter_='severity="INFO"',
                page_size=100,
            )
            return [e.payload for e in entries if getattr(e, "payload", None)]
        except Exception:
            return []

    def stored_tasks(self):
        try:
            return list(self.tasks.list_tasks(parent=self.queue_path))
        except Exception:
            return []


class _Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        body = self.rfile.read(length)
        app = self.server.app
        try:
            if self.path == "/trigger":
                app.trigger()
            elif self.path == "/ingest":
                app.ingest(body)
            else:
                self.send_error(404)
                return
        except Exception:
            self.send_error(500)
            return
        self.send_response(200)
        self.send_header("Content-Type", "text/plain")
        self.end_headers()
        self.wfile.write(b"ok\n")


@pytest.fixture
def pipeline(emulator):
    url = f"http://{emulator['host']}"
    import os

    os.environ["STORAGE_EMULATOR_HOST"] = url

    app = _App(url)
    app.setup_storage()
    app.setup_bigquery()
    app.setup_tasks()

    server = ThreadingHTTPServer(("127.0.0.1", 0), _Handler)
    server.app = app
    port = server.server_address[1]
    app.port = port
    srv_thread = threading.Thread(target=server.serve_forever, daemon=True)
    srv_thread.start()

    yield app, url

    server.shutdown()
    server.server_close()


def test_northwind_analytics_pipeline(pipeline):
    app, url = pipeline

    scheduler = scheduler_v1.CloudSchedulerClient(
        credentials=AnonymousCredentials(),
        client_options={"api_endpoint": url},
        transport="rest",
    )
    job = scheduler.create_job(
        parent=f"projects/{PROJECT}/locations/{LOCATION}",
        job=scheduler_v1.Job(
            name=JOB,
            schedule="@every 100ms",
            http_target=scheduler_v1.HttpTarget(
                uri=f"http://127.0.0.1:{app.port}/trigger",
                http_method="POST",
            ),
        ),
    )

    try:
        deadline = time.time() + TIMEOUT
        aggregate = None
        tasks_list = []
        payloads = []
        while time.time() < deadline:
            tasks_list = app.stored_tasks()
            aggregate = app.aggregate()
            payloads = app.list_log_payloads()
            names_ok = (
                len(tasks_list) == len(FILES)
                and all(
                    any(t.http_request.body.decode("utf-8") == name for t in tasks_list)
                    for name in FILES
                )
            )
            logs_ok = all(
                any(name in payload for payload in payloads) for name in FILES
            )
            if (
                aggregate is not None
                and aggregate["COUNT(*)"] == EXPECTED_COUNT
                and aggregate["SUM(qty)"] == EXPECTED_SUM
                and names_ok
                and logs_ok
            ):
                break
            time.sleep(0.1)

        tasks_list = app.stored_tasks()
        payloads = app.list_log_payloads()
        aggregate = app.aggregate()

        # two stored tasks, each body decoding to a file name
        assert len(tasks_list) == len(FILES), (
            f"expected {len(FILES)} stored tasks, got {len(tasks_list)}"
        )
        task_bodies = sorted(t.http_request.body.decode("utf-8") for t in tasks_list)
        assert task_bodies == sorted(FILES), (
            f"task bodies {task_bodies} do not match files {sorted(FILES)}"
        )

        # one log entry per file with textPayload naming the file
        for name in FILES:
            assert any(name in p for p in payloads), (
                f"no log entry naming {name} in {payloads!r}"
            )

        # aggregate query: COUNT(*) = 5 and SUM(qty) = 14
        assert aggregate is not None, "aggregate query returned no rows"
        assert aggregate["COUNT(*)"] == EXPECTED_COUNT, (
            f"COUNT(*) = {aggregate['COUNT(*)']}, expected {EXPECTED_COUNT}"
        )
        assert aggregate["SUM(qty)"] == EXPECTED_SUM, (
            f"SUM(qty) = {aggregate['SUM(qty)']}, expected {EXPECTED_SUM}"
        )
    finally:
        scheduler.delete_job(
            name=f"projects/{PROJECT}/locations/{LOCATION}/jobs/{JOB}"
        )
