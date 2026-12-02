package console

// The overview page's static data lives in this file: the README support
// level, README note and SDK env var for every console page, sourced from
// the README "Services" table and the "SDK compatibility" section, plus
// the count source each page reads for its row cell. This data is
// emulator-owned; it never changes with live state.

const (
	// levelWorking / levelPartial / levelStub map the README support
	// levels onto the console's three render buckets.
	levelWorking = "working"
	levelPartial = "partial"
	levelStub    = "stub"
	// envDash renders when the README lists no SDK env var for the page.
	envDash = "—"
)

// Page IDs not yet declared elsewhere in the package; older pages keep
// their own constant next to the page implementation.
const (
	loggingPageID     = "logging"
	storagePageID     = "storage"
	pubsubPageID      = "pubsub"
	firestorePageID   = "firestore"
	secretsPageID     = "secrets"
	tasksPageID       = "tasks"
	schedulerPageID   = "scheduler"
	kmsPageID         = "kms"
	monitoringPageID  = "monitoring"
	bigqueryPageID    = "bigquery"
	cloudsqlPageID    = "cloudsql"
	memorystorePageID = "memorystore"
)

// unit constants are the words rendered next to the count in the row cell.
const (
	unitEntries     = "entries"
	unitBuckets     = "buckets"
	unitTopics      = "topics"
	unitCollections = "collections"
	unitSecrets     = "secrets"
	unitQueues      = "queues"
	unitJobs        = "jobs"
	unitKeyRings    = "key rings"
	unitSeries      = "series"
	unitDatasets    = "datasets"
	unitInstances   = "instances"
	unitServices    = "services"
	unitWorkflows   = "workflows"
	unitBuilds      = "builds"
	unitResources   = "resources"
	unitKeys        = "keys"
	unitTables      = "tables"
	unitDatabases   = "databases"
	unitAccounts    = "accounts"
)

// supportEntry is the static, emulator-owned description of one page.
type supportEntry struct {
	EnvVar string // SDK compatibility env var, or envDash when the README lists none
	Level  string // README support level, mapped to working | partial | stub
	Note   string // README "Services" table note, verbatim
}

