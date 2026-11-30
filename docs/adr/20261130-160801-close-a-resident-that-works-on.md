---
id: 20261130-160801-close-a-resident-that-works-on
title: Close a resident that works on one pass too long
status: proposed
date: 2026-11-30
branch: fix/factory-resident-watchdog
worktree: gcp-local
session: 31a3fa98-8ee7-48ed-8ce2-c871fd67d015
affects: [scripts/factory/herdr.sh, scripts/factory/orchestrator.sh, docs/factory.md]
supersedes: []
superseded_by: []
depends_on: []
journal_refs: [31a3fa98-8ee7-48ed-8ce2-c871fd67d015#226, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#225, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#224, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#223, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#222, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#221]
tags: []
---

## Context

The janitor and the scout are resident agents. They stay open in a herdr
tab, and the orchestrator types "RUN PASS" when a pass is due. When the
resident is busy, the orchestrator only logs "retry next tick". On
2026-11-30 the janitor got "RUN PASS" at 10:57. The model API (GLM 5.3
Flash) returned server errors, and opencode retried for more than 4.5
hours. In that time the janitor did no cleanup and reset no flagged issue.
The watchdog for stage jobs does not check residents.

## Decision

When the orchestrator sends "RUN PASS", it writes the time to
`run/resident-<role>.since`. When a later tick finds the resident busy for
`FACTORY_RESIDENT_MAX_MIN` minutes (default 90) or more, the orchestrator
closes the resident tab. The next tick starts a new resident with an empty
context, and the new resident gets "RUN PASS" when it is idle. When the file
is missing (a resident that was busy before this change), the tick writes
the current time.

## Alternatives considered

- Send Esc to interrupt the agent. The model outage continues, and the old
  context (66% full in the case above) stays.
- Use the screen-unchanged check of the stage-job watchdog. opencode
  updates its retry line, so the screen changes during an outage.

## Consequences

A resident that cannot reach its model frees itself after about 90 minutes.
If the model is still down, the new resident can also get stuck, and the
orchestrator closes it again after the next 90 minutes. Work that the
resident did not commit stays in its worktree.
