---
id: 20261203-112925-cloud-run-jobs-async-execution-model
title: "cloud run jobs: async execution model reuses the service runner"
status: accepted
date: 2026-12-03
branch: factory/751
worktree: f751
affects: []
supersedes: []
superseded_by: []
depends_on: []
journal_refs: []
tags: [cloud-run, jobs]
---

## Context

The emulator's Cloud Run covers services and executions of services: a
service is a single long-lived container-equivalent child process, and its
executions follow a simple request/response lifecycle. Cloud Run Jobs are
the batch half of the same product. A job execution models a per-task
lifecycle — PENDING, RUNNING, and terminal states, retries, parallelism,
and a per-attempt timeout — that the service runner does not model.

The runner already owns the child-handle mechanism: one local subprocess
per invocation, killed by task name so `stopAll` can reap every
subprocess of the service. A separate worker-pool implementation for jobs
would duplicate that mechanism and its kill semantics for no benefit.

## Decision

Jobs reuse the existing child-handle mechanism. One local subprocess is
spawned per task attempt, keyed by task name, so `stopAll` kills every
task of every execution and `stop` kills the children of one execution.
The runner gains an explicit per-attempt spawn path for tasks; `stopAll`
and `stop` kill task children by task name. No container images, no
worker pool, no revisions of jobs.

Restart semantics: stored records load from the store, but in-memory
goroutines do not survive a restart. On startup, executions found in a
non-terminal state are marked FAILED and their operations complete as
done. The emulator does not resume in-flight executions.

## Alternatives considered

- A dedicated worker-pool implementation with its own process-management
  code: rejected — it duplicates the child-handle mechanism, its
  kill-on-`stopAll` semantics and its reaping behavior, and would
  diverge from the service runner that already serves the synchronous
  half of Cloud Run.
- Simulating job tasks as simple synchronous requests in the existing
  runner: rejected — the per-task lifecycle (PENDING/RUNNING/terminal,
  retries, parallelism, per-attempt timeout) is the defining behavior of
  Cloud Run Jobs and needs records and operations of its own.

## Consequences

- The async execution model (jobs/executions/tasks records, plus
  operations that complete when an execution reaches a terminal state)
  lives beside the services path rather than replacing it.
- Jobs inherit the service runner's single-binary, no-image, no-container
  execution posture: a task attempt is a local subprocess, not a built
  image.
- An execution interrupted by a restart is marked FAILED and never
  resumes; clients observe operations that complete as done once the
  execution is terminal, including on the failure path.
