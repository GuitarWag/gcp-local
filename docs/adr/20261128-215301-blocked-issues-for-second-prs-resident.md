---
id: 20261128-215301-blocked-issues-for-second-prs-resident
title: Blocked issues for second PRs, resident pass check
status: accepted
date: 2026-11-28
branch: feat/factory-blocked
worktree: gcp-local
session: 31a3fa98-8ee7-48ed-8ce2-c871fd67d015
affects:
  - scripts/factory/orchestrator.sh
  - scripts/factory/herdr.sh
  - .agents/skills/factory/roles/build.md
  - .agents/skills/factory/roles/fix.md
supersedes: []
superseded_by: []
depends_on: [20261126-211742-autonomous-agent-factory-label-state-machine]
journal_refs: [31a3fa98-8ee7-48ed-8ce2-c871fd67d015#31, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#30]
tags: [process, factory]
---

## Context

Two manual rescues on 2026-11-28:

- The review of #167 (CVE scan in CI) asked for the dependency bumps in a
  separate PR, because a guardrail change must not mix with code. The
  team opened #192 with `Refs #45`. No issue owned #192, so no stage
  merged it. The boss waited for hours, and the idle nudge filled its
  context.
- The orchestrator typed `RUN PASS` into a new resident janitor before
  its TUI was ready. The text was lost, and the next pass came one hour
  later.

## Decision

1. A new label, `factory:blocked`. An issue with it waits for the issue
   in its last `<!-- factory:blocked-by #N -->` comment. The orchestrator
   skips it, and removes the label when #N closes.
2. When a team needs a second PR, the boss files a new issue in
   `stage:review` with `Part of #<issue>`, opens the PR with
   `Closes #<new issue>`, and parks its own issue with the label and the
   comment. Then it releases its claim, and the orchestrator closes the
   team.
3. After `RUN PASS`, the orchestrator waits up to 60 seconds for the
   resident to show `working`. If it does not, the pass is not recorded,
   and the next tick sends it again.

## Alternatives considered

- **Merge side PRs with green checks from the release script.** That
  merges code that no review or accept stage saw.
- **Let the boss wait.** It holds a team slot, and it can wait for good.

## Consequences

- The second PR goes through review, accept and merge like any issue.
- A slow resident can get `RUN PASS` twice. It then does two passes.
