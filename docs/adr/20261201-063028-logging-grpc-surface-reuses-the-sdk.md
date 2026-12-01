---
id: 20261201-063028-logging-grpc-surface-reuses-the-sdk
title: Logging gRPC surface reuses the SDK loggingpb package
status: proposed
date: 2026-12-01
branch: factory/404
worktree: f404
affects: []
supersedes: []
superseded_by: []
depends_on: []
journal_refs: []
tags: []
---

## Context

The emulator served Cloud Logging over REST only (`/v2/entries:write`,
`/v2/entries:list`). The real `cloud.google.com/go/logging` client —
`logging.NewClient` with `Logger.LogSync`, and `logadmin` for read-back —
uses the gRPC transport (`google.logging.v2.LoggingServiceV2`). Real SDK
users of that client could not write or list logs against the emulator,
so the #404 accept run failed its scenario on exactly that.

Every other gRPC-backed service in this repo (pubsub, firestore,
bigtable, spanner) implements its gRPC surface against the generated pb
package from the matching cloud SDK module, which the main `go.mod`
already carries for those services.

## Decision

Implement the logging gRPC surface in `internal/services/logging/grpc.go`
against `cloud.google.com/go/logging/apiv2/loggingpb`, and add
`cloud.google.com/go/logging` to the main `go.mod`. The surface covers
`WriteLogEntries` and `ListLogEntries`; both share the storage and filter
logic with the existing REST handlers. The dependency is the same
SDK-pb-package pattern the binary already uses for four other services;
it pulls in generated protos plus their transport deps only.

## Alternatives considered

- Hand-rolled protobuf encoding for the two methods: rejected — it
  duplicates wire-format work the generated package already owns and
  diverges from the established per-service pattern.
- Tell scenario authors to use the generated REST client
  (`logging/apiv2.NewRESTClient`): rejected — the compatibility target is
  the real SDK path (`logging.NewClient` + `LogSync`), not a subset of
  it; the accept holdout drives exactly that path.

## Consequences

- The binary gains `cloud.google.com/go/logging` as a direct dependency;
  it is generated pb code plus transport, not a runtime engine.
- Real high-level logging clients (gRPC transport) work against the
  emulator for write and list. The generated REST client keeps working.
- New SDK releases of the logging module update the wire types the
  emulator serves; this is the same maintenance surface pubsub,
  firestore, bigtable and spanner already have.
