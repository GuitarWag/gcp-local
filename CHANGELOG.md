# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
Until 1.0.0, breaking changes may land in minor releases.

## [Unreleased]

## [0.60.0] - 2026-12-03

### Added

- **Console list rows and times.** The console has one shared list-row component: the short name sits on the left on one line with ellipsis, metadata sits in a smaller grey line under it, the full resource name shows as a title tooltip and in the detail panel with a copy button, and the selected row shows a blue left bar and a tinted background. Times render in the real console format, with relative times where recent change matters. Card and code text wrap inside the cards, and a result count appears above each table. The Cloud Storage page renders its buckets and objects through the component. Part of #666.

### Fixed

- **Console icon font.** The vendored Material Symbols subset keeps only
  the icons the console renders. The shared list rows and the About panel
  use four icons outside that set (`chevron_right`, `content_copy`,
  `expand_more`, `open_in_new`), so those spots rendered the ligature name
  as raw text instead of the glyph. The subset now covers all 30 icon
  names, which also fixes the About panel toggle on the Pub/Sub page. Two
  more icons are now in the subset: the copy button success icon
  (`check`) and the About panel open toggle (`expand_less`).

## [0.59.0] - 2026-12-03

### Added

- **BigQuery ML models, routines and service account email.** The emulator
  now serves BigQuery ML models (list/get/patch/delete), user-defined
  routines (insert/list/get/update/delete) and the projects.getServiceAccount
  call on `/bigquery/v2`, so the real SDKs in Go, Python and TypeScript can
  use them. Routine IAM verbs (getIamPolicy/setIamPolicy/testIamPermissions)
  are served on the routine resource paths. Models have no real insert route
  in the API, so tests seed them through the test-only admin route
  POST /admin/bigquery/models. Tracked in #749.

## [0.58.0] - 2026-12-03

### Added

- **Connect panel SDK example tabs.** The Overview Connect panel now renders Go, Python and TypeScript SDK example tabs. Each tab shows the smallest working storage client example for that language, with the real request host inlined. The Copy control still copies the export lines. Tracked in #742.

## [0.57.0] - 2026-12-03

### Added

The Overview page (/console) now has a Connect panel with the export lines for every enabled service (the same lines `gcp-local env` prints, with the real port), a Copy button, and a note with the fake credentials path.

## [0.56.0] - 2026-12-03

### Added

- **Overview table shows per-service counts.** The Overview page's service table now shows, per service, the count of its main resources in a Count column, read from the same state the service page reads, with an em dash where a service exposes no count or the adapter fails. Closes #668.

## [0.55.0] - 2026-12-03

### Added

- **Console shared list states.** Every console list and table now shows a shared empty state: a short sentence plus a hint naming the gcloud/bq/redis command or the API to create the first resource, a loading state on the first fetch, and an inline error state when a list request fails. Selection-gated containers keep their pre-selection hint visible until you pick a parent resource.

## [0.54.0] - 2026-12-03

### Added

- **Cloud SQL sqladmin users, ssl certs and instance lifecycle.**
  `/sql/v1beta4` now serves the sqladmin v1beta4 users, ssl certs, tiers and instance lifecycle surface: users (insert/get/list/update/delete — host immutable, passwords stored but never returned, duplicate insert 409), client ssl certs (insert/get/list/delete plus createEphemeral, whose synthetic ~1h cert is never persisted), a static tiers list, and the instance lifecycle methods (restart/failover/promoteReplica/startReplica/stopReplica/clone/resetSslConfig), all returning DONE operations readable through operations.get. Instance delete cascades the new records. Closes #623.

- **Console safe delete pattern.** Every destructive button on the console pages uses one shared red-outline style, stays disabled until an item is selected, and confirms by naming the item — storage object, firestore document, workflow, task, IAM account and key — before the delete runs; success shows a short message and refreshes the list. Closes #667.

## [0.53.0] - 2026-12-02

### Added

- **Pub/Sub SchemaService.** The emulator now serves the Pub/Sub SchemaService.
  It creates and gets schemas (FULL and BASIC views, plus a revision by
  revision id), lists schemas and schema revisions (newest first), commits
  and rolls back revisions, deletes schema revisions and deletes schemas, and
  validates schemas and messages. Both gRPC and the REST API are served, with
  AVRO and PROTOCOL_BUFFER schema types. Closes #624.

- **Cloud Functions v2 operations and locations.** v2 functions create, patch and delete calls now return long-running Operations, and operations.get and operations.list are served. Location and runtime discovery is served: locations.list (including the v1 locations path that the shared location client uses) and runtimes.list. generateUploadUrl is served, and its upload URL accepts zip archive uploads. Closes #625.

- **Pub/Sub console "About this service" panel.** The Pub/Sub console page now shows a collapsible panel with the one-sentence service description, the `export PUBSUB_EMULATOR_HOST=<host>` line, the supported and unsupported method lists from the apicoverage data, the divergences note and a docs link; the panel is closed by default and remembers its state in localStorage. Closes #664.

- **Offline console fonts.** The console now works with no network. Roboto, Roboto Mono and the Material Symbols icons the console uses are embedded in the binary and served from /console/static/fonts/ instead of being requested from Google Fonts. Sidebar icons and text render offline, on a plane or in CI. Closes #665.

## [0.52.0] - 2026-12-02

### Added

- **Workflows console page shows executions.** The Workflows page gains an Executions panel for the selected workflow. It lists the workflow's executions newest-first with a state pill, id, startTime, endTime and duration, shows the truncated result on success and the error payload on failure, and refreshes on the same 3000 ms poll cadence as the rest of the page. Closes #661.

## [0.51.0] - 2026-12-02

### Added

- **Storage console download.** The Cloud Storage page has a Download button next to the preview that saves the full object body untruncated — the preview caps at 8 KiB, the download streams the whole thing from GET /console/api/storage/download with the stored Content-Type and a Content-Disposition attachment header. Closes #652.

## [0.50.0] - 2026-12-02

### Added

- **BigQuery console row counts.** The BigQuery page lists the row count of each table next to its field count, so you can see how full a table is without running a query. Closes #619.

### Changed

- **golangci: scoped gosec exclusion for cloudsql sslcerts.go.** The
  sslCerts surface derives `sha1Fingerprint` as the sha1 hex of the cert
  PEM, the X.509 fingerprint the real sqladmin API exposes. sha1
  identifies the synthetic certificate; it is not a security primitive.
  Part of #623. Closes #649.

## [0.49.0] - 2026-12-02

### Added

- **Cloud Tasks console create time and delete.** The Cloud Tasks console page now shows each task's create time as an extra column in the task table, and offers a per-row delete button that removes the task through a new console delete endpoint, shows an inline outcome message, and refreshes the list. Closes #633.

## [0.48.0] - 2026-12-02

### Added

- **Firestore console delete.** The Firestore console page now offers a Delete document action for the selected document — a Delete button in the detail column, backed by the new `DELETE /console/api/firestore/document` endpoint, which removes the document, shows an inline outcome message, and refreshes the document list. Closes #611.

## [0.47.0] - 2026-12-02

### Added

- **Cloud Storage console delete.** The Cloud Storage console page gains a Delete action for the selected object — a Delete button in the preview pane, backed by the new `DELETE /console/api/storage/object` endpoint, which removes the object and refreshes the list. Closes #603.

## [0.46.0] - 2026-12-02

### Added

- **Spanner database admin surface.** `DatabaseAdmin` now serves ListDatabases, ListDatabaseRoles, UpdateDatabase (drop protection), backups (CreateBackup, GetBackup, ListBackups, UpdateBackup, DeleteBackup, CopyBackup), RestoreDatabase, and ListDatabaseOperations/ListBackupOperations. Databases pin their create_time at creation, and a restored database is readable through the normal data path. Closes #507.

- **Cloud Run and Cloud Functions full-resource detail.** The Cloud Run and Cloud Functions pages now show the stored resources — command argv, env vars and labels — in a detail panel under the table, and the console list endpoint carries the same fields. Closes #588.

- **Console Pub/Sub attributes and ack deadline.** The Pub/Sub page renders
  each message's attributes next to the message data and shows the
  subscription's ack deadline next to its name. Closes #595.

## [0.45.0] - 2026-12-02

### Added

- **Firestore aggregation, collection-id and partition queries.** gRPC Firestore now serves RunAggregationQuery (count, sum and avg), ListCollectionIds and PartitionQuery, and RunQuery supports collection-group (all_descendants) reads plus startAt/endAt cursor filters. The real Go, Python and TypeScript SDKs' aggregation, collections-listing and partitioned-query reads now work against the emulator. Closes #301.

- **Spanner backup schedules and database IAM.** `DatabaseAdmin` now serves
  backup schedule CRUD (CreateBackupSchedule, GetBackupSchedule,
  ListBackupSchedules, UpdateBackupSchedule, DeleteBackupSchedule — full
  backup spec only, retention duration 6h..366d) and the database IAM RPCs
  (GetIamPolicy, SetIamPolicy, TestIamPermissions). Policies are stored in
  the shared `iam/policies` namespace and are deleted when the database is
  dropped. Closes #583. Closes #540.

## [0.44.0] - 2026-12-02

### Added

- **Cloud SQL console page databases and backup runs.** The Cloud SQL console page now shows the selected instance's databases and backup runs, read through the new console endpoints, with an empty state when an instance has none. Closes #582.

## [0.43.0] - 2026-12-02

### Added

The monitoring service now serves more of the monitoring v3 REST surface beyond time series, all on `/v3/projects/{p}`. Metric descriptors are now create/get/list/delete with duplicate-409 handling, with monitored resource descriptors and notification channel descriptors alongside them. Alert policies are created, read, listed, patched (with updateMask) and deleted, alerts are read-only (list and get), and notification channels can be created, read, listed, patched and deleted, including force-deleting a channel still referenced by an alert policy. Closes #508.

## [0.42.0] - 2026-12-02

### Added

- **KMS console page shows cryptoKey versions.** The KMS page at `/console/kms` now renders the versions of the selected crypto key: number, state, algorithm, protection level, createTime, generateTime and destroyTime (when set), through a new `/console/api/kms/versions` endpoint. Closes #516.

- **Scheduler console: Run now.** The scheduler page in the web console shows a per-job "Run now" button that fires the job immediately through `POST /console/api/scheduler/run?name=<job>`, and shows the fired outcome inline. Unknown jobs return a 404 and jobs with no HTTP target return a 400, both with GCP-style error bodies. Closes #544.

