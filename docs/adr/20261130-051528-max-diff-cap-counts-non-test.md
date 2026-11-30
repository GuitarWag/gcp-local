---
id: 20261130-051528-max-diff-cap-counts-non-test
title: Max diff cap counts non-test lines (tests excluded like lockfiles)
status: accepted
date: 2026-11-30
branch: factory/317
worktree: f317
affects: []
supersedes: [20261126-214345-ci-guardrails-mechanical-checks-over-written]
superseded_by: []
depends_on: []
journal_refs: []
tags: []
---

## Context

The 1500-line diff cap counts every changed line in every non-excluded
file. Combined with the service-needs-tests rule, a legitimately sized
feature whose code fits under the cap but whose tests do not land as one
PR cannot merge. The #223 split-PR workaround — split a branch into a
code-only PR and a tests-only PR — is the documented escape, and it fails
on both sides: a 2697-line branch fails MAX_DIFF, and its code-only
branch fails the tests-required rule. The cap exists to force plans to
split work, not to block the tests of a feature whose code fits.

## Decision

Exclude `tests/**` from the diff-size count, the way the lockfile
exclusions work today (`go.sum`, `tests/go/go.sum`,
`tests/typescript/pnpm-lock.yaml`, `*.pb.go`, `CHANGELOG.md`). The cap
itself stays 1500; only the count changes. A diff that is under 1500
non-test lines passes even when its tests are large, while the
service-needs-tests rule and the cap on non-test lines both stay intact.

## Alternatives considered

Keep the cap as-is and codify the split-PR recipe in `docs/factory.md`.
Rejected: written rules lose to mechanical checks, which is the premise
of ADR 20261126-214345. Accept a per-PR owner-approved override of the
cap. Rejected: it is the weakest option, and it weakens the check for
exactly the case it exists to stop.

## Consequences

Large features whose non-test code fits the cap can land with their
tests in one PR. The tests-required rule and the 1500-line cap on
non-test lines stay as hard gates. Consequence of ADR 20261126-214345,
"Large features need several PRs because of the 1500-line diff limit",
becomes stale; this record supersedes it.
