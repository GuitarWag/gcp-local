---
id: 20261201-100603-ratchet-exceptions-file-for-review-adjudicated
title: Ratchet exceptions file for review-adjudicated guardrail growth
status: accepted
date: 2026-12-01
branch: main
worktree: gcp-local
affects:
  - scripts/ci/policy.sh
  - scripts/ci/policy-exceptions.txt
supersedes: []
superseded_by: []
depends_on: [20261126-214345-ci-guardrails-mechanical-checks-over-written]
journal_refs: []
tags: [process, ci]
---

## Context

ADR 20261126-214345 made the escape hatches ratchets: the count of
`//nolint`, `ast-grep-ignore`, skipped tests and golangci-lint exclusion
rules may not grow. The check is mechanical and runs on every PR, so a
growth that is legitimately justified — for example a new skipped test
that documents a known upstream defect, or a new `//nolint` on a
generated line — fails the PR just like a silencing one. Today the only
way through is to silence the check, which is the failure the ratchet
exists to stop.

With no human gate, the review stage is the only check on a
guardrail-only PR (ADR 20261126-214345, consequence: "the review stage
is the only check on such PRs"). That makes the review stage the natural
adjudicator for a justified growth, but the adjudication must be
mechanical once recorded.

## Decision

1. `scripts/ci/policy-exceptions.txt` is the single exceptions file. It
   holds one entry per line: `<ratchet name> | <reference>`, where
   `<ratchet name>` is the exact ratchet name as reported by
   `scripts/ci/policy.sh` and `<reference>` is the review reference that
   approves the growth (for example the issue or PR that adjudicates it).
2. `scripts/ci/policy.sh` reads the file fresh on each run. A ratchet
   that grows is excepted, and reported as excepted, when a
   corresponding entry is present; the hard policy failures never read
   the file.
3. Only ratchets qualify. Hard policy failures — file size, diff size,
   tests-required, changelog, guardrail split — never read the exceptions
   file and never qualify. An exception that qualified a hard failure
   is a failure, not an exception.
4. The review stage stays the only check on the file. The exceptions
   file is a guardrail-adjacent change: it is read by the mechanical
   check, but only the review stage may approve its contents. The
   mechanical check cannot self-approve an exception.
5. The mechanism extends, not replaces, the escape-hatch ratchet rule of
   ADR 20261126-214345. The ratchet still runs and still fails on growth
   without a matching entry; the file only records which growths the
   review stage already adjudicated.

## Alternatives considered

- **A per-PR override flag in the PR title or body.** Rejected: a flag a
  PR can set is a flag the author can set. It is the weakest form of the
  same escape hatch.
- **Hand-editing the ratchet counts in policy.sh.** Rejected: the PR
  must not be able to edit its own judge. A file reviewed by the review
  stage keeps the adjudication in the human-in-the-loop check.
- **Comments in the file per entry.** Rejected: one entry per line,
  mechanically comparable with the ratchet name, keeps the file
  diffable and reviewable.

## Consequences

- A justified ratchet growth lands as an exceptions-file change plus the
  growth it justifies, reviewed in the same PR.
- The exceptions file is small by design and lives under
  `scripts/ci/`, so it changes only in guardrail-only PRs like any other
  guardrail file.
- Empty file, no exceptions: the ratchet behaves exactly as ADR
  20261126-214345 specified.
- A stale entry that no longer matches a real growth is caught by the
  review stage, which is the only check on the file.
