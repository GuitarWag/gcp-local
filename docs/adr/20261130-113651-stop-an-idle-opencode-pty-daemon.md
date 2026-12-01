---
id: 20261130-113651-stop-an-idle-opencode-pty-daemon
title: Stop an idle opencode-pty daemon that leaks pipes
status: accepted
date: 2026-11-30
branch: fix/factory-pty-leak
worktree: gcp-local
session: 31a3fa98-8ee7-48ed-8ce2-c871fd67d015
affects: [scripts/factory/orchestrator.sh, docs/factory.md]
supersedes: []
superseded_by: []
depends_on: []
journal_refs: [31a3fa98-8ee7-48ed-8ce2-c871fd67d015#210, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#209, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#208, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#207, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#206, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#205, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#204, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#203, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#202, 31a3fa98-8ee7-48ed-8ce2-c871fd67d015#201]
tags: []
---

## Context

All factory agents run in opencode. Each opencode TUI connects to one
shared `opencode serve --service` process, and that service runs shell
commands through one `opencode-pty` daemon. The opencode-pty 0.6.0 daemon
does not close the pipes of finished shells. On 2026-11-30 the daemon ran
for 28 hours. It held 3177 open pipes with no child shells and used 1.1 GB.
The Mac had 16 GB of RAM, and swap was full: 11.1 GB of 11.3 GB.

When the daemon stops, the service starts a new daemon for the next shell
command. A daemon with no child process runs no shell, so no agent loses a
command. When the operator stopped the daemon by hand, swap use went from
11.1 GB to 7.0 GB.

## Decision

Each tick, the orchestrator finds each `opencode-pty` process. It stops a
daemon that has no child process and more than `FACTORY_PTY_PIPES` (default
1000) open pipes. The orchestrator writes a log line for each stop.

## Alternatives considered

- Restart `opencode serve` when no jobs run. The resident janitor and scout
  always run in opencode, so this case never occurs. A restart also breaks
  the connection of every running agent.
- Stop the daemon on a fixed schedule. A stop while a shell runs loses that
  command.
- Wait for an opencode-pty fix. The leak fills swap in about one day.

## Consequences

The daemon memory stays small while the factory runs. A shell command that
starts between the check and the stop can fail; the agent sees an error and
can run the command again. When a later opencode-pty version fixes the
leak, the daemon never reaches the limit, and this check does nothing.
