---
id: 20261130-124116-delete-test-binaries-after-the-run
title: Delete test binaries after the run and sweep old ones
status: accepted
date: 2026-11-30
branch: fix/test-binary-cleanup
worktree: gcp-local
session: 31a3fa98-8ee7-48ed-8ce2-c871fd67d015
affects: [tests/go/main_test.go, tests/go/testutil/client.go, scripts/factory/orchestrator.sh, docs/factory.md]
supersedes: []
superseded_by: []
depends_on: []
journal_refs: [31a3fa98-8ee7-48ed-8ce2-c871fd67d015#220, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#219, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#218, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#217, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#216, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#215, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#214, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#213, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#212, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#211]
tags: []
---

## Context

`testutil.BinaryPath` builds gcp-local once per `go test` process into a
folder from `os.MkdirTemp`, and the echofn fixture does the same. All tests
in the process share the binaries, so `t.TempDir()` does not fit: Go deletes
that folder when the first test ends. No code deleted the folders. On
2026-11-30 the temp folder held 4014 `gcp-local-bin-*` and 1119
`gcp-local-echofn-*` folders, 123 GB in total. The disk filled up, and
the factory and every agent on the machine stopped. The factory agents
make about 450 folders an hour (about 13 GB).

## Decision

A `TestMain` in `tests/go` deletes both folders after the last test. When a
test run is killed (watchdog, timeout), `TestMain` does not run. So each tick
the orchestrator also deletes `gcp-local-bin-*` and `gcp-local-echofn-*`
folders in `$TMPDIR` that are older than 3 hours and that no running process
names. 3 hours is longer than the longest job limit (150 minutes).

## Alternatives considered

- Build into one fixed cache folder. Parallel runs in different worktrees
  then overwrite one binary.
- Delete old folders when the harness starts. A test run cannot see if
  another run still uses a folder, and runs outside the factory do not need
  the sweep.

## Consequences

A normal test run leaves no folder. A killed run leaves its folders for at
most 3 hours plus one tick when the orchestrator runs. On a machine without
the orchestrator, killed runs still leave folders.
