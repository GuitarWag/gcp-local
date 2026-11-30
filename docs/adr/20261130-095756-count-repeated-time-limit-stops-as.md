---
id: 20261130-095756-count-repeated-time-limit-stops-as
title: Count repeated time-limit stops as failed attempts
status: accepted
date: 2026-11-30
branch: fix/factory-time-limit-fail
worktree: gcp-local
session: 31a3fa98-8ee7-48ed-8ce2-c871fd67d015
affects: [scripts/factory/herdr.sh, scripts/factory/orchestrator.sh, docs/factory.md]
supersedes: []
superseded_by: []
depends_on: [20261128-094405-longer-time-limit-for-review-and]
journal_refs: [31a3fa98-8ee7-48ed-8ce2-c871fd67d015#31, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#30]
tags: []
---

## Context

ADR 20261128-094405 made a herdr job that reaches the time limit with a
changing screen end without a failed attempt. That stopped the janitor from
closing issues whose jobs still worked. It also removed every limit on a job
that always runs too long: on 2026-11-30, accept for #135 reached the
150-minute limit 3 times in 6 hours and kept its slot each time.

## Decision

The orchestrator counts time-limit stops for each issue and role in
`~/.factory/run/limit-<issue>-<role>`. The first stop ends with no failed
attempt, as before. The stop that reaches `FACTORY_LIMIT_STOPS` (default 2)
records a failed attempt and resets the count. A job that finishes normally
removes the count. Failed attempts then follow the normal rule: 3 at one
stage flag the issue for the janitor.

This amends the time-limit rule of ADR 20261128-094405. Its other
decisions (150 minutes for review and accept, the build WIP gate) stay.

## Alternatives considered

- Raise the time limit again. A job that loops still loops, only slower.
- Fail on every time-limit stop. That brings back the problem that ADR
  20261128-094405 fixed.

## Consequences

A job that always runs too long gets flagged after about 6 stops (3 failed
attempts, each after 2 stops), not never. The count lives in a local file,
so a reboot that clears `~/.factory/run` resets it.