var supportTable = map[string]supportEntry{
	loggingPageID: {
		EnvVar: envDash,
		Level:  levelWorking,
		Note:   "`WriteLogEntries` + `ListLogEntries` with filter subset (`severity`, `logName`, `resource.type`, `resource.labels.*`, `timestamp`, `AND`).",
	},
	storagePageID: {
		EnvVar: "STORAGE_EMULATOR_HOST",
		Level:  levelWorking,
		Note:   "Real SDK compat via `STORAGE_EMULATOR_HOST`. JSON + XML APIs (GET/PUT/DELETE). Multipart and chunked resumable uploads with status query + 308 Resume Incomplete.",
	},
	pubsubPageID: {
		EnvVar: "PUBSUB_EMULATOR_HOST",
		Level:  levelWorking,
		Note:   "REST + full gRPC incl `StreamingPull`. Ack deadlines, nack, modAck redelivery. Push subscriptions deliver to `pushConfig.pushEndpoint` with retry on non-2xx.",
	},
	firestorePageID: {
		EnvVar: "FIRESTORE_EMULATOR_HOST",
		Level:  levelPartial,
		Note:   "gRPC: `Commit`, `GetDocument`, `RunQuery`, `BatchWrite`, `Listen` streaming (DocumentRef + Query snapshots, no Where/OrderBy filters).",
	},
	secretsPageID: {
		EnvVar: envDash,
		Level:  levelWorking,
		Note:   "Full CRUD + versions + access. Cascade-delete versions.",
	},
	tasksPageID: {
		EnvVar: envDash,
		Level:  levelWorking,
		Note:   "Queue CRUD + HTTP dispatch to target URL. Honours `scheduleTime`, retries 5xx with exponential backoff (5 attempts).",
	},
	schedulerPageID: {
		EnvVar: envDash,
		Level:  levelWorking,
		Note:   "Standard 5-field cron (`0 9 * * 1-5`), `@every <dur>`, and legacy `every <dur>`.",
	},
	kmsPageID: {
		EnvVar: envDash,
		Level:  levelWorking,
		Note:   "AES-GCM encrypt/decrypt with generated key material.",
	},
	monitoringPageID: {
		EnvVar: envDash,
		Level:  levelWorking,
		Note:   "`CreateTimeSeries` + `ListTimeSeries`.",
	},
	bigqueryPageID: {
		EnvVar: envDash,
		Level:  levelPartial,
		Note:   "SQLite backend. REST datasets/tables/insertAll/queries. Typed column schema. SQL: `SELECT`/`INSERT`, `JOIN ... ON`, `GROUP BY`, `HAVING`, aggregates (`COUNT`/`SUM`/`AVG`/`MIN`/`MAX`), `ORDER BY`. Scalar translation: `CURRENT_TIMESTAMP()`, `SAFE_CAST` (no NULL-on-failure), `CONCAT`, `IFNULL`. Not translated: window functions, `STRUCT`, `ARRAY`, `UNNEST`, `PARTITION BY`, `WITH RECURSIVE`, BigQuery-specific date arithmetic.",
	},
	cloudsqlPageID: {
		EnvVar: envDash,
		Level:  levelPartial,
		Note:   "REST instance admin + real Postgres or MySQL wire protocol. Engines: `sqlite` (default, Postgres-wire), `mysql` (MySQL-wire). Both backed by in-memory sqlite. Per-instance TCP listener, schema + CRUD + transactions. Also serves the sqladmin v1beta4 surface: databases CRUD, backupRuns (newest first, paginated), a static flags table filtered by databaseVersion, and operations.get that reports DONE immediately. pgembedded opt-in not yet implemented.",
	},
	serviceusagePageID: {
		EnvVar: envDash,
		Level:  levelWorking,
		Note:   "Static catalog of every emulated service, per-project enable/disable state, synchronous batchEnable operations.",
	},
	workflowsPageID: {
		EnvVar: envDash,
		Level:  levelWorking,
		Note:   "Workflow definitions CRUD per location via the real REST surface; every mutating call returns a done Operation, retrievable with `operations.get`. Executions land in #98.",
	},
	cloudbuildPageID: {
		EnvVar: envDash,
		Level:  levelPartial,
		Note:   "Builds CRUD + trigger stub over REST — global and regional paths — with fixture `QUEUED -> WORKING -> SUCCESS` lifecycle and no container execution.",
	},
	cloudrunPageID: {
		EnvVar: envDash,
		Level:  levelPartial,
		Note:   "REST CRUD + invoke. Either proxies to `backendUrl` or spawns the configured `command` on first invoke (PORT + K_SERVICE env, cached child handle, terminated on resource delete / shutdown). No container image support.",
	},
	functionsPageID: {
		EnvVar: envDash,
		Level:  levelPartial,
		Note:   "Same shape as Cloud Run.",
	},
	memorystorePageID: {
		EnvVar: envDash,
		Level:  levelWorking,
		Note:   "miniredis on its own port. Disabled by default.",
	},
	bigtableID: {
		EnvVar: "BIGTABLE_EMULATOR_HOST",
		Level:  levelPartial,
		Note:   "Data plane: `MutateRow`, `MutateRows`, `ReadRows` (chunk streaming, row keys/ranges, `RowsLimit`, reversed scans), `SampleRowKeys`, `CheckAndMutateRow`, and the row-filter tree (Chain, Interleave, Condition, regex/range/limit/label filters). Admin: `CreateTable`, `ListTables`, `GetTable`, `DeleteTable`, `ModifyColumnFamilies`, `DropRowRange`. `ReadModifyWriteRow` and query/change-stream RPCs return `UNIMPLEMENTED`.",
	},
	spannerPageID: {
		EnvVar: "SPANNER_EMULATOR_HOST",
		Level:  levelPartial,
		Note:   "Databases via DatabaseAdmin (`CREATE/ALTER/DROP TABLE`), sessions, `ExecuteSql` (SELECT + DML), `Read` (point keys + ranges), `Commit` (all 5 mutation types), transactions (buffered DML/mutations, apply-or-discard on commit/rollback), streaming. Partitioned queries, interleaved tables, and indexes are not supported.",
	},
	iamadminPageID: {
		EnvVar: envDash,
		Level:  levelPartial,
		Note:   "`iam.googleapis.com` `projects.serviceAccounts` CRUD + `serviceAccounts.keys` create/list/delete with a fake base64 credentials JSON payload.",
	},
	iamcredentialsPageID: {
		EnvVar: envDash,
		Level:  levelWorking,
		Note:   "`iamcredentials.googleapis.com` `generateAccessToken` and `generateIdToken` for service-account impersonation. Shares signing key with metadata server.",
	},
	metadataPageID: {
		EnvVar: "GCE_METADATA_HOST",
		Level:  levelWorking,
		Note:   "`/computeMetadata/v1/...` shaped like GCE/Cloud Run's metadata service. `instance/service-accounts/default/{token,email,scopes,identity}`, `project/{project-id,numeric-project-id}`. Identity endpoint returns an RS256-signed JWT carrying the requested `audience`.",
	},
	geminiPageID: {
		EnvVar: envDash,
		Level:  levelStub,
		Note:   "`/v1beta/models/*` (plus `v1`/`v1alpha`): `generateContent`, `streamGenerateContent` (SSE), `countTokens`, models list/get. Deterministic fixture replies, token counts, latency, and 429 error injection come from config (`services.gemini`). No inference, embeddings, function calling, files API, or tuning. Any API key is accepted.",
	},
}

