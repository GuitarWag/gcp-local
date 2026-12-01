---
id: 20261130-032100-bigtable-cluster-less-backup-storage
title: "bigtable: cluster-less backup storage"
status: accepted
date: 2026-11-30
branch: factory/302
worktree: f302
affects: []
supersedes: []
superseded_by: []
depends_on: []
journal_refs: []
tags: []
---

## Context

The emulator serves the Bigtable table-admin surface, which includes
backups (issue #302). The real `google.bigtable.admin.v2.Backup` resource
name is `projects/{project}/instances/{instance}/clusters/{cluster}/backups/{backup}`,
and the backup is stored in the cluster identified by the prefix
`projects/{project}/instances/{instance}/clusters/{cluster}`. The emulator
models no real instance or cluster resources, so a backup cannot hang off
a real cluster record.

## Decision

1. Backups are keyed by the cluster parent segment of the backup resource
   name (`projects/{project}/instances/{instance}/clusters/{cluster}`).
2. Backup helper records are stored under the `bigtable/backups` namespace
   in the shared `state.Store`, following the same pattern as the existing
   `bigtable/tables` and `bigtable/rows` namespaces; helper records live in
   `model.go` and `store.go`.
3. On create, the cluster parent segment of the backup resource name is
   parsed and validated; the record is rejected if the segment is empty or
   malformed.
4. `ListBackups` keys the list on the cluster segment prefix of the backup
   resource name, not on any cluster resource record.
5. No cluster get/list methods are added.

## Alternatives considered

- **A synthetic cluster record.** Rejected: it adds a resource the emulator
  does not model, and it would invent cluster semantics the real Bigtable
  does not have for this surface.
- **A directory-per-instance layout.** Rejected: same problem (it invents
  a resource the emulator does not model), and the store is keyed by the
  full name anyway, so a per-instance layout solves nothing.

## Consequences

- No cluster get/list methods exist; the cluster segment is a key, not a
  record.
- The cluster segment must parse at create time; a malformed backup name is
  an `InvalidArgument` at creation.
- `ListBackups` lists by cluster segment prefix, keyed off the parent
  segment, not off any cluster record.
