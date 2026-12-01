---
id: 20261128-154614-logging-sdk-dependencies-for-python-and
title: Logging SDK dependencies for Python and TypeScript test suites
status: superseded
date: 2026-11-28
branch: factory/135
worktree: f135
affects:
  - tests/python/requirements.txt
  - tests/typescript/package.json
supersedes: []
superseded_by: [20261201-002120-logging-sdk-dependency-for-the-typescript]
depends_on: []
journal_refs: []
tags: [logging, dependencies, tests]
---

## Context

Issue #135 adds Logging v2 emulation: log management, sinks, metrics-based
counters, and exclusions. The Python and TypeScript integration suites use
the real GCP client libraries, so they need `google-cloud-logging` (Python)
and `@google-cloud/logging` (TypeScript) against the emulator. The Go suite
needs no new dependency because `google.golang.org/api/logging/v2` is
already available through `tests/go/go.mod`.

## Decision

1. The Python test suite gains `google-cloud-logging` and the TypeScript
   test suite gains `@google-cloud/logging`.
2. The dependency lines land with the follow-up test issue (#160), not in
   this PR. This PR only adds the route stubs and the shared helpers.

## Alternatives considered

- **Add the dependency lines in this PR.** They are dead weight until the
  tests exist, and the policy check flags a new dependency without an ADR
  at merge time, not at stub time.
- **Write the tests against raw HTTP.** The compatibility target is the
  real SDK wire behaviour, not hand-rolled requests.

## Consequences

- The follow-up test issue (#160) bumps the lockfiles and installs the two
  SDKs.
- The Go suite keeps using `google.golang.org/api/logging/v2` with no new
  module.
