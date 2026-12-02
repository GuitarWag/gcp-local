---
id: 20261201-114633-refresh-the-readme-test-counts-in
title: Refresh the README test counts in the release cut
status: accepted
date: 2026-12-01
branch: factory/release-test-counts
worktree: gcp-local-wt-counts
session: 31a3fa98-8ee7-48ed-8ce2-c871fd67d015
affects: [scripts/factory/release.sh, .agents/skills/factory/roles/janitor.md, docs/factory.md]
supersedes: []
superseded_by: []
depends_on: []
journal_refs: [31a3fa98-8ee7-48ed-8ce2-c871fd67d015#281, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#280, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#279, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#278, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#277, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#276, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#275, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#274, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#273, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#272]
tags: [factory]
---

## Context

Each merge changes the number of tests, so the test counts in `README.md`
drift after every merge. The janitor files out-of-date docs as a PR. From
2026-11-28 to 2026-12-01 it opened 9 PRs that only refreshed the counts, 5
of them in one night. Each PR used a review job and a CI run. #512 added
`scripts/test-counts.sh`, which measures the three suites and rewrites the
counts.

## Decision

`release.sh cut` runs `scripts/test-counts.sh` in the release worktree
after it folds the changelog. The new counts go into the release PR. The
worktree has no Python venv and no `node_modules`, so the cut installs them
first (about 25 seconds). If the install or the count fails, the cut logs it
and opens the release PR without new counts. The janitor no longer files
test counts.

## Alternatives considered

- Keep the janitor PRs. They cost a review job and a CI run each, and they
  are out of date again after the next merge.
- Remove the counts from `README.md`. Readers use them to see the size of
  the suites.
- A CI check that fails on stale counts. Every feature PR then needs the
  counts, and parallel PRs conflict on the same line.

## Consequences

The counts are correct at each release, not after each merge. A release cut
takes about 25 seconds more. A failed count never blocks a release.
