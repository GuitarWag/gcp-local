package console

import (
	"fmt"
	"net/http"
)

// icons whose ligature strings collide with page-ID constants declared in
// other files; declared separately so the page ID and the icon stay distinct.
const (
	iconStorage   = "storage"
	iconFunctions = "functions"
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
	Support    string // "working" | "partial" | "stub", sourced from support.go
	Note       string // README note, sourced from support.go
	EnvVar     string // SDK env var or em dash, sourced from support.go
}

// buildPages builds the ordered sidebar entries and sources each entry's
// static render fields from the support table in support.go. A page missing
// a table entry is a programming error, so this fails New instead of
// rendering a row with empty support facts.
func buildPages(opts Options) ([]page, error) {
	pages := []page{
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

	for i := range pages {
		e, ok := supportTable[pages[i].ID]
		if !ok {
			return nil, fmt.Errorf("console: no support entry for page %q", pages[i].ID)
		}
		pages[i].Support = e.Level
		pages[i].Note = e.Note
		pages[i].EnvVar = e.EnvVar
	}
	return pages, nil
}

// summaryRow builds one overview row: the static render fields from the
// support table, the live health status, and — for enabled pages with a
// count source — the resource count and unit word. A count failure leaves
// Count and Unit unset; the markup renders an em dash. Disabled rows carry
// no count.
func (s *Service) summaryRow(p page) map[string]any {
	row := map[string]any{
		labelKey:   p.Label,
		hrefKey:    p.Href,
		"Endpoint": p.Endpoint,
		"Enabled":  p.Enabled,
		"Status":   "disabled",
		"Support":  p.Support,
		"Note":     p.Note,
		"EnvVar":   p.EnvVar,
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
	})
}
