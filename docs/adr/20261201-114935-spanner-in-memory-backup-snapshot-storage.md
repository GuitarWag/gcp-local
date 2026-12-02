---
id: 20261201-114935-spanner-in-memory-backup-snapshot-storage
title: "spanner: in-memory backup snapshot storage"
status: accepted
date: 2026-12-01
branch: factory/507
worktree: f507
affects:
  - internal/services/spanner/**
supersedes: []
superseded_by: []
depends_on:
  - 20261126-162636-spanner-emulator-sqlite-per-database-buffered
journal_refs: []
tags: [spanner]
---

## Context

Issue #507 adds Spanner backups to the emulator. A backup of a database
must capture the state of that database at create time so that a restore
can replay it later. The Spanner emulator already keeps each database as
one in-memory SQLite database (see the spanner engine ADR), so the backup
snapshot must fit the same lifecycle: it dies with the engine.

## Decision

1. A backup keeps an in-memory SQL dump of the source database (CREATE TABLE
   + INSERT statements), captured at create time and stored in the backup
   record in model.go.
2. The snapshot is not persisted to disk. It lives and dies with the engine,
   the same lifecycle as the per-database SQLite database.
3. There is no on-disk backup storage, no expiry machinery, and no
   incremental chains. The emulator stores a single full snapshot per
   backup and holds it only in memory.
4. IAM for databases reuses the shared internal/iam store (namespace
   iam/policies). The IAM decision itself is documented in follow-up issue
   #540, not in this ADR. This ADR covers the snapshot half of the spec.

## Alternatives considered

- **Write the snapshot to disk.** Rejected: it would add a storage layout
  outside the per-database SQLite lifecycle, and backup records on disk
  would outlive the engine in a way the rest of the emulator does not
  support.
- **Incremental chains.** Rejected: the emulator has no commit log or
  change feed to diff against, so an incremental snapshot cannot be built
  without new machinery out of scope for this spec.
- **Persisting snapshots to state.Store.** Rejected: the store is keyed by
  record names, not by SQL dumps, and a multi-megabyte dump does not fit
  the record model. In-memory storage matches how the source database is
  already held.

## Consequences

- A backup record holds a full SQL dump in memory; the larger the database,
  the larger the backup record.
- A snapshot dies with the engine. A restart loses all backups, the same
  way a restart loses the databases themselves.
- Restore replays the stored dump; it does not depend on a live source
  database.
- The snapshot capture happens at create time, so a restore replays the
  state at backup creation, not at restore time.
- The IAM half of the spec (database-level IAM) is deferred to issue #540;
  this ADR does not decide where IAM policy records live.
