package console

import "net/http"

// icons whose ligature strings collide with page-ID constants declared in
// other files; declared separately so the page ID and the icon stay distinct.
const (
	iconStorage   = "storage"
	iconFunctions = "functions"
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

// page is one ordered sidebar entry plus the overview row's data source.
type page struct {
	ID         string
	HealthName string
	Label      string
	Href       string
	Icon       string // material-symbols ligature name
	Endpoint   string // shown on the overview row; not an exact URL, just the obvious surface
	Enabled    bool
}

// buildPages builds the ordered sidebar entries. Presentation fields are
// static; live data (health, counts) is added at render time.
func buildPages(opts Options) []page {
	return []page{
		{ID: loggingPageID, HealthName: loggingPageID, Label: "Cloud Logging", Href: "/console/" + loggingPageID, Icon: "receipt_long", Endpoint: "/v2/entries:*", Enabled: opts.Logging != nil},
		{ID: storagePageID, HealthName: storagePageID, Label: "Cloud Storage", Href: "/console/" + storagePageID, Icon: "folder", Endpoint: "/storage/v1/b", Enabled: opts.Storage != nil},
		{ID: pubsubPageID, HealthName: pubsubPageID, Label: "Pub/Sub", Href: "/console/" + pubsubPageID, Icon: "swap_horiz", Endpoint: "/v1/projects/*/topics, gRPC", Enabled: opts.PubSub != nil},
		{ID: firestorePageID, HealthName: firestorePageID, Label: "Firestore", Href: "/console/" + firestorePageID, Icon: "database", Endpoint: "gRPC (firestore.v1)", Enabled: opts.Firestore != nil},
		{ID: secretsPageID, HealthName: "secretmanager", Label: "Secret Manager", Href: "/console/" + secretsPageID, Icon: "lock", Endpoint: "/v1/projects/*/secrets", Enabled: opts.Secrets != nil},
		{ID: tasksPageID, HealthName: tasksPageID, Label: "Cloud Tasks", Href: "/console/" + tasksPageID, Icon: "task_alt", Endpoint: "/v2/projects/*/queues", Enabled: opts.Tasks != nil},
		{ID: schedulerPageID, HealthName: schedulerPageID, Label: "Cloud Scheduler", Href: "/console/" + schedulerPageID, Icon: "schedule", Endpoint: "/v1/projects/*/jobs", Enabled: opts.Scheduler != nil},
		{ID: kmsPageID, HealthName: kmsPageID, Label: "Cloud KMS", Href: "/console/" + kmsPageID, Icon: "vpn_key", Endpoint: "/v1/projects/*/keyRings", Enabled: opts.KMS != nil},
		{ID: monitoringPageID, HealthName: monitoringPageID, Label: "Cloud Monitoring", Href: "/console/" + monitoringPageID, Icon: "show_chart", Endpoint: "/v3/projects/*/timeSeries", Enabled: opts.Monitoring != nil},
		{ID: bigqueryPageID, HealthName: bigqueryPageID, Label: "BigQuery", Href: "/console/" + bigqueryPageID, Icon: "table_chart", Endpoint: "/bigquery/v2/projects/*", Enabled: opts.BigQuery != nil},
		{ID: cloudsqlPageID, HealthName: cloudsqlPageID, Label: "Cloud SQL", Href: "/console/" + cloudsqlPageID, Icon: iconStorage, Endpoint: "/sql/v1beta4 + pg wire", Enabled: opts.CloudSQL != nil},
		{ID: serviceusagePageID, HealthName: serviceusagePageID, Label: "Service Usage", Href: "/console/" + serviceusagePageID, Icon: "api", Endpoint: "/v1/projects/*/services", Enabled: opts.ServiceUsage != nil},
		{ID: workflowsPageID, HealthName: workflowsPageID, Label: "Workflows", Href: "/console/" + workflowsPageID, Icon: "account_tree", Endpoint: "/v1/projects/*/locations/*/workflows", Enabled: opts.Workflows != nil},
		{ID: cloudbuildPageID, HealthName: cloudbuildPageID, Label: "Cloud Build", Href: "/console/" + cloudbuildPageID, Icon: "build", Endpoint: "/v1/projects/*/builds", Enabled: opts.CloudBuild != nil},
		{ID: cloudrunPageID, HealthName: cloudrunPageID, Label: "Cloud Run", Href: "/console/" + cloudrunPageID, Icon: "rocket_launch", Endpoint: "/v2/projects/*/services", Enabled: opts.CloudRun != nil},
		{ID: functionsPageID, HealthName: functionsPageID, Label: "Cloud Functions", Href: "/console/" + functionsPageID, Icon: iconFunctions, Endpoint: "/v2/projects/*/functions", Enabled: opts.Functions != nil},
		{ID: memorystorePageID, HealthName: memorystorePageID, Label: "Memorystore", Href: "/console/" + memorystorePageID, Icon: "memory", Endpoint: "Redis on its own port", Enabled: opts.Memorystore != nil},
		{ID: bigtableID, HealthName: bigtableID, Label: "Bigtable", Href: "/console/" + bigtableID, Icon: "view_module", Endpoint: "gRPC (bigtable.v2)", Enabled: opts.Bigtable != nil},
		{ID: spannerPageID, HealthName: spannerPageID, Label: "Spanner", Href: "/console/" + spannerPageID, Icon: "hub", Endpoint: "gRPC (spanner.v1)", Enabled: opts.Spanner != nil},
		{ID: iamadminPageID, HealthName: "iamadmin", Label: "IAM Admin", Href: "/console/" + iamadminPageID, Icon: "key", Endpoint: "/v1/projects/*/serviceAccounts", Enabled: opts.IAMAdmin != nil},
		{ID: iamcredentialsPageID, HealthName: iamcredentialsPageID, Label: "IAM Credentials", Href: "/console/" + iamcredentialsPageID, Icon: iconToken, Endpoint: "/v1/projects/-/serviceAccounts/*:generate*Token", Enabled: opts.IAMCredentials != nil},
		{ID: metadataPageID, HealthName: metadataPageID, Label: "Metadata", Href: "/console/" + metadataPageID, Icon: "cloud", Endpoint: "/computeMetadata/v1", Enabled: opts.Metadata != nil},
		{ID: geminiPageID, HealthName: geminiPageID, Label: "Gemini", Href: "/console/" + geminiPageID, Icon: "auto_awesome", Endpoint: "/v1beta/models/* (fixture)", Enabled: opts.Gemini != nil},
	}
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

// summaryRow builds one overview row: the static render fields, the live
// health status, and — for enabled pages with a count source — the resource
// count and unit word. A count failure leaves Count and Unit unset; the
// markup renders an em dash. Disabled rows carry no count.
func (s *Service) summaryRow(p page) map[string]any {
	row := map[string]any{
		labelKey:   p.Label,
		hrefKey:    p.Href,
		"Endpoint": p.Endpoint,
		"Enabled":  p.Enabled,
		"Status":   "disabled",
	}
	if !p.Enabled {
		return row
	}
	row["Status"] = "ready"
	if s.opts.Health != nil {
		if st, ok := s.opts.Health.Lookup(p.HealthName); ok {
			row["Status"] = string(st)
		}
	}
	if src, ok := countSources[p.ID]; ok {
		if n, ok := src.count(s); ok {
			row["Count"] = n
			row["Unit"] = src.unit
		}
	}
	return row
}

func (s *Service) handleIndex(w http.ResponseWriter, r *http.Request) {
	summary := make([]map[string]any, 0, len(s.pages))
	enabled := 0
	for _, p := range s.pages {
		if p.Enabled {
			enabled++
		}
		summary = append(summary, s.summaryRow(p))
	}
	endpoint := r.Host
	if endpoint == "" {
		endpoint = "localhost:4443"
	}
	s.render(w, "index.html", "Overview", "", map[string]any{
		"Summary":      summary,
		"EnabledCount": enabled,
		"TotalCount":   len(s.pages),
		"Endpoint":     endpoint,
		"Project":      s.opts.Project,
		"Connect":      s.connectData(endpoint),
	})
}
