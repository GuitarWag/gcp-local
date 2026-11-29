---
id: 20261129-113345-close-a-stuck-team-after-repeated
title: Close a stuck team after repeated nudges
status: accepted
date: 2026-11-29
branch: fix/factory-stuck-team
worktree: gcp-local
session: 31a3fa98-8ee7-48ed-8ce2-c871fd67d015
affects: [scripts/factory/herdr.sh, scripts/factory/orchestrator.sh, docs/factory.md]
supersedes: []
superseded_by: []
depends_on: []
journal_refs: [31a3fa98-8ee7-48ed-8ce2-c871fd67d015#177, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#176, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#175, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#174, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#173, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#172, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#171, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#170, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#169, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#168]
tags: []
---

## Context

The orchestrator nudges the boss of a team when every agent in the team is
idle for `FACTORY_TEAM_IDLE` minutes. On 2026-11-28 and 2026-11-29, team f98
got a nudge every 10 to 20 minutes for more than 11 hours. The team made no
new commit, and it held one of the 8 build slots. Each nudge also added text
to the boss context.

The busy check cannot detect this case. A nudge makes the boss work for a
short time, so the idle timer starts again after each nudge.

## Decision

The orchestrator counts the nudges for each team against the HEAD commit of
the team worktree. A new commit sets the count to 1. When the count goes
above `FACTORY_TEAM_NUDGES` (default 3), the orchestrator closes the team tab
and drops the team claim. The drop records a failed attempt, so an issue
that gets stuck 3 times is flagged for the janitor. The next tick can start
a new team on the same branch.

Team workers can use `agent:provider/model` in `FACTORY_WORKER`, the same
form as `FACTORY_BOSS`. The docs now say so.

## Alternatives considered

- Reset the count when any agent works. Each nudge makes the boss work, so
  the count never reaches the limit.
- Release the claim with no failed attempt. A team that always gets stuck
  then loops for ever and is never flagged.
- Stop the nudges and do nothing else. The team keeps its build slot.

## Consequences

A stuck team frees its slot after about 4 nudge intervals with no commit. A
team that works for a long time with no commit (for example, a long test
run) gets closed only when every agent is idle, so the busy check still
protects it. Uncommitted work stays in the worktree, and the next team
starts in the same worktree.