## [0.41.0] - 2026-12-02

### Added

- **Workflows SDK test suites.** The Python and TypeScript suites now cover the executions surface of the workflows emulator: deploy through the official WorkflowsClient, then create, poll, cancel and fetch executions — the TypeScript suite through the ExecutionsClient, the Python suite through the REST discovery client because the Python ExecutionsClient ships gRPC transports only — all with anonymous credentials and an api_endpoint override. The Python suite drives the argument-driven workflow end to end — happy path with main.params, an http.get, a for over range and a switch on the response code, the failure path with error.payload naming the unsupported construct, the cancel path which asserts CANCELLED with error.payload tags `["Cancelled"]`, and the unknown-execution 404. The TypeScript suite adds list and get views (BASIC default vs FULL) with the pageSize caps (BASIC 1000, FULL 100, default 100). Closes #394.

### Changed

- Accept three ADRs whose implementations are merged: README test counts in the release cut (#542), the free-memory job guard (#543), and the PAUSE file (#560). Closes #561.

## [0.40.0] - 2026-12-01

### Added

- **Bigtable ReadModifyWriteRow and PingAndWarm.** The emulator now serves ReadModifyWriteRow on `google.bigtable.v2.Bigtable`: increment and append rules apply to the latest cell of the target column, in order, with the row written atomically and a failed rule persisting nothing (unknown table returns NotFound; increment on a non-8-byte cell returns InvalidArgument). PingAndWarm also answers the connection-priming connect. Covered by the Go, Python and TypeScript SDK acceptance tests: `TestBigtableReadModifyWrite` in `tests/go/bigtable_test.go`, `tests/python/test_bigtable_rmw.py` and `tests/typescript/bigtable_rmw.spec.ts`. Closes #509.

## [0.39.1] - 2026-12-01

### Changed

- **Firestore lint exclusion.** revive no longer flags findings that name the wire-RPC spelling `ListCollectionIds` under `internal/services/firestore/`. The generated Firestore pb interface fixes that spelling, so interface satisfaction and the naming rule conflict. The exclusion matches only findings that name the generated spelling, so other var-naming violations in the package stay reported. Closes #370.

## [0.39.0] - 2026-12-01

### Added

- **Workflows executions.** The emulator now runs workflow executions:
  it evaluates the workflow source (assign, switch, for, call:
  http.get/post/call, return) against the argument and serves
  create/get/list/cancel on workflowexecutions.googleapis.com/v1.
  Executions run to SUCCEEDED/FAILED/CANCELLED with error payloads,
  BASIC/FULL views, and a delete cascade that cancels and removes a
  workflow's records when the workflow is deleted.

- **Northwind Analytics scenario test.** A nightly analytics pipeline for
  the fictional company "Northwind Analytics": a Cloud Scheduler job
  triggers a small local handler, which queues one Cloud Tasks task per CSV
  file in a Cloud Storage bucket. Each task loads its CSV rows into a
  BigQuery table and the test checks the aggregate query result and the
  Cloud Logging entries, all driven by real Python SDK clients in the
  Python suite. Closes #402.

- **Factory pause.** Create `~/.factory/PAUSE` to stop new factory work while running jobs finish. Delete the file to resume. The orchestrator keeps running, so no restart is needed.

### Changed

- **Policy ratchet exceptions.** `scripts/ci/policy.sh` now reads `scripts/ci/policy-exceptions.txt` from the PR. Every line in the file is validated at the start of the run: empty lines are ignored, a missing file is zero entries, and each malformed, unknown or duplicated entry fails the run with one `policy: FAIL` line. A clean entry exempts a review-adjudicated ratchet growth, and the script reports `policy: exception: <name> <before> -> <now> (<reference>)` instead of a failure. Ratchets only; hard policy failures never qualify. Closes #472.

- **Factory: no new jobs when free memory is low.** The orchestrator starts no new job or team while free memory is under `FACTORY_MIN_FREE_MEM` percent (default 20).

- **Factory: the release cut refreshes the README test counts.** The janitor no longer opens a PR for each change in the counts.

## [0.38.1] - 2026-12-01

### Added

The Python and TypeScript SDK-backed tests for kms crypto key versions landed.
Python uses google-cloud-kms and TypeScript uses @google-cloud/kms 6.3.0. The
tests cover create/list/get/patch state/destroy/restore plus asymmetricSign,
asymmetricDecrypt, getPublicKey, macSign and macVerify. Closes #289.

### Changed

- Refresh README test counts: 257 Go, 109 Python, 94 TypeScript, 460 total. Closes #519.

## [0.38.0] - 2026-12-01

### Added

- **HelpHive support-bot scenario test.** One test drives the HelpHive
  end-to-end flow against the emulator. The ticket is stored in Firestore
  with the real Go SDK. A Gemini fixture model (gemini-2.0-flash) is
  driven through the real genai SDK: generateContent returns the fixed
  reply after one injected 429 and a retry, streamGenerateContent returns
  chunked replies, and countTokens returns the fixture token count. One
  structured log entry is then written and read back through the official
  high-level logging client. The emulator now serves the logging v2 gRPC
  surface (`WriteLogEntries`, `ListLogEntries`), so real
  `cloud.google.com/go/logging` clients work for log write and read-back.
  Closes #404.

- **Console storage metadata.** The storage console page now shows per-object content type, size, updated time and MD5 next to the body and the text/hex mode, and per-bucket location and created time. The preview endpoint returns the same metadata. Closes #433.

### Changed

- **Test-count refresh script.** scripts/test-counts.sh measures the Go, Python and TypeScript suites (Go via `go test -list '.*' ./...`, Python via pytest collect-only, TypeScript via vitest list), excludes acceptance fixtures (zz_holdout_* / test_zz_holdout_*), and rewrites the five test-count lines in README.md atomically. It exits without touching the README when a tool is missing, a measurement fails or returns empty output, or a README anchor is missing or unmatched. This PR lands the refreshed README in the same PR, so main shows the real counts at merge time. Closes #453.

## [0.37.0] - 2026-12-01

### Added

- **KMS MAC sign and verify.** The kms service serves macSign and macVerify
  on crypto key versions, with HMAC_SHA256, HMAC_SHA384, HMAC_SHA512,
  HMAC_SHA224 and HMAC_SHA1 versions that hold a generated HMAC secret.
  HMAC_SHA224 tags use the SHA-224 hash and are 28 bytes, matching the real
  API. Closes #428.

- **Monitoring page Last Value column.** The console monitoring page (/console/monitoring) now shows a "Last Value" column with the most recent point's value for each time series. Closes #448.

### Changed

- Refresh README test counts: 252 Go, 105 Python, 89 TypeScript, 446 total. Closes #494.
- Accept the `bigtable: cluster-less backup storage` ADR: its implementation (table admin with backups and restore) merged in #390.

## [0.36.0] - 2026-12-01

### Added

- **Bigtable table admin surface.** ModifyColumnFamilies creates, updates and deletes column families. UpdateTable sets deletion protection, change stream config and row key schema through the update mask. GenerateConsistencyToken and CheckConsistency support replication consistency checks. The backup surface — CreateBackup, GetBackup, ListBackups, UpdateBackup, DeleteBackup, CopyBackup and RestoreTable — creates and restores backups with backup metadata. GetIamPolicy, SetIamPolicy and TestIamPermissions round-trip policies on tables and backups; deleting a table or backup deletes its policy. Closes #302.

- **CI recipe job.** A new ci-recipe workflow runs the README CI recipe
  on ubuntu and macOS against the commit under test: it installs gcp-local
  from the checkout, starts the emulator with the recipe's commands, and
  runs the tests/ci-recipe scenario tests with the recipe's env vars.
  Closes #405.

- **Workflow expression engine.** The expression dialect for workflow
  steps now evaluates to real runtime values: `${...}` interpolation
  inside strings with typed exact-interpolation (a string that is
  exactly `${...}` keeps the value's type, while surrounding text
  makes it a string template), arithmetic (`+ - * / %`) and comparison
  operators (`== != < <= > >=`), boolean logic (`and`/`or`/`not` and
  `&&`/`||`/`!`), typed literals (numbers, quoted strings,
  `true`/`false`/`null`, lists, maps), access on variables and nested
  dicts and lists (`var`, `dict.key`, `dict["key"]`, `list[i]`),
  `range(a, b)`, and `main` resolved from the environment (the parsed
  argument; binding to it lands with the executions interpreter).

### Changed

- Refresh README test counts: 233 Go, 76 Python, 64 TypeScript, 373 total. Closes #488.

## [0.35.0] - 2026-12-01

### Added

- **Tasklytics TypeScript scenario.** New TypeScript scenario test for the
  fictional product "Tasklytics", a small SaaS backend. Its Cloud Run signup
  handler reads a JWT signing secret from Secret Manager, writes the user to
  Firestore and queues a welcome-email task in Cloud Tasks. The test runs in
  the normal TypeScript vitest suite. Closes #403.

## [0.34.0] - 2026-12-01

### Added

- **CI recipe module.** A new standalone Go module tests/ci-recipe with one
  scenario test per service env var in the README CI recipe (Storage, Pub/Sub,
  Firestore), driving the Bluepeak Robotics order dispatch app with the real
  SDK clients and no mocks.

### Changed

- Refresh README test counts: 233 Go, 76 Python, 63 TypeScript, 372 total. Closes #464.

## [0.33.2] - 2026-12-01

### Fixed

- **Test harness readiness window.** The Go test harness now waits up to
  30s for the emulator to report ready, up from 10s. `TestDashboardStateAPI`
  flaked once under `-race -shuffle=on` load because the emulator missed
  the old window; it passed standalone and on rerun. The poll interval
  stays at 50ms, so the normal path is unchanged.

## [0.33.1] - 2026-12-01

### Changed

- **Docs refreshed by the janitor.** README test counts match the suites
  again (232 Go, 76 Python, 63 TypeScript, 371 total — #440 added one Go
  test after the #436 refresh). Closes #449.

## [0.33.0] - 2026-12-01

### Added

- **Acme Books order-flow scenario test.** The tests now include an
  end-to-end scenario for a fictional online bookstore. It drives the
  emulator through the real Go SDKs for Secret Manager, Storage,
  Pub/Sub, KMS and Firestore. Closes #401.

### Fixed

- **Merged PRs unblock parked issues.** The blocked-issue pass removed the
  `factory:blocked` label only when the dependency named by the last
  `<!-- factory:blocked-by #N -->` comment had state CLOSED, so an issue
  parked on a pull request stayed blocked forever after that PR merged
  (#289 on #290). It now also unblocks on MERGED, and the orchestrator
  gains a `--selftest` mode that stubs `gh` and proves each case.
  Closes #368.

## [0.32.0] - 2026-12-01

### Added

- **Service Usage console page.** A `/console/serviceusage` page with the
  19-service catalog, a status pill per row and one-click enable/disable,
  backed by the three console endpoints (list, enable, disable). The
  console reads and writes the same store records as the REST surface, so
  the console and `/v1/projects/*/services` agree on the stored state.
  Closes #398.

### Changed

- **Docs refreshed by the janitor.** README test counts match the suites
  again (231 Go, 76 Python, 63 TypeScript, 370 total — #395 and #426 each
  added one Go test after the #416 refresh). Closes #435.

## [0.31.2] - 2026-11-30

### Changed

- **Docs refreshed by the janitor.** README test counts match the suites
  again (229 Go, 76 Python, 63 TypeScript, 368 total — the #352 counts
  went stale within hours), and four ADRs move from proposed to accepted
  now that their implementations are merged (gemini fixture engine,
  opencode-pty daemon stop, test binary cleanup, resident time limit).
  Closes #412.

## [0.31.1] - 2026-11-30

### Fixed

- **Console overview: disabled services render as plain text.** Disabled
  services in the console overview Services table now render their name as
  plain text instead of a link to a 404 page; enabled services keep their links.

## [0.31.0] - 2026-11-30

### Added

- **Workflows console page.** The console now renders a Workflows page: every workflow lists with state, revisionId, description and callLogLevel, the detail pane shows the full sourceContents, and one-click delete removes a workflow. Console APIs back the page at `/console/api/workflows/workflows` (list) and `/console/api/workflows/workflow` (detail and delete). Closes #371.

### Fixed

- **Factory: a new resident is not closed at start.** The orchestrator
  sent "RUN PASS" in the same tick that opened a new janitor or scout tab.
  At that time the agent did not run yet, so the orchestrator took the tab
  as exited and closed it, and it opened a new tab every tick. Now the
  orchestrator sends the first pass one tick later.

## [0.30.0] - 2026-11-30

### Added

- **Cloud Build console page.** The console gains a Cloud Build page with a live builds table (id, status, createTime, startTime, finishTime and timeout). A 3 s poll shows builds move QUEUED → WORKING → SUCCESS, and a one-click cancel button moves a non-terminal build to CANCELLED. The page serves two endpoints: GET /console/api/cloudbuild/builds and POST /console/api/cloudbuild/builds/<id>/cancel. Closes #358.

## [0.29.0] - 2026-11-30

### Added

- **Gemini API emulator (generativelanguage).** gcp-local now serves the
  Gemini API on the real root paths `/v1beta/models/*` (plus `v1` and
  `v1alpha`): `generateContent`, `streamGenerateContent` as SSE,
  `countTokens`, and models list/get. Replies come from a config-driven
  fixture engine under `services.gemini` — per-model fixture replies,
  configurable streamed chunk counts, simulated latency, and deterministic
  token counts, with no inference and no `state.Store` persistence. Error
  injection knobs (`failFirst`) make the first N calls per model fail with
  a Gemini-shaped error body; 429 responses carry a `google.rpc.RetryInfo`
  detail with a configured `retryDelay`, so client retry and backoff paths
  are testable offline. Auth accepts any API key (`x-goog-api-key` header
  or `?key=`). A console card shows the service status at
  `/console/api/gemini/status`. No function calling, embeddings, files API,
  or model tuning. Closes #38.

### Fixed

- **Factory: close a stuck resident.** When the janitor or the scout works
  on one pass for `FACTORY_RESIDENT_MAX_MIN` minutes (default 90), the
  orchestrator closes it and starts a new one. Before this change a model
  outage kept the janitor busy for hours, and no cleanup ran.

- **TypeScript test harness: delete the built binary.** The vitest global
  teardown now deletes the gcp-local binary that the setup builds (about
  43 MB per run). The factory sweep of old test binaries now also matches
  the folder names that Node.js makes.

## [0.28.0] - 2026-11-30

### Added

- **Pub/Sub console counts.** The Pub/Sub console page now shows a per-subscription counts line (`N queued · M inflight`) under each subscription in the list, refreshed on the existing poll, sourced from the same in-memory queue the peek view reads. The new `GET /console/api/pubsub/counts?topic=<full topic name>` endpoint returns the queued and in-flight counts per subscription. Closes #323.

### Changed

- **Docs refreshed by the janitor.** README test counts match the suites
  again (192 Go, 55 Python, 57 TypeScript, 304 total — the #283 counts
  were already stale), and AGENTS.md gains the missing `cloudbuild/` and
  `workflows/` entries in the services layout. Closes #352.

## [0.27.0] - 2026-11-30

### Added

- **KMS crypto key versions.** The kms service serves the CryptoKeyVersion
  surface: create, list, get, patch (state only), destroy and restore, plus
  asymmetricSign, asymmetricDecrypt and getPublicKey on versions. EC
  (P-256/P-384), RSA (PKCS1 sign, OAEP decrypt) and Ed25519 versions carry
  real key material generated with the Go standard library, so signatures
  verify and decryption round-trips with the real client libraries. Requests
  accept enum fields as names or proto numbers, and crc32c integrity fields
  use decimal int64 strings, matching the real API. Closes #224.

## [0.26.3] - 2026-11-30

### Fixed

- **Factory: stop a leaking opencode-pty daemon.** The orchestrator now
  stops an idle `opencode-pty` daemon that holds more than
  `FACTORY_PTY_PIPES` (default 1000) open pipes. The daemon leaks the pipes
  of finished shells and used more than 1 GB after one day.

- **Test harness: delete the built binaries.** The Go integration tests now
  delete the gcp-local and echofn binaries that they build when the run ends.
  The factory orchestrator also deletes the binaries of killed test runs
  after 3 hours. Before this change each run left about 130 MB in the temp
  folder, and the leftovers filled the disk.

## [0.26.2] - 2026-11-30

### Changed

- **A friendlier README for first-time visitors.** The README fixes the
  stale install download URL, and adds a Quickstart section, a table of
  contents and a requirements line. The fake credentials file now carries a
  real RSA key and a token URI that points at the emulator's own `/token`
  endpoint, so SDK clients authenticate without contacting Google. Closes #55.

### Fixed

- **Factory stops a job that always runs too long.** The second time-limit stop for the same issue and role now counts as a failed attempt. Before, a time-limit stop never counted, so a job that always ran past 150 minutes kept its slot for ever. Set the number of stops with `FACTORY_LIMIT_STOPS`.

## [0.26.1] - 2026-11-30

### Changed

- **Diff-size cap counts non-test lines.** The 1500-line diff cap in
  `scripts/ci/policy.sh` now excludes `tests/**` the way lockfiles are
  excluded, so a large feature whose non-test code fits the cap can land
  with its Go tests in one PR. The service-needs-tests rule still fails a
  PR that changes `internal/services/` without a test change. Closes #317.

## [0.26.0] - 2026-11-30

### Added

- **iamcredentials signBlob and signJwt.** iam v1 and iamcredentials v1 now serve service account signBlob and signJwt, returning a signed blob or signed JWT alongside the `gcp-local-key-1` key id. Closes #300.

## [0.25.0] - 2026-11-30

### Added

- **IAM Credentials console page.** The console gains an IAM Credentials page with two action forms: Issue Access Token and Issue ID Token. The access-token form returns the token and expiry time from the same sign path as the generateAccessToken REST endpoint. The ID-token form returns the token and its decoded claims, matching the generateIdToken REST endpoint. Both forms use the emulator's RS256-signed metadata service and static tokens. Closes #293.

### Fixed

- **Cloud Build test coverage restored.** The tests lost in the old
  branch are back: cancel flows, create validation, regional and legacy
  isolation, list sorting and pagination, trigger duplicate and error
  handling, regional trigger isolation, restart persistence, and raw
  error and operation wire shapes. Closes #270.

## [0.24.1] - 2026-11-30

### Changed

- **Docs refreshed by the janitor.** README test counts match the suites
  now (173 Go, 48 Python, 51 TypeScript, 272 total), and AGENTS.md notes
  the sqladmin v1beta4 surface on the cloudsql line. Closes #281.

## [0.24.0] - 2026-11-30

### Added

- **Metadata console page.** The console now has a Metadata page at
  `/console/metadata` showing the project id, numeric project id,
  service account email, aliases and scopes, a JWKS card for the
  published RS256 key, and access-token and ID-token actions. Closes #260.

- **Cloud Build emulator.** `cloudbuild.googleapis.com` v1 builds CRUD and
  build triggers over REST, on global and regional paths, with a timed
  `QUEUED -> WORKING -> SUCCESS` lifecycle and longrunning operation views
  over builds. Builds never run containers. Closes #67.

## [0.23.1] - 2026-11-30

### Fixed

- **Factory fix teams use the open PR.** A fix team took the last PR that GitHub links to the issue, also when that PR was merged and only mentioned the issue. Team f38 started on the merged branch `feat/factory-speed`. The team now takes the last open PR, the same rule as the release script.

## [0.23.0] - 2026-11-29

### Added

- **`gcp-local start --no-daemon --exit-with-parent`.** The emulator stops when the process that started it exits, also after `kill -9`. The Go, Python and TypeScript test harnesses use the flag, so a stopped test run no longer leaves emulators behind. Before this change, factory agents left about 12 emulators every 5 minutes.

## [0.22.0] - 2026-11-29

### Added

- **Workflows API emulator.** The emulator now serves the Workflows
  `v1` REST surface: workflow definitions CRUD per location, with every
  mutating call returning an immediately-done Operation that
  `operations.get` retrieves. Executions and the interpreter land in a
  follow-up.

- **Bigtable console page.** The web console now has a real Bigtable inspection page with tables, column families, and rows, replacing the stub card. Closes #70.

## [0.21.0] - 2026-11-29

### Added

- **GCS HMAC keys.** The emulator now serves the GCS HMAC key surface:
  create, list, get, update and delete under
  `/storage/v1/projects/{project}/hmacKeys`, plus the project service
  account endpoint. S3-interop tools and the real Go, Python and
  TypeScript storage SDKs can create and rotate HMAC keys against
  gcp-local. Closes #225.

### Fixed

- **Factory closes a stuck team.** When a team gets 3 idle nudges with no new commit, the orchestrator closes the team and drops its claim, so the build slot is free for a new team. Set the limit with `FACTORY_TEAM_NUDGES`.

- **Factory survives a GitHub outage.** The orchestrator runs each tick in a subshell, and a failed label count counts as 0. A GitHub 504 on 2026-11-29 gave an empty count, the arithmetic failed, and the orchestrator stopped for 7 hours.

## [0.20.3] - 2026-11-29

### Fixed

- **GCS error reasons.** GCS error responses now carry the `errors` array with `reason`, `domain` and `message` (400 `invalid`, 404 `notFound`, 409 `duplicate`, 405 `httpMethodNotAllowed`, 500 `internalError`), so SDKs and harnesses that read the reason see it. Closes #161.

## [0.20.2] - 2026-11-29

### Changed

- **Docs refreshed by the janitor.** README test counts match the suites
  now (173 Go, 29 Python, 25 TypeScript, 227 total), and the CloudSQL row
  documents the sqladmin v1beta4 surface. Closes #259 and #263.

## [0.20.1] - 2026-11-29

### Added

- **sqladmin test suites.** Python and TypeScript integration suites cover the
  sqladmin databases, backupRuns, flags and operations surface of the cloudsql
  service, beside the existing Go suite. Part of #134.

## [0.20.0] - 2026-11-29

### Added

- **Cloud SQL Admin API.** The cloudsql service serves the sqladmin v1beta4
  REST surface: databases CRUD, backupRuns (newest first, paginated), a static
  flags table filtered by databaseVersion, and operations.get that reports
  DONE immediately for polling. Closes #134.

## [0.19.0] - 2026-11-29

### Added

- **Spanner console page.** The /console/spanner page now lists real
  databases with table and DDL statement counts, tables with row counts,
  the recorded DDL statements in order, and live sessions. New
  /console/api/spanner/ JSON endpoints serve the same data for the page.
  Closes #213.

### Fixed

- **Coverage ratchet re-measures a failing drop.** When a package fails
  the coverage comparison, `scripts/ci/coverage.sh` now re-measures head
  and base once and fails only when the drop reproduces on the second
  measurement, so a one-run coverage loss no longer fails CI.
  Closes #106.

## [0.18.2] - 2026-11-29

### Changed

- **Docs refreshed by the janitor.** README test counts match the suites
  now (155 Go, 29 Python, 25 TypeScript, 209 total). Closes #231.

## [0.18.1] - 2026-11-28

### Changed

- **Factory second PRs and resident passes.** A team that needs a second
  PR files an issue for it and parks its own issue with `factory:blocked`
  until that issue closes. The orchestrator sends `RUN PASS` again when a
  resident does not start its pass.

## [0.18.0] - 2026-11-28

### Added

- **CVE dependency scan in CI.** CI now scans the dependencies for CVEs
  on every push and pull request to main, and on a weekly schedule
  (Monday 06:00 UTC). The scan uses govulncheck for Go, pnpm audit for
  the TypeScript dependencies, and pip-audit for Python. A high or
  critical finding fails CI. Closes #45.

### Fixed

- **Secret Manager.** REST error bodies now carry the `status` field (for example `NOT_FOUND` on a missing secret), matching the real API. Closes #162.

### Security

- **Dependency CVE remediation.** Bump the Go module (otel v1.47.0 family,
  x/net v0.62.0, x/text v0.44.0, x/crypto v0.58.0, x/sync v0.25.0,
  x/sys v0.49.0, klauspost/compress v1.20.5, grpc v1.83.2, protobuf v1.36.12),
  the tests/go module (grpc v1.83.2, x/net v0.62.0, x/text v0.44.0) and the
  tests/typescript dependencies (vitest v4.1.x, mysql2 v3.23.1) to versions
  that clear the govulncheck and pnpm audit findings reported by the CVE scan.
  The Go directive moves to 1.26.0; CI must pin Go >= 1.26.

## [0.17.2] - 2026-11-28

### Fixed

- **Factory residents restart after they exit.** When the janitor or the
  scout agent exits to the shell, the orchestrator closes its tab and starts
  a new one. Before, it waited for the dead pane on every tick.

## [0.17.1] - 2026-11-28

### Changed

- BigQuery table resources now carry `tableReference` (plus `id`, `type` and epoch-millisecond timestamps), so real SDK clients can create and fetch tables. Query jobs now run for real: `jobs.query` and `jobs.insert` return a `jobReference`, and `jobs.get` plus `jobs.getQueryResults` serve the cached job and rows. Part of #62.

- Split `internal/services/bigtable/bigtable.go` by area: service wiring moves to `service.go`, the data plane to `data.go`, and table admin to `admin.go`. Wire shapes, error bodies and behaviour are unchanged. Part of #62.

### Fixed

- **Emulator error responses match the real APIs where accept scenarios caught divergences.** BigQuery dataset responses now include the `datasetReference` wrapper, so the Python SDK no longer raises `KeyError` after `create_dataset`. Publishing to a missing Pub/Sub topic names the topic in the NOT_FOUND message. Storage missing-object 404s now carry the GCS-style `errors` array with `reason: "notFound"` and an `X-Goog-Gcs-Base-Ts` header. Resumable uploads with an unknown total size finalise when the client sends the empty `bytes */N` request, instead of looping until the SDK raises `ValueError: Stream is already exhausted.`

## [0.17.0] - 2026-11-28

### Added

- **Terraform acceptance harness.** `tests/terraform/run.sh` runs the
  hashicorp/google provider (pinned = 8.10.0) against a fresh gcp-local
  emulator and applies the storage bucket, pubsub topic, pubsub push
  subscription and secret manager secret resources. The harness asserts
  each resource through the real Google SDKs, destroys cleanly, and
  reports the Cloud Run v1 gap (issue #94) without failing the run.
  See docs/terraform.md.

### Fixed

- **Pub/Sub: gRPC `GetSubscription` returns `pushConfig`.** A push
  subscription created over REST kept its push endpoint only in the REST
  body. The gRPC response dropped it, so SDK clients that read
  subscription metadata over gRPC saw a subscription without a push
  config. Closes #163.

## [0.16.0] - 2026-11-28

### Added

- **Cloud Run v1 admin surface.** Services CRUD (create, list, get,
  replace, delete) now works on both the regional
  `/v1/projects/{p}/locations/{l}/services` paths and the namespaced
  `/v1/apis/serving.knative.dev/v1/namespaces/{p}/services` prefix that
  the pinned Terraform provider calls, plus `/v1` operations get and
  list endpoints. Service responses match the real
  serving.knative.dev/v1 API: `metadata.generation`, Ready conditions,
  `status.url`, and a verbatim spec echo. Mutations return the real
  shapes (`Service`, `Service`, empty `Status`), never an operation
  envelope. Closes #94.

## [0.15.0] - 2026-11-28

### Added

- **IAM Admin page in the console.** A new Service Accounts page at
  `/console/iamadmin` lists the emulator's service accounts with their
  display names and unique IDs, and shows each account's keys with
  algorithm, type and validity window. You can create and delete
  service accounts, mint and delete keys, and download the fake
  credentials file for a key straight from the browser. Closes #84.

## [0.14.4] - 2026-11-28

### Changed

- **Factory time limits and build queue.** Review and accept jobs get 150
  minutes. A job that reaches its time limit while it still works no longer
  counts as a failed attempt. The orchestrator starts no spec or plan job
  while 8 or more issues wait in build or fix. A team start keeps a local
  branch with commits that the last team did not push.

## [0.14.3] - 2026-11-28

### Changed

- **Docs refreshed by the janitor.** README test counts match the suites
  now (141 Go, 28 Python, 24 TypeScript, 193 total), and the AGENTS.md
  layout lists the `serviceusage` service package. Closes #179.

## [0.14.2] - 2026-11-28

### Changed

- Split the remaining `internal/services/bigquery/bigquery.go` by area: table endpoints move to `tables.go` and query processing to `query.go`; `bigquery.go` is deleted. Wire shapes, error bodies and behaviour are unchanged. Part of #62.

- Split the remaining `internal/services/pubsub/pubsub.go` by area: subscription and pull endpoints move to `subscriber.go`, push delivery to `push.go`; `pubsub.go` is deleted. Wire shapes, error bodies and behaviour are unchanged. Part of #62.

- Split `internal/services/pubsub/pubsub.go` by area: wire types move to `types.go`, service wiring to `service.go`, topic and publish endpoints to `publisher.go`. Wire shapes, error bodies and behaviour are unchanged. Part of #62.

- **Storage internals regrouped.** No behaviour change. The upload and
  resumable-session code moved from `objects.go` into `upload.go` and
  `resumable.go` to keep every file in the package under the size limit.

## [0.14.1] - 2026-11-28

### Changed

- Split `internal/services/bigquery/bigquery.go` by area: wire types move to `types.go`, service wiring to `service.go`, dataset endpoints to `datasets.go`. Wire shapes, error bodies and behaviour are unchanged. Part of #62.

## [0.14.0] - 2026-11-28

### Added

- **Service Usage API emulator.** The emulator now serves the Service Usage API
  at `/v1/projects/{project}/services`: list with `filter=state:ENABLED|DISABLED`
  plus `pageSize` and `pageToken`, get, and `:enable` / `:disable` verbs that
  return completed long-running operations. `services:batchEnable` enables up
  to 20 services in one call. A static catalog covers the 19 emulated services,
  and per-project enable/disable state persists through the shared state store.
  Closes #40.

## [0.13.5] - 2026-11-28

### Changed

- Widened the gosec exclusion paths that pinned `pubsub.go` and `bigquery.go` to their whole packages, so the #62 file splits keep the same exclusions.

## [0.13.4] - 2026-11-27

### Changed

- **Gate slots.** `scripts/ci/gate.sh` runs at most 2 at the same time
  on one machine (`GATE_SLOTS`). Other runs wait for a free slot. Each
  run can use 1 to 2 GB, and parallel factory agents ran out of memory.

- **Idle team nudge and more teams.** When every agent of a build or fix
  team is idle for 10 minutes (`FACTORY_TEAM_IDLE`), the orchestrator
  tells the boss to check the worker reports, send missed tasks again,
  or push and open the PR. Up to 6 teams run at the same time (was 2).

### Removed

- **FizzBee verify stage.** The factory no longer runs a FizzBee model
  check between spec and plan, because FizzBee used too much memory.
  The spec role now advances an issue to `stage:plan`.

### Fixed

- **Orphan test emulators.** When the factory stops an agent job, the
  test emulators of that job kept running. 248 of them used memory on
  the factory Mac. The orchestrator now stops test emulators and
  `echofn` fixtures that have no parent process on each tick.

## [0.13.3] - 2026-11-27

### Changed

- **Factory: faster and even agent use.** `FACTORY_AGENTS` entries can name a model (`pi:yld/glm-5.3-flash`), so jobs rotate harness and model pairs. Job slots go to the latest stage first. herdr jobs that make progress renew their claim, so a slow agent no longer fails at the 60-minute lease.

### Fixed

- **Release cut after a closed release PR.** The release manager now
  resets the local `release/vX.Y.Z` branch and force-pushes it. Before,
  a cut stopped with "a branch named 'release/v0.13.3' already exists"
  after the release manager closed a broken release PR, so no release
  shipped.

- **Factory teams get their task.** The orchestrator sends the task to a team boss only after the boss finishes its first turn. Before, a boss that was still busy missed the task notice and waited. The default boss is now pi, because herdr-shepherd 0.5 cannot set the opencode model.

## [0.13.2] - 2026-11-27

### Added

- **Factory console initiative.** A new `console` agent files one console UI issue every hour while fewer than 2 console issues are open. The owner sets its priorities in the open issue with the labels `initiative` and `console`.

## [0.13.1] - 2026-11-27

### Changed

- **Docs refreshed by the janitor.** README test counts match the suites
  now (133 Go, 25 Python, 22 TypeScript, 180 total), AGENTS.md lists the
  metadata, iamcredentials and iamadmin service packages, and the Spanner
  SQLite-per-database ADR is accepted now that PR #48 is merged.
  Closes #61.

### Fixed

- **Factory herdr runner: stage jobs start work again.** pi tabs start with `--approve`, so pi does not wait at a folder trust question. opencode tabs create their session with `opencode run -m <model>` and then open the TUI on it, because the opencode v2 TUI ignores the configured model and picked a model with no valid credentials.

## [0.13.0] - 2026-11-27

### Changed

- **Visible factory agents in herdr.** `FACTORY_RUNNER=herdr` runs every
  stage job as an interactive agent in its own tab of a herdr workspace
  named `factory`, and runs the janitor and the scout as resident agents
  that stay open. The owner can read and chat with every agent. Tabs
  close when their job advances the issue; the watchdog stops a job whose
  screen does not change for 20 minutes. The factory pins the opencode
  model through `~/.factory/opencode.json`. The default runner stays
  `headless`.

## [0.12.2] - 2026-11-26

### Changed

- **The janitor runs every hour.** It ran every 6 hours, so a flagged
  issue or a broken label could block the pipeline for that long. Set
  `FACTORY_JANITOR_EVERY` (seconds) to change it.

### Fixed

- **Factory watchdog for hung agents.** An agent whose model request got
  no answer hung forever and kept its job slot, so the factory stopped
  starting work. The orchestrator now stops an agent after 20 minutes
  with no log output or 90 minutes in total, and the stage restarts on
  the next tick. pi jobs stream JSON events so that progress shows in
  the log.

## [0.12.1] - 2026-11-26

### Changed

- **CI guardrails for autonomous agents.** CI now runs golangci-lint,
  a stricter golangci-lint config for changed lines only (copied code,
  long or complex functions, TODOs), ast-grep rules for repo-specific
  mistakes, a policy check that the PR cannot edit (file size, changelog
  fragments, ADR for new dependencies, tests for service changes, no new
  `//nolint` or skipped tests, guardrails apart from code, diff size),
  and a per-package coverage ratchet against `main`. Go tests run with
  `-shuffle=on`. `scripts/ci/gate.sh` runs the same checks locally, and
  `tests/go/apicoverage` reports which real API methods the emulator
  serves.

- **Autonomous agent factory.** Agent instructions moved from `CLAUDE.md`
  to `AGENTS.md`, so pi, opencode, Codex and Claude Code read the same
  file. A `factory` skill in `.agents/skills/` and the scripts in
  `scripts/factory/` run the full issue lifecycle with no human gate:
  spec, FizzBee model check, plan into sub-issues, herdr team build,
  review, fix, merge and release, plus a janitor and a feature scout.
  PRs now add a fragment to `changelog.d/` instead of editing
  `CHANGELOG.md`; the release manager cuts the version.

- **Holdout acceptance stage.** The factory adds `stage:accept` between
  review and merge. The spec agent writes plain-English acceptance
  scenarios into a private holdout repo that the build agents never get.
  After review, an evaluator agent runs each scenario 3 times with the
  real SDKs against the PR and passes the PR only when every P0 scenario
  and 90% of all scenarios pass. Failures go back to the fix team as one
  line for each scenario.

### Fixed

- **Shutdown no longer hangs on open gRPC streams.** `gcp-local stop`
  and SIGINT waited with no limit for client streams such as Firestore
  `Listen` or Pub/Sub `StreamingPull`. The gRPC server now drains for 3
  seconds and then stops. The state store also closes when the HTTP
  shutdown returns an error.

## [0.12.0] - 2026-11-26

### Added

- **Spanner data path.** The Spanner emulator now speaks the real
  `google.spanner.v1.Spanner` and `google.spanner.database.v1.DatabaseAdmin`
  gRPC surfaces instead of a stub. Databases are provisioned with
  `CreateDatabase` / `UpdateDatabaseDdl` (already-complete LROs, so client
  libraries never need an Operations server) and stored as per-database
  SQLite handles. The data path covers sessions with expiry,
  `ExecuteSql` / `ExecuteStreamingSql` (SELECT plus DML with typed
  parameters), `Read` / `StreamingRead` (point keys and key ranges),
  `Commit` with all five mutation types (`Insert`, `Update`, `Replace`,
  `InsertOrUpdate`, `Delete`), `BeginTransaction` / `Rollback`, and
  `ExecuteBatchDml`. Spanner types map onto SQLite storage: `INT64` to
  `INTEGER`, `FLOAT64` to `REAL`, `BOOL` to `INTEGER`, and
  `STRING`/`BYTES`/`TIMESTAMP`/`DATE`/`NUMERIC`/arrays to `TEXT` (arrays
  as JSON). Transactions buffer DML and mutations per transaction id and
  apply-or-discard them atomically on `Commit` / `Rollback`. Malformed
  key/value coercions surface `InvalidArgument` instead of binding nil
  silently, and `DropDatabase` of an unknown database returns `NotFound`. Errors surface as Spanner-shaped gRPC statuses
  (`NotFound`, `AlreadyExists`, `InvalidArgument`). Partitioned queries,
  interleaved tables, and secondary indexes are not supported and return
  `UNIMPLEMENTED` or a clear error. Tested against the real
  `cloud.google.com/go/spanner` client library. Closes #3.

## [0.11.0] - 2026-11-25

### Added

- **Bigtable data path.** The Bigtable emulator now implements the real
  `google.bigtable.v2.Bigtable` data plane and the
  `google.bigtable.admin.v2.BigtableTableAdmin` table lifecycle on top
  of the shared state store, so `cloud.google.com/go/bigtable` (and any
  wire-compatible client pointed at `BIGTABLE_EMULATOR_HOST`) works
  against a persistent store instead of getting UNIMPLEMENTED for every
  call. Implemented: `MutateRow`, `MutateRows` (per-entry statuses),
  `ReadRows` (CellChunk streaming, `RowSet` row keys and row ranges,
  `RowsLimit`), `SampleRowKeys`, `CheckAndMutateRow` (predicate filter
  with true/false mutation branches), and the row-filter tree — Chain,
  Interleave, Condition, family/qualifier/value regex, column/value
  ranges, timestamp ranges, per-row and per-column cell limits,
  strip-value, apply-label, row-sample, pass/block-all. Table admin
  covers `CreateTable` (AlreadyExists on dupes), `ListTables`,
  `GetTable`, `DeleteTable`, `ModifyColumnFamilies`
  (create/drop/update, with family data purged on drop), and
  `DropRowRange` (by prefix or full table). Mutations carry explicit or
  server-assigned millisecond-granular timestamps; rows and table
  metadata live in the `bigtable/tables` and `bigtable/rows` state
  namespaces, persist across restarts with BoltDB, and reset via
  `POST /admin/reset`. `ReadModifyWriteRow` and the query/
  change-stream RPCs (`PrepareQuery`, `ExecuteQuery`,
  `ReadChangeStream`) still return UNIMPLEMENTED. The
  `tests/go/bigtable_test.go` integration suite drives all of it
  through the real Go SDK. Closes #2.

## [0.10.3] - 2026-11-26

### Changed

- **README architecture overview.** Added a mermaid component diagram to
  the README right after the "Why" section: gateway on one port (REST +
  gRPC + h2c), the emulated services grouped by function, the shared
  `state.Store` backends, and the embedded dashboard/console, plus the
  three-language test harness feeding the same wire surface. Every service
  box cross-checks against `internal/services/` and the README service
  table — no stale claims. State wording is exact: most services share
  `state.Store`, but BigQuery and Memorystore keep state in their own
  engines, and `/admin/reset` clears only the namespaces listed in
  `internal/gateway/gateway.go`. Also added a short pointer to the
  software factory pipeline (`docs/factory.md`) and the decision record
  index (`docs/adr/README.md`). Docs-only change, no service behaviour
  touched.

  Closes #44.

## [0.10.2] - 2026-11-25

### Added

- **adrlog decision records.** Adopted the `adrlog` CLI as the mandatory
  architecture-decision-record system. Decisions that change architecture,
  engine choice, wire behaviour, process, or dependencies must be recorded
  via `adrlog new` under `docs/adr/` before they land in a PR; the generated
  `docs/adr/README.md` index (with mermaid decision graph) is regenerated
  with `adrlog index` and never edited by hand. The first record
  ([ADR 20261125-231025](docs/adr/20261125-231025-adopt-adrlog-cli-for-architecture-decision.md))
  documents the adoption itself. Factory builders now check accepted ADRs
  before diverging from them. Tooling is developer-local only — not a Go
  dependency, not shipped in the binary. Records the adoption decision; the
  README architecture diagram (#44) remains future work.

## [0.10.1] - 2026-11-25

### Changed

- **Software factory playbook.** Added `docs/factory.md`, the operating
  manual for the autonomous development pipeline: issue labels
  (`factory:ready` / `factory:claimed` / `factory:done` /
  `factory:flagged`), roles (orchestrator, builder, reviewer, human
  merge gate), the non-negotiable pre-push gate, and the backlog order
  for upcoming service work. Process documentation only — no service
  behaviour changes.

## [0.10.0] - 2026-05-29

### Added

- **Resource-level IAM policies + service-account admin.** Every
  service whose real-GCP surface exposes
  `:getIamPolicy` / `:setIamPolicy` / `:testIamPermissions` colon-verbs
  now round-trips them through a shared `internal/iam` store: Pub/Sub
  topics and subscriptions, Secret Manager secrets, KMS key rings and
  crypto keys, Cloud Tasks queues, Cloud Run services, Cloud Functions,
  and service accounts. The Cloud Storage JSON API also gets its
  GCS-shaped equivalents (`GET/PUT /storage/v1/b/{bucket}/iam` and
  `GET /storage/v1/b/{bucket}/iam/testPermissions`), so
  `bucket.IAM().Policy(ctx)` / `SetPolicy` / `TestPermissions` from the
  Go `cloud.google.com/go/storage` client round-trip end-to-end.
  Policies live in a new `iam/policies` state namespace keyed by full
  resource name, persist across restarts when the BoltDB backend is on,
  and reset via `POST /admin/reset` alongside the per-service
  namespaces. Etags are derived from the canonicalised binding set so
  read-after-write returns a stable value; `testIamPermissions` echoes
  the requested permissions back (no enforcement). The
  `iam.googleapis.com` admin surface ships under a new `iamadmin`
  service: `projects.serviceAccounts` create/get/list/patch/delete plus
  `serviceAccounts.keys` create/get/list/delete returning a fake
  base64-encoded credentials JSON. Account deletion cascades to keys.
  Dispatch is centralised in the gateway: `dispatchV1`/`dispatchV2`
  intercept IAM colon-verbs before passing to per-service handlers, so
  services only need to expose CRUD and stay unchanged. Closes #28.

## [0.9.0] - 2026-05-21

### Added

- **CloudSQL MySQL engine.** Setting `engine: mysql` on a CloudSQL
  instance now starts a real MySQL wire-protocol listener alongside the
  existing Postgres shim, so apps using `go-sql-driver/mysql`,
  `mysql-connector-python`, or `mysql2` can connect to the emulator
  with their normal DSN and run CRUD + transactions. The wire layer is
  provided by `go-mysql-org/go-mysql/server` and the storage is the
  same in-memory sqlite handle the Postgres engine uses; a small
  MySQL→SQLite dialect shim translates table options (`ENGINE=InnoDB`,
  `DEFAULT CHARSET=utf8mb4`, `AUTO_INCREMENT=N`), `UNSIGNED`, type
  aliases (`BIGINT`, `DATETIME`, `VARBINARY`, ...) and admin queries
  (`SET NAMES`, `SELECT VERSION()`, `START TRANSACTION`, ...).
  Column-level `AUTO_INCREMENT` is reordered to land after `PRIMARY KEY`
  in the same column definition so `id INT AUTO_INCREMENT PRIMARY KEY`
  becomes SQLite's `INTEGER PRIMARY KEY AUTOINCREMENT`. The dialect
  shim runs as a single quote- and comment-aware pass so that string
  literals like `'ENGINE=InnoDB failed'` and `-- BIGINT ...` comments
  survive translation unchanged. Auth is pinned to
  `mysql_native_password` for client compatibility. Postgres and MySQL
  engines coexist in the same emulator process on separate ports;
  `engine: postgres` is still rejected and reserved for a future real
  pgembedded build. Closes #27.

## [0.8.0] - 2026-05-19

### Added

- **Metadata server + iamcredentials for ADC.** A new metadata service
  responds at `/computeMetadata/v1/...` with GCE-shaped endpoints for
  the default service account (`token`, `email`, `scopes`, `identity`,
  `aliases`) and the project (`project-id`, `numeric-project-id`).
  Pointing an SDK at the emulator with `GCE_METADATA_HOST=localhost:4443`
  is now enough for `google.DefaultTokenSource`-style ADC paths to
  resolve a token without a credentials file, matching how a process
  picks up an attached service account on GCE/Cloud Run. The companion
  `iamcredentials.googleapis.com` `generateAccessToken` /
  `generateIdToken` endpoints are wired into the same key material, so
  impersonation tests get a real RS256-signed JWT carrying the
  requested `audience` claim. The signing key is generated in-memory at
  start-up and published at `/computeMetadata/v1/jwks` for callers that
  want to verify signatures. Requests without the `Metadata-Flavor:
  Google` header are rejected with 403 so SDK probes that depend on
  that handshake see the right shape. Closes #29.

## [0.7.1] - 2026-05-19

### Changed

- **OTLP exporter honours `OTEL_EXPORTER_OTLP_PROTOCOL`.** The trace
  exporter introduced in 0.7.0 hardcoded HTTP/protobuf and silently
  ignored the standard protocol env var. It now selects between
  `http/protobuf` (default) and `grpc`, reading
  `OTEL_EXPORTER_OTLP_TRACES_PROTOCOL` first and falling back to
  `OTEL_EXPORTER_OTLP_PROTOCOL`. Any other value is rejected at
  start-up rather than being silently downgraded.
- **`otelhttp` bumped to v0.63.0** so the contrib HTTP and gRPC
  instrumentation modules sit on the same minor version, avoiding the
  TracerProvider lookup skew the 2-minor gap could introduce.

### Fixed

- **Tracer-provider init ordering.** `observability.Init` now installs
  the global text-map propagators only after the OTLP exporter and
  resource have been built successfully. The previous order left W3C
  propagators globally installed even when the exporter failed to start,
  which would have leaked partial state into any caller that kept the
  process alive on error.

### Notes

- Span names are still `METHOD PATH` and include resource ids embedded
  in GCP-style URLs (e.g. `GET /v1/projects/{p}/topics/{t}`). That keeps
  the dev experience simple but inflates service-map cardinality if you
  point the emulator at a long-lived trace backend. Path templating is
  tracked as a follow-up rather than a fix.

## [0.7.0] - 2026-05-18

### Added

- **OpenTelemetry tracing from the emulator.** Setting
  `OTEL_EXPORTER_OTLP_ENDPOINT` switches on an OTLP HTTP trace
  exporter; the gateway HTTP handler is wrapped with `otelhttp` and the
  shared `grpc.Server` registers an `otelgrpc` stats handler, so every
  REST and gRPC request gets a server span. The W3C tracecontext +
  baggage propagators are installed unconditionally, which means a
  `traceparent` header on the incoming request parents the emulator's
  span onto the caller's trace — a Go app that already traces its work
  sees app → emulator → state-store as one trace in Jaeger/Tempo. With
  the env var unset (the default), the global tracer provider stays a
  no-op, so the disabled path adds no exporter goroutine and no
  per-request allocation beyond a couple of interface calls. All
  standard `OTEL_*` env vars (`OTEL_SERVICE_NAME`,
  `OTEL_RESOURCE_ATTRIBUTES`, `OTEL_EXPORTER_OTLP_HEADERS`,
  `OTEL_EXPORTER_OTLP_PROTOCOL`, …) are honoured by the SDK. README
  gains a "Tracing" section with a Jaeger all-in-one quickstart.
  Closes #30.

## [0.6.0] - 2026-05-16

### Added

- **Cloud Run / Cloud Functions: spawn a local binary on `invoke`.**
  Resources accept a `command` (path + args) and optional `env` map at
  create time. On the first `:invoke`, `gcp-local` allocates a free
  loopback port, execs the command with `PORT`, `K_SERVICE`, and the
  caller-supplied env, waits for the child to bind the port, then
  proxies the request to it. Subsequent invokes reuse the cached child
  handle; deleting the resource or shutting the emulator down terminates
  the child. The existing `backendUrl` proxy path is unchanged — if both
  are set, `command` wins. No container image support: bring your own
  binary. Closes #1.

## [0.5.1] - 2026-05-15

### Changed

- **Auto-tag releases when `CHANGELOG.md` graduates a new version.** New
  `.github/workflows/auto-tag.yml` runs on every push to `main` that
  touches `CHANGELOG.md`, reads the topmost `## [X.Y.Z] - YYYY-MM-DD`
  section, and if no matching `vX.Y.Z` tag exists yet, pushes the tag
  and runs goreleaser in the same job. Closes the gap that left 0.3.0
  and 0.4.0 unreleased (the CHANGELOG graduated them but nobody pushed
  the tag, so the existing tag-triggered `release.yml` never fired).
  `release.yml` stays as a manual escape hatch for tag pushes that
  bypass `CHANGELOG.md`. CLAUDE.md's release section is updated — step 3
  (manual `git tag && git push`) is no longer required.

## [0.5.0] - 2026-05-15

### Added

- **`scripts/seed.sh`: one-shot heavy seed for every emulated service.**
  60 log entries spread across 5 logs and 10 severities, 5 buckets with
  15 mixed-content objects, 5 Pub/Sub topics with 9 subscriptions and
  60 messages, 10 secrets with 1–3 versions each, 3 task queues with 6
  staggered tasks, 6 scheduler jobs (cron + `@every`), 3 KMS keyrings
  with 6 keys, 4 Cloud Monitoring time series with 5 points each, 2
  BigQuery datasets with 4 tables and 10 rows, 3 Cloud SQL Postgres
  instances on staggered ports, 4 Cloud Run services, 4 Cloud Functions,
  and ~69 Firestore documents across 5 collections plus a subcollection
  (the Firestore portion delegates to `scripts/seed_firestore/main.go`,
  a small Go program using the real Firestore client against the
  emulator's gRPC surface). Useful for clicking through `/console`
  without staring at empty lists. Bash 3.2 compatible (no associative
  arrays), works on stock macOS. The script is also exercised in CI:
  `TestSeedScriptDrivesAllConsoleEndpoints` runs it against a fresh
  emulator and asserts every `/console/api/*` endpoint returns the
  expected shape — drift detection so adding a new console page or
  renaming a `ConsoleX` adapter fails CI unless `seed.sh` is updated
  to match.
- **Console pages for the remaining 8 emulated services.** Cloud
  Monitoring (time-series table with metric type / resource / point
  count / last end-time), BigQuery (datasets + tables + an ad-hoc
  query box that runs against the SQLite backend), Cloud SQL
  (instances with engine / port / database / state), Cloud Run +
  Cloud Functions (resource list with backend URLs), Memorystore
  (host / port / live key count from miniredis), and stub status
  cards for Bigtable + Spanner explaining what's implemented vs.
  what returns `UNIMPLEMENTED`. All 16 emulated services are now on
  the sidebar; the overview table reflects health-registry state per
  service.
- **Console UI at `/console`.** A local clone of the Google Cloud
  console, scoped to what's useful while debugging. Eight per-service
  pages reached from a sidebar: Cloud Logging (live tail with severity
  / logName / timestamp filter, pause-on-hover), Cloud Storage (bucket
  → object → text-or-hex preview + XML PUT upload form), Pub/Sub (topic
  → subscription → peek messages without draining + publish test
  message), Firestore (collection → document → JSON field view), Secret
  Manager (secret → versions → reveal-on-click payload), Cloud Tasks
  (queue → tasks with scheduleTime + method + URL), Cloud Scheduler
  (jobs with next-fire computed from the cron expression), Cloud KMS
  (keyring → key → encrypt/decrypt round-trip form). Server-side HTML
  templates, vanilla `fetch` polling (1s for log tail, 2-3s elsewhere).
  Hand-rolled CSS with a terminal-brutalist aesthetic: IBM Plex Mono
  throughout, amber accent on near-black, sharp corners, ASCII section
  markers, status pills with colour per state, subtle scan-line and
  grid overlays. All static assets are bundled into the binary via
  `go:embed`; the only network call is the optional Google Fonts
  request from the browser, with a monospace system fallback if
  offline. The legacy flat-list dashboard at `/dashboard` is unchanged.
  Closes #17.
- **CloudSQL: real Postgres wire protocol backed by SQLite.** Each
  configured instance now spins up a TCP listener that speaks pgproto3
  (jackc/pgproto3) against an in-process pure-Go SQLite engine
  (modernc.org/sqlite), so `pgx`, `psycopg2`, and `node-postgres` connect
  and run real round-trips against the emulator. Simple and Extended query
  protocols are both implemented (Parse/Bind/Describe/Execute/Sync); `$N`
  placeholders translate to SQLite `?` with parameter reuse, a small
  dialect shim rewrites `SERIAL`/`BIGSERIAL` → `INTEGER PK AUTOINCREMENT`,
  `BYTEA` → `BLOB`, and strips `::type` casts; row OIDs on
  `RowDescription` are inferred from SQLite `DECLTYPE`. Per-instance YAML
  config (`engine`, `port`, `database`, `seed`) plus a top-level
  `base_port`; admin API responses carry the assigned `host` and `port`.
  Default engine is `sqlite`; `postgres` (pgembedded) is rejected at
  startup as a follow-up. Gateway shutdown closes listeners and SQLite
  handles. Integration tests cover CREATE / INSERT / SELECT / UPDATE /
  DELETE round-trips in Go, Python, and TypeScript. Closes #4.
- **golangci-lint v2 config and pre-push integration.** New
  `.golangci.yml` enables a curated linter set (bodyclose, copyloopvar,
  errcheck, errorlint, gocheckcompilerdirectives, gosec, govet,
  ineffassign, misspell, nilerr, nolintlint, revive, staticcheck,
  unconvert, unparam, unused, usestdlibvars + gofmt/goimports), with
  per-path suppressions documented inline for cases that are emulator
  behaviour by design (md5 as the GCS ETag hash, proxy pass-through in
  Cloud Run `invoke`, fake service-account JSON, local-config paths in
  daemon re-exec and TLS key writes). CLAUDE.md pre-push gate now runs
  `golangci-lint run ./...` alongside `go vet` and `gofmt`. Closes #19.
- **`gcloud` CLI setup against the emulator.** New `gcp-local gcloud-setup`
  and `gcp-local gcloud-teardown` subcommands print shell snippets
  (mirroring `gcp-local env`) that create a dedicated `gcp-local` gcloud
  configuration, disable credentials, and wire
  `api_endpoint_overrides/<service>` for every service the emulator
  supports — then switch back to the user's default configuration. New
  `docs/gcloud.md` walks through the eval-based workflow, manual fallback,
  and per-service example commands. README gains a short "Using with
  `gcloud`" section. Closes #16.

### Changed

- **Best-practice sweep across services.** Pubsub `Service` receivers
  unified to `s` across all 34 methods (staticcheck ST1016); shadowed
  `max` builtin removed from `inferParamOIDs` and `PullMessages`; dead
  state and unused mutex fields stripped from `kms`, `logging`, `storage`,
  `tasks`, `cloudrun`; dead helpers (`storage.readAll`,
  `pgwire.dollarToQuestion`) and unused parameters/separators removed;
  blank SQLite imports in `bigquery` and `cloudsql` now carry a
  justifying comment. No behaviour change.

### Fixed

- **Firestore `BatchWrite` dropped caller context.** `BatchWrite` was
  passing `context.Background()` to the internal `Commit`, so cancellation
  and deadlines from the caller were silently ignored. The caller's ctx
  is now forwarded.
- **`io.EOF` comparisons use `errors.Is`.** `pubsub.StreamingPull` and the
  `storage` multipart upload reader compared via `err == io.EOF`, which
  fails once the error is wrapped; both now use `errors.Is`.
- **Error propagation on deferred `Close` and PEM writes.** Deferred
  `Close()` calls in `bigquery`, `pgwire`, and `tlsx` no longer drop
  errors; `tlsx.writePEM` returns the close error via a named return so a
  half-written PEM surfaces instead of silently committing.
- **Logging timestamp parse + memorystore start errors wrap properly.**
  `%v` → `%w` in the logging timestamp error path; `memorystore` start
  failures now join both underlying errors with `errors.Join`.

## [0.2.0] - 2026-05-14

Nine closed issues, +28 integration tests, real pre-built binaries on the
Release page for the first time.

### Added

- **BigQuery: JOIN/GROUP BY/HAVING and scalar function translation.** The
  query translator no longer mangles qualified column refs (`alias.col`),
  numeric literals, or aggregate calls, so `JOIN ... ON`, `GROUP BY`,
  `HAVING`, `COUNT(*)`, `SUM/AVG/MIN/MAX`, and `ORDER BY` now work via the
  REST `queries` endpoint. A small set of BigQuery scalar functions is
  rewritten before hitting SQLite: `CURRENT_TIMESTAMP()` → `CURRENT_TIMESTAMP`,
  `SAFE_CAST(x AS T)` → `CAST(x AS T)` (no NULL-on-failure for v1),
  `CONCAT(a, b, ...)` → `(a || b || ...)`; `IFNULL` passes through. Not
  translated: window functions, `STRUCT`, `ARRAY`, `UNNEST`, `PARTITION
  BY`, `WITH RECURSIVE`, BigQuery-specific date arithmetic. Engine remains
  pure-Go SQLite (no DuckDB). Closes #7.
- **TLS: `--tls` flag + self-signed cert.** `gcp-local start --tls` now serves
  HTTPS (real HTTP/2 over TLS, no h2c) so SDK clients that hard-code
  `https://` work without `option.WithoutAuthentication()`. The cert and
  RSA-2048 key persist at `~/.gcp-local/tls/{cert,key}.pem` and are reused
  across restarts. Adds `gcp-local trust install` / `trust uninstall` for the
  macOS login keychain (Linux prints manual instructions; Windows not
  supported). Stdlib-only — no new dependencies. Closes #10.
- **Pub/Sub: push subscription delivery.** Subscriptions created with
  `pushConfig.pushEndpoint` now actually POST each message to the endpoint
  as `{"message": {...}, "subscription": "..."}`. 2xx responses ack the
  message; non-2xx and transport errors leave it in the queue for retry
  with exponential backoff capped at the subscription's ack deadline.
  Works for both REST and gRPC-created subscriptions and for subs seeded
  from config. Closes #14.
- **Cloud Logging: `ListLogEntries` filter parsing.** The `filter` field on
  list requests is now parsed and applied instead of silently ignored. Supports
  `severity` comparisons against standard Cloud Logging levels (DEFAULT…
  EMERGENCY), `logName`, `resource.type`, `resource.labels.<key>`, and
  `timestamp` (RFC3339) with `AND` between predicates. Unsupported syntax
  (OR, NOT, parens, regex, functions) returns 400 with a clear message
  rather than over-returning. Closes #13.
- **Cloud Tasks: scheduleTime + retry on 5xx.** Task HTTP dispatch now waits
  until `scheduleTime` before firing and retries non-2xx/transport failures
  with exponential backoff (base 100ms, cap 30s) up to 5 attempts; 2xx/3xx
  short-circuits the loop and 4xx is treated as non-retryable. `Stop()`
  cancels pending and in-flight retries via the existing `inflight`
  WaitGroup. Closes #15.
- **Firestore: Listen streaming RPC.** `DocumentRef.Snapshots()` and
  `Query.Snapshots()` from the real `cloud.google.com/go/firestore` SDK now
  work end-to-end. Listeners receive an initial state snapshot (`ADD` →
  `DocumentChange|DocumentDelete`* → `CURRENT` → `NO_CHANGE`), then live
  updates as docs are created, updated, or deleted. Where/OrderBy filters
  on query targets are ignored for now (the listener fires on any change
  in the collection, matching how `RunQuery` already behaves). Closes #5.
- **Storage: XML API write + chunked resumable uploads.** `PUT /{bucket}/{object}`
  now uploads via the XML path (used by the Python google-cloud-storage SDK
  in some configurations). The resumable upload handler now parses
  `Content-Range` headers and supports multi-chunk transfers, status-query
  pings (`bytes */<total>`), 308 Resume Incomplete intermediate responses,
  and the Node SDK's open-ended `bytes 0-*/*` single-chunk streaming form.
  Closes #8.
- **Release pipeline.** Tagging `v*` now triggers a GoReleaser workflow that
  builds binaries for macOS and Linux (amd64 + arm64), generates SHA-256
  checksums, and attaches everything to the GitHub Release. Closes #6.
- **`gcp-local version`** subcommand prints the build version, commit hash,
  and build date (populated via `-ldflags` at release time).
- **Scheduler: standard cron syntax.** Jobs now accept full 5-field cron
  expressions (`0 9 * * 1-5`) and `@every <duration>` shorthand via
  `robfig/cron/v3`. The legacy `every <duration>` form is still accepted
  for backwards compatibility — it's rewritten to `@every` internally.
  Closes #9.

## [0.1.0] - 2026-05-13

First public release.

### Added — milestone M1 (foundation)

- Single-binary CLI: `start`, `stop`, `status`, `env`, `reset`.
- Default daemon mode with PID file at `~/.gcp-local/gcp-local.pid`;
  `--no-daemon` keeps the process in the foreground.
- HTTP server with h2c so gRPC and REST share one port. Content-Type-based
  dispatch.
- `state.Store` interface; in-memory and BoltDB backends.
- Fake service-account JSON written to `~/.gcp-local/fake-creds.json`.
- `/healthz` reports per-service readiness.
- `/admin/reset` endpoint wipes all known namespaces.
- Cloud Storage: GCS JSON + XML APIs. Supports media, multipart, and
  resumable uploads. Computes MD5 + CRC32C so Node SDK upload verification
  passes. Real `cloud.google.com/go/storage`, `google-cloud-storage` (Py),
  `@google-cloud/storage` (TS) clients work via `STORAGE_EMULATOR_HOST`.
- Cloud Pub/Sub: REST endpoints for topics, subscriptions, publish, pull,
  ack. Full gRPC (`Publisher` + `Subscriber` incl `StreamingPull`) so the
  real Go/Python/TS Pub/Sub clients work via `PUBSUB_EMULATOR_HOST`.
- Storage `seed:` config: walks the seed directory and uploads every file
  on startup.

### Added — milestone M2

- Secret Manager: CRUD, version add, version access (`/v1/projects/{p}/secrets`).
- Cloud Tasks: queue + task CRUD at `/v2/projects/{p}/locations/{loc}/queues`.
  HTTP dispatch fires the task's `httpRequest.url`.
- Cloud Scheduler: cron-style HTTP jobs at `/v1/projects/{p}/locations/{loc}/jobs`.
  Schedule syntax accepts `every Ns/m/h` (subset of real cron).
- KMS: KeyRing + CryptoKey CRUD, AES-GCM `encrypt` / `decrypt` with
  in-process random key material.
- Refactored `/v1/projects/` and `/v2/projects/` into a central gateway
  dispatcher; services expose `HandleV1` / `HandleV2`.

### Added — milestone M3

- Cloud Logging: `WriteLogEntries`, `ListLogEntries` at `/v2/entries:write|list`.
- Cloud Monitoring: `CreateTimeSeries`, `ListTimeSeries` at
  `/v3/projects/{p}/timeSeries`.
- Firestore: gRPC implementation of `GetDocument`, `CreateDocument`,
  `UpdateDocument`, `DeleteDocument`, `ListDocuments`, `Commit`, `BatchWrite`,
  `BatchGetDocuments`, `RunQuery`, `BeginTransaction`, `Rollback`. Supports
  nested maps, arrays, integers, doubles, strings, booleans, nulls, bytes,
  timestamps. No `Listen` streaming. Works with real
  `cloud.google.com/go/firestore` and `google-cloud-firestore` clients.

### Added — milestone M4

- BigQuery: pure-Go SQLite backend (`modernc.org/sqlite`) instead of DuckDB.
  REST CRUD for datasets and tables, `insertAll`, and `jobs.query` /
  `queries`. Translates `dataset.table` references to SQLite table names.
- Bigtable: gRPC server with `UnimplementedBigtableServer`. Clients connect
  and receive proper `UNIMPLEMENTED` codes for data operations.
- Spanner: same UNIMPLEMENTED stub pattern, with `CreateSession` and
  `DeleteSession` implemented so client libraries can negotiate sessions
  before failing on data RPCs.

### Added — milestone M5

- Memorystore: embedded `miniredis` speaks the real Redis wire protocol on
  a configurable port (default 6379). Disabled by default.
- CloudSQL: REST instance-management stub at `/sql/v1beta4/projects/{p}/instances`.
  No DB engine; no Postgres/MySQL wire protocol.

### Added — milestone M6

- Embedded web dashboard at `/dashboard` (via `go:embed`). Polls
  `/dashboard/api/state` every 3 seconds and renders all known resources.

### Added — milestone M7

- Cloud Run: REST CRUD for services at `/v2/projects/{p}/locations/{loc}/services`.
  `invoke` action proxies requests to a configured `backendUrl`. No
  subprocess execution.
- Cloud Functions: same shape, at `/v2/projects/{p}/locations/{loc}/functions`.

### Fixed — hardening pass

- **Pub/Sub redelivery.** Pull no longer dequeues messages. Messages are
  marked in-flight with an ack deadline; `Acknowledge` consumes them,
  `ModifyAckDeadline` extends or nacks (sec=0). Ack-deadline expiry causes
  redelivery on the next pull. Closes the silent-message-loss path that
  existed when a consumer crashed between pull and ack.
- **BigQuery SQL identifier injection.** `datasetId`, `tableId`, and schema
  field names are validated against `^[A-Za-z0-9_\-]+$` before reaching
  SQLite DDL/DML interpolation. Hostile ids return 400 instead of executing.
- **Tasks HTTP body drain.** `dispatchHTTP` now drains and closes the
  response body so `http.Transport` keep-alive works. Goroutine wrapped in
  `defer recover`; `Stop()` waits for outstanding dispatches via WaitGroup.
- **Pub/Sub publish lock scope.** Per-subscriber appends now share one
  critical section instead of locking-and-releasing per message; prevents
  cross-publisher reordering under concurrent publish.
- **Firestore concurrent commits.** `Commit`, `CreateDocument`, and
  `UpdateDocument` now hold a service mutex across the read-modify-write
  cycle. Concurrent writes to the same doc no longer race.
- **Status code consistency.** DELETE on pubsub topics/subs, tasks
  queues/tasks, and secrets now returns 204 instead of 200. Secret DELETE
  cascades to versions.
- **Error propagation.** `tasks.go` and `storage.go` no longer return 200 OK
  when `store.Put` or `json.Marshal` fails — surfaces as 500 with detail.
- **Gateway `/admin/reset`** surfaces backend List/Delete errors instead of
  silently returning 204. `g.mem.Stop` now uses `shutdownCtx` (5s budget)
  instead of the already-cancelled parent ctx.
- **BigQuery query types.** Query response schema reports the original
  BigQuery type (INTEGER/FLOAT/BOOLEAN/STRING) sourced from the table
  schema, falling back to the SQLite column type. Previously every column
  was reported as STRING.
- **Encode error logging.** All service `writeJSON` helpers now go through
  `internal/httpresp`, which logs encode failures instead of silently
  dropping them.

### Testing

- 64 Go integration tests covering all working services, edge cases (empty
  objects, 2 MiB blobs, unicode names), concurrency (8 workers × 50 messages
  through Pub/Sub, 20 goroutines on the same Firestore doc), BoltDB
  persistence across restart for storage/secrets/pubsub topics/KMS keys,
  ack-deadline expiry and nack redelivery, SQL identifier injection guards,
  status-code regressions, `/admin/reset` end-to-end, `-race` clean.
- 18 Python tests covering Storage, Pub/Sub (REST + gRPC SDK), Firestore
  SDK, Secret Manager, KMS, Cloud Tasks, Logging, Monitoring, BigQuery,
  CloudSQL, Cloud Run, dashboard.
- 20 TypeScript tests covering the same surface via REST + Firestore /
  Pub/Sub SDK clients.

### Known gaps / divergences from `specs/001-foundation.md`

- BigQuery uses SQLite, not DuckDB.
- CloudSQL: no actual database engine (the spec called for pgembedded or a
  SQLite-with-Postgres shim).
- Bigtable + Spanner data paths return `UNIMPLEMENTED`.
- Cloud Run + Cloud Functions do not spawn subprocesses; they only proxy
  to a pre-configured backend URL.
- Dataflow, Vertex AI, AlloyDB: not implemented.
- Routing is URL-prefix based, not Host-header based as the spec describes
  (functionally equivalent for emulator use).
- Default state backend is `memory`, not `boltdb`.

[Unreleased]: https://github.com/GuitarWag/gcp-local/compare/v0.60.0...HEAD
[0.60.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.60.0
[0.59.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.59.0
[0.58.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.58.0
[0.57.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.57.0
[0.56.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.56.0
[0.55.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.55.0
[0.54.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.54.0
[0.53.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.53.0
[0.52.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.52.0
[0.51.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.51.0
[0.50.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.50.0
[0.49.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.49.0
[0.48.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.48.0
[0.47.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.47.0
[0.46.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.46.0
[0.45.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.45.0
[0.44.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.44.0
[0.43.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.43.0
[0.42.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.42.0
[0.41.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.41.0
[0.40.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.40.0
[0.39.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.39.1
[0.39.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.39.0
[0.38.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.38.1
[0.38.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.38.0
[0.37.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.37.0
[0.36.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.36.0
[0.35.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.35.0
[0.34.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.34.0
[0.33.2]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.33.2
[0.33.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.33.1
[0.33.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.33.0
[0.32.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.32.0
[0.31.2]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.31.2
[0.31.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.31.1
[0.31.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.31.0
[0.30.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.30.0
[0.29.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.29.0
[0.28.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.28.0
[0.27.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.27.0
[0.26.3]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.26.3
[0.26.2]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.26.2
[0.26.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.26.1
[0.26.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.26.0
[0.25.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.25.0
[0.24.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.24.1
[0.24.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.24.0
[0.23.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.23.1
[0.23.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.23.0
[0.22.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.22.0
[0.21.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.21.0
[0.20.3]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.20.3
[0.20.2]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.20.2
[0.20.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.20.1
[0.20.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.20.0
[0.19.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.19.0
[0.18.2]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.18.2
[0.18.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.18.1
[0.18.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.18.0
[0.17.2]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.17.2
[0.17.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.17.1
[0.17.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.17.0
[0.16.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.16.0
[0.15.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.15.0
[0.14.4]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.14.4
[0.14.3]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.14.3
[0.14.2]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.14.2
[0.14.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.14.1
[0.14.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.14.0
[0.13.5]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.13.5
[0.13.4]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.13.4
[0.13.3]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.13.3
[0.13.2]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.13.2
[0.13.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.13.1
[0.13.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.13.0
[0.12.2]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.12.2
[0.12.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.12.1
[0.12.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.12.0
[0.11.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.11.0
[0.10.3]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.10.3
[0.10.2]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.10.2
[0.10.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.10.1
[0.10.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.10.0
[0.9.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.9.0
[0.8.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.8.0
[0.7.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.7.1
[0.7.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.7.0
[0.6.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.6.0
[0.5.1]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.5.1
[0.5.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.5.0
[0.2.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.2.0
[0.1.0]: https://github.com/GuitarWag/gcp-local/releases/tag/v0.1.0
