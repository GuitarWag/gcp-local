---
id: 20261203-095355-custom-roles-and-disabled-service-accounts
title: "custom roles and disabled service accounts"
status: accepted
date: 2026-12-03
branch: factory/750
worktree: f750
affects: []
supersedes: []
superseded_by: []
depends_on: []
journal_refs: []
tags: []
---

## Context

Issue #750 (subtask #753) adds two related IAM surfaces: `projects.roles`
(project-level custom roles) and `roles` (predefined roles), plus
enable/disable on the existing service-account records. The real
`google.iam.admin.v1.ProjectsRoles` surface has no backing storage in this
emulator today, and the predefined roles catalog is API-documented static
data, not user state. Service-account disable state must also be visible to
the iamcredentials surface so that a disabled account is refused on
generateAccessToken / generateIdToken / signBlob / signJwt.

## Decision

1. The predefined-roles catalog is static data compiled into
   `internal/services/iamadmin/roles.go`: no storage, no mutations. `GET
   /v1/roles/{roleName}` and `GET /v1/roles` read it directly;
   `POST /v1/roles:queryGrantableRoles` filters a copy by the requested
   resource name's service. Unknown predefined roles return 404.
2. Custom `projects.roles` records live in a new `iamadmin/roles` namespace
   in the shared `state.Store`, keyed by the full resource name
   (`projects/{project}/roles/{roleId}`), value = the JSON role record. The
   namespace is wiped by `/admin/reset`. Soft delete sets `deleted=true`;
   the ID is reserved forever and the record is never purged. `etag` is
   bumped on every write. Both the deleted-flag and the record shape live in
   the same JSON as the rest of the role.
3. `stage` is omitted while `ALPHA` and `deleted` is omitted while false,
   matching proto3 JSON; both are read-only. The `disabled` flag on the
   service-account record is the single shared source of truth for
   disable state (no new store); it is included only while true.
4. iamadmin claims the `:disable` and `:enable` colon actions on
   `serviceAccounts/{sa}` (POST, idempotent, 404 concrete-project / 403
   wildcard on unknown) and dispatches `projects/{p}/roles*` paths to the
   roles handler. It keeps passing `:generateAccessToken`, `:generateIdToken`,
   `:signJwt` and `:signBlob` through to iamcredentials unchanged.
5. iamcredentials refuses a disabled account on
   generateAccessToken / generateIdToken / signBlob / signJwt with 404
   NOT_FOUND "Account disabled". Validation errors on the payload stay
   first (400 INVALID_ARGUMENT). Validation errors on unknown accounts stay
   permissive, as today.

## Alternatives considered

- **A dedicated storage service for roles.** Rejected: roles are one
  resource type that shares the service-account store; a new service would
  duplicate the namespace and reset machinery for no benefit.
- **Persisting the predefined-roles catalog.** Rejected: it is static,
  documented API data with no user mutations; storage would invite drift
  that the wire format cannot express.
- **A separate disabled-state store on service accounts.** Rejected: the
  existing record already carries the flag, and disable/enable must round-trip
  through the same record that CRUD and console already read.

## Consequences

- Deleted roles are never purged; their IDs stay reserved (create with a
  deleted ID is 409 FAILED_PRECONDITION; undelete is the only way back).
- The `etag` field moves on every write, so callers must re-read after a
  patch/delete/undelete before the next mutation.
- iamcredentials gains a store reference; it reads the
  `iamadmin/serviceAccounts` record to refuse disabled accounts.
- The catalog is a compiled-in data file: adding or changing a predefined
  role means a code change and a rebuild.
