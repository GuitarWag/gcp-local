---
id: 20261201-135059-pause-the-factory-with-a-pause
title: Pause the factory with a PAUSE file
status: accepted
date: 2026-12-01
branch: factory/pause
worktree: gcp-local-wt-pause
session: 31a3fa98-8ee7-48ed-8ce2-c871fd67d015
affects: [scripts/factory/orchestrator.sh, docs/factory.md]
supersedes: []
superseded_by: []
depends_on: []
journal_refs: []
tags: [factory]
---

## Context

The factory runs on the owner's Mac. The owner sometimes needs the machine
for other work. The only control was `~/.factory/STOP`. It ends the
orchestrator and its restart loop, so a person must start the loop again by
hand in the herdr pane.

## Decision

While `~/.factory/PAUSE` exists, each tick runs the sweeps, the watchdog and
`release.sh merge`, logs `PAUSE file found; start nothing new`, and returns.
It starts no job, team, resident pass or release cut. Running jobs finish or
reach their time limit. When the owner deletes the file, the next tick works
as before. Nobody needs to restart anything.

## Alternatives considered

- `STOP` only. It needs a manual restart, and the sweeps stop too, so old
  test binaries and the pty leak grow while the factory is off.
- Kill the running jobs on pause. A killed job loses its work and counts
  toward the time-limit stops. The owner can close tabs in herdr when the
  memory is needed at once.

## Consequences

A pause frees memory within about 90 minutes (the longest job limit is 150
minutes). Green PRs still merge during a pause, which uses no local CPU.
