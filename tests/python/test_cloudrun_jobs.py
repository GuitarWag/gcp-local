"""Python SDK tests for the Cloud Run jobs surface.

The emulator fixture comes from conftest.py; the real google.cloud.run_v2
client is pointed at the emulator host, same pattern as the other SDK-backed
tests.
"""

import pytest
from google.api_core.exceptions import BadRequest, NotFound
from google.auth.credentials import AnonymousCredentials
from google.cloud import run_v2

PROJECT = "local-project"
LOCATION = "us-central1"
PARENT = f"projects/{PROJECT}/locations/{LOCATION}"


def _clients(emulator_url):
    def client(cls):
        return cls(
            credentials=AnonymousCredentials(),
            client_options={"api_endpoint": emulator_url},
            transport="rest",
        )

    return client(run_v2.JobsClient), client(run_v2.ExecutionsClient), client(run_v2.TasksClient)


def _job_id(test_name):
    return f"py-jobs-{test_name}"


def _create_job(jobs, test_name, command=None, task_count=1):
    if command is None:
        command = ["sh", "-c", "exit 0"]
    job_id = _job_id(test_name)
    job = run_v2.Job(
        name=f"{PARENT}/jobs/{job_id}",
        template=run_v2.ExecutionTemplate(
            task_count=task_count,
            template=run_v2.TaskTemplate(
                timeout="30s",
                max_retries=0,
                containers=[run_v2.Container(command=command)],
            ),
        ),
    )
    op = jobs.create_job(
        request={"parent": PARENT, "job": job, "job_id": job_id},
    )
    created = op.result(timeout=30)
    assert created.name == f"{PARENT}/jobs/{job_id}", created.name
    return job_id


def _run_job(jobs, job_id):
    job_name = f"{PARENT}/jobs/{job_id}"
    op = jobs.run_job(request={"name": job_name})
    return op, job_name


def test_create_run_polls_operation_and_carries_execution(emulator_url):
    jobs, _, _ = _clients(emulator_url)
    job_id = _create_job(jobs, "success")
    job_name = f"{PARENT}/jobs/{job_id}"

    op = jobs.run_job(request={"name": job_name})
    execution = op.result(timeout=60)

    assert execution.name.startswith(f"{job_name}/executions/"), execution.name
    assert execution.task_count == 1
    assert execution.succeeded_count == 1
    assert execution.failed_count == 0
    assert execution.cancelled_count == 0


def test_list_and_get_execution_counts_and_ready_condition(emulator_url):
    jobs, executions, _ = _clients(emulator_url)
    job_id = _create_job(jobs, "execs")
    job_name = f"{PARENT}/jobs/{job_id}"

    op = jobs.run_job(request={"name": job_name})
    execution = op.result(timeout=60)

    listed = list(executions.list_executions(request={"parent": job_name}))
    matches = [e for e in listed if e.name == execution.name]
    assert len(matches) == 1, listed

    got = executions.get_execution(request={"name": execution.name})
    assert got.task_count == 1
    assert got.succeeded_count == 1
    assert got.failed_count == 0
    assert got.cancelled_count == 0
    ready = [c for c in got.conditions if c.type_ == "Ready"]
    assert ready and ready[0].state.name == "CONDITION_SUCCEEDED", got.conditions


def test_list_and_get_tasks_with_index_and_last_attempt_result(emulator_url):
    jobs, executions, tasks = _clients(emulator_url)
    job_id = _create_job(jobs, "tasks")
    job_name = f"{PARENT}/jobs/{job_id}"

    op = jobs.run_job(request={"name": job_name})
    execution = op.result(timeout=60)

    listed = list(tasks.list_tasks(request={"parent": execution.name}))
    assert len(listed) == 1, listed

    got = tasks.get_task(request={"name": listed[0].name})
    assert got.name == listed[0].name
    assert got.index == 0
    assert got.last_attempt_result is not None
    assert got.last_attempt_result.exit_code == 0
    assert got.last_attempt_result.term_signal == 0


def test_failed_task_exit_code_and_retry_budget(emulator_url):
    jobs, executions, tasks = _clients(emulator_url)
    job_id = _create_job(jobs, "failed", command=["sh", "-c", "exit 3"])
    job_name = f"{PARENT}/jobs/{job_id}"

    op = jobs.run_job(request={"name": job_name})
    execution = op.result(timeout=60)

    assert execution.failed_count == 1
    assert execution.succeeded_count == 0
    assert execution.completion_time is not None

    listed = list(tasks.list_tasks(request={"parent": execution.name}))
    assert len(listed) == 1, listed
    got = tasks.get_task(request={"name": listed[0].name})
    assert got.last_attempt_result.exit_code == 3
    assert got.last_attempt_result.term_signal == 0


def test_cancel_running_execution_completes_and_rejects_second_cancel(emulator_url):
    jobs, executions, _ = _clients(emulator_url)
    job_id = _create_job(jobs, "cancel", command=["sleep", "30"])
    job_name = f"{PARENT}/jobs/{job_id}"

    run_op = jobs.run_job(request={"name": job_name})

    exec_list = list(executions.list_executions(request={"parent": job_name}))
    assert len(exec_list) == 1, exec_list
    exec_name = exec_list[0].name

    cancel_op = executions.cancel_execution(request={"name": exec_name})
    cancel_op.result(timeout=30)

    got = executions.get_execution(request={"name": exec_name})
    assert got.completion_time is not None
    assert got.cancelled_count == 1
    assert got.succeeded_count == 0
    assert got.failed_count == 0

    with pytest.raises(BadRequest) as cancel_exc:
        executions.cancel_execution(request={"name": exec_name})
    assert cancel_exc.value.code == 400


def test_delete_job_removes_it(emulator_url):
    jobs, _, _ = _clients(emulator_url)
    job_id = _create_job(jobs, "delete")
    job_name = f"{PARENT}/jobs/{job_id}"

    op = jobs.run_job(request={"name": job_name})
    op.result(timeout=60)

    delete_op = jobs.delete_job(request={"name": job_name})
    delete_op.result(timeout=30)

    with pytest.raises(NotFound):
        jobs.get_job(request={"name": job_name})