// countSource returns a page's resource count and the unit word for its
// rendered cell. ok is false on an adapter error or for pages that carry
// no count; callers render the em dash for those rows.
type countSource struct {
	unit  string
	count func(*Service) (int, bool)
}

var countSources = map[string]countSource{
	loggingPageID: {
		unit: unitEntries,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.Logging.ConsoleEntries(0, "")
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	storagePageID: {
		unit: unitBuckets,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.Storage.ConsoleBuckets()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	pubsubPageID: {
		unit: unitTopics,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.PubSub.ConsoleTopics()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	firestorePageID: {
		unit: unitCollections,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.Firestore.ConsoleCollections()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	secretsPageID: {
		unit: unitSecrets,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.Secrets.ConsoleSecrets()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	tasksPageID: {
		unit: unitQueues,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.Tasks.ConsoleQueues()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	schedulerPageID: {
		unit: unitJobs,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.Scheduler.ConsoleJobs()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	kmsPageID: {
		unit: unitKeyRings,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.KMS.ConsoleKeyRings()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	monitoringPageID: {
		unit: unitSeries,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.Monitoring.ConsoleSeries(0)
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	bigqueryPageID: {
		unit: unitDatasets,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.BigQuery.ConsoleDatasets()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	cloudsqlPageID: {
		unit: unitInstances,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.CloudSQL.ConsoleInstances()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	serviceusagePageID: {
		unit: unitServices,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.ServiceUsage.ConsoleServices()
			if err != nil {
				return 0, false
			}
			n := 0
			for _, row := range rows {
				if st, _ := row["state"].(string); st == "ENABLED" {
					n++
				}
			}
			return n, true
		},
	},
	workflowsPageID: {
		unit: unitWorkflows,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.Workflows.ConsoleWorkflows()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	cloudbuildPageID: {
		unit: unitBuilds,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.CloudBuild.ConsoleBuilds()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	cloudrunPageID: {
		unit: unitResources,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.CloudRun.ConsoleResources()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	functionsPageID: {
		unit: unitResources,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.Functions.ConsoleResources()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	memorystorePageID: {
		unit: unitKeys,
		count: func(s *Service) (int, bool) {
			status := s.opts.Memorystore.ConsoleStatus()
			kv, ok := status["keyCount"]
			if !ok {
				return 0, false
			}
			n, ok := kv.(int)
			if !ok {
				return 0, false
			}
			return n, true
		},
	},
	bigtableID: {
		unit: unitTables,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.Bigtable.ConsoleTables()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	spannerPageID: {
		unit: unitDatabases,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.Spanner.ConsoleDatabases()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
	iamadminPageID: {
		unit: unitAccounts,
		count: func(s *Service) (int, bool) {
			rows, err := s.opts.IAMAdmin.ConsoleAccounts()
			if err != nil {
				return 0, false
			}
			return len(rows), true
		},
	},
}
