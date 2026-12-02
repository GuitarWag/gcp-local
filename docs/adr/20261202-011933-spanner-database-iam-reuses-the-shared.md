---
id: 20261202-011933-spanner-database-iam-reuses-the-shared
title: Spanner database IAM reuses the shared policy store
status: accepted
date: 2026-12-02
branch: factory/583
worktree: 583
affects:
  - internal/services/spanner/*
  - internal/gateway/gateway.go
supersedes: []
superseded_by: []
depends_on: []
journal_refs: []
tags: [service, factory]
---

## Context

The spanner database admin surface needs `GetIamPolicy` / `SetIamPolicy` /
`TestIamPermissions` on database resources (part of #507, built as the
second PR #583 after the diff cap split the original PR). Real admin
tooling and the Terraform provider read and write database policies
before they provision anything, so the round trip must work.

The emulator already has a shared resource-level IAM policy store,
`internal/iam` (namespace `iam/policies`), constructed once per gateway
and passed to the services that need it. Bigtable stores its table and
backup policies there. The store is plain data: bindings round-trip, the
etag is recomputed on write, and no permission is ever enforced.

## Decision

Spanner stores database policies in the shared `internal/iam` store,
keyed by the full database resource name
(`projects/<project>/instances/<instance>/databases/<database>`). The
gateway passes the store to `spanner.New` the same way it passes it to
bigtable. Dropping a database deletes its policy, so a recreated database
starts with an empty policy. `TestIamPermissions` echoes the requested
permissions back; the emulator has no notion of a caller.

The RPCs live in `internal/services/spanner/iam.go` on the existing
`adminServer`. The store keeps its single namespace; no new state.Store
namespace is added.

## Alternatives considered

- **A spanner-owned policy map on the Service.** Rejected: it duplicates
  the store, forks the etag and binding shapes, and drops the
  `/admin/reset` wipe that the shared namespace gets for free.
- **Enforcing permissions on the data path.** Rejected: the emulator has
  no authenticated caller, so enforcement would be theatre. Every other
  service treats policies as data.

## Consequences

- Database policies survive a restart on the BoltDB backend and are
  wiped by `/admin/reset` with the rest of the namespace.
- The per-service IAM shape now matches for bigtable and spanner; a
  future service adds three RPCs and one constructor parameter.
- The wire behaviour is identical to bigtable's IAM, including the
  accepted-and-ignored update mask on `SetIamPolicy`.

