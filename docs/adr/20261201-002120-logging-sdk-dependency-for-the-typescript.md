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
through `tests/go/go.mod`. The Python suite uses the REST discovery client
(`google-api-python-client`) for the new project-scope tests;
`tests/python/requirements.txt` carries no logging-specific client
(`google-cloud-logging` stays superseded). The emulator serves plaintext
REST only — no gRPC, no TLS.

## Decision

1. `tests/typescript/package.json` gains `@google-cloud/logging` and only
   that dependency line.
2. The TypeScript client uses the REST fallback transport —
   `fallback: true`, `protocol: 'http'`, an explicit port and anonymous
   auth pointed at the emulator — not gRPC.
3. `tests/python/requirements.txt` gains `google-api-python-client`
   (test-only), used with `static_discovery=True` and
   `AnonymousCredentials`; Go needs no change.

## Alternatives considered

- **Python-side `google-cloud-logging` dependency.** Rejected — the
  REST-only spec scopes Python to the emulator's plaintext REST surface,
  and the old ADR's Python-side line is superseded by this record.
- **gRPC logging surface with TLS.** Rejected — the emulator serves
  plaintext REST only, and a gRPC surface is out of scope for this issue.

## Consequences

- The TypeScript suite gains one dependency.
- Metric and exclusion coverage comes from the Go and Python suites (the
  real TS SDK has no metric or exclusion surface).
- The Python suite gains one test-only dependency.
- Issue #160's planned `requirements.txt` change (`google-cloud-logging`
  for Python) is dropped as superseded.
