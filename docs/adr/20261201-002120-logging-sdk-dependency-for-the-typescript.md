---
id: 20261201-002120-logging-sdk-dependency-for-the-typescript
title: Logging SDK dependency for the TypeScript test suite
status: accepted
date: 2026-12-01
branch: factory/135
worktree: f135
affects:
  - tests/typescript/package.json
supersedes: [20261128-154614-logging-sdk-dependencies-for-python-and]
superseded_by: []
depends_on: []
journal_refs: []
tags: [logging]
---

## Context

The TypeScript integration suite needs `@google-cloud/logging` to exercise
the project-scope Logging surface through the real SDK. The Go suite needs
no new dependency: `google.golang.org/api/logging/v2` is already available
through `tests/go/go.mod`. The Python suite needs no new dependency either:
it drives plain HTTP against the emulator and `tests/python/requirements.txt`
carries no logging client (the old ADR's plan to add `google-cloud-logging`
there is superseded by this record). The emulator serves plaintext REST
only — no gRPC, no TLS.

## Decision

1. `tests/typescript/package.json` gains `@google-cloud/logging` and only
   that dependency line.
2. The TypeScript client uses the REST fallback transport —
   `fallback: true`, `protocol: 'http'`, an explicit port and anonymous
   auth pointed at the emulator — not gRPC.
3. No Python or Go dependency changes.

## Alternatives considered

- **Python-side `google-cloud-logging` dependency.** Rejected — the
  REST-only spec scopes Python to the emulator's plaintext REST surface,
  and the old ADR's Python-side line is superseded by this record.
- **gRPC logging surface with TLS.** Rejected — the emulator serves
  plaintext REST only, and a gRPC surface is out of scope for this issue.

## Consequences

- The TypeScript suite gains one dependency.
- Metric and exclusion coverage comes from the Go suite (the real TS SDK
  has no metric or exclusion surface); the Python suite drives plain HTTP
  and covers no logging client either.
- Issue #160's planned `requirements.txt` change (`google-cloud-logging`
  for Python) is dropped as superseded.
