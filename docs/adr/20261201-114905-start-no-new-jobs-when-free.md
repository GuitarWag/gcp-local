---
id: 20261201-114905-start-no-new-jobs-when-free
title: Start no new jobs when free memory is low
status: proposed
date: 2026-12-01
branch: factory/memory-admission
worktree: gcp-local-wt-mem
session: 31a3fa98-8ee7-48ed-8ce2-c871fd67d015
affects: [scripts/factory/orchestrator.sh, docs/factory.md]
supersedes: []
superseded_by: []
depends_on: []
journal_refs: []
tags: [factory]
---

## Context

The orchestrator starts jobs and teams up to `FACTORY_MAX_JOBS` and
`FACTORY_MAX_TEAMS`. It does not look at memory. Each opencode agent uses
about 100 MB, and the shared `opencode serve` uses about 430 MB. On
2026-12-01 at 11:00, 17 agents ran on a 16 GB Mac. The system had 32% free
memory, and only 609 MB of 11.3 GB swap was free. When memory runs out,
macOS stops processes, and a stopped agent loses its work.

## Decision

At the start of each tick, the orchestrator reads the free memory
percentage. On macOS it reads `kern.memorystatus_level`, the value that
`memory_pressure` reports. On Linux it uses `MemAvailable` from
`/proc/meminfo`. If the value is under `FACTORY_MIN_FREE_MEM` (default 20),
the tick starts no new jobs and no new teams, and logs the reason. Running
jobs, residents, sweeps and releases continue. If the value cannot be read,
the tick starts jobs as before.

## Alternatives considered

- Free swap. macOS adds swap files when it needs them, so a small free swap
  value does not mean that memory is about to run out.
- `kern.memorystatus_vm_pressure_level`. It showed "warn" at 32% free under
  normal load, so a check on it would stop most starts.
- Lower `FACTORY_MAX_JOBS`. That also slows the factory when memory is free.

## Consequences

When memory is low, the factory slows down and does not start more agents.
It starts jobs again on the first tick that has enough free memory.
