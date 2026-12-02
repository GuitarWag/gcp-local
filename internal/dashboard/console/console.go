// Package console serves the gcp-local web console at /console.
//
// The console is a server-rendered, polling-based UI for inspecting the
// emulator's state during local development. It is intentionally light:
// vanilla JS, Pico CSS, html/template, all assets embedded via go:embed.
package console

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"strings"

	"github.com/GuitarWag/gcp-local/internal/health"
	"github.com/GuitarWag/gcp-local/internal/state"
)

//go:embed templates/*.html
var tmplFS embed.FS

//go:embed static/*
var staticFS embed.FS

const iamcredentialsPageID = "iamcredentials"

// iconToken is the material-symbols ligature for the IAM Credentials
// sidebar entry; metadata.go spells the same string for a sub-path and a
// JSON key, so the literal here would trip the repeated-string lint.
const iconToken = "token"

// Row/nav map keys the shared row map and nav builder carry into the
// template; single-sourced so the strings cannot drift.
const (
	labelKey = "Label"
	hrefKey  = "Href"
)

// Options wires the console to its sibling services. Any service left nil
// is treated as disabled — the corresponding page is hidden from the
// sidebar and returns 404 if requested directly.
type Options struct {
	Version string
	Commit  string
	Project string
	Health  *health.Registry

	// Service handles. Each one is independently optional; the console
	// reads state through these rather than reaching into the store, so
	// page rendering stays consistent with whatever the service exposes
	// over its REST/gRPC surface.
	Logging        ConsoleLogging
	Storage        ConsoleStorage
	PubSub         ConsolePubSub
	Firestore      ConsoleFirestore
	Secrets        ConsoleSecrets
	Tasks          ConsoleTasks
	Scheduler      ConsoleScheduler
	KMS            ConsoleKMS
	Monitoring     ConsoleMonitoring
	BigQuery       ConsoleBigQuery
	CloudSQL       ConsoleCloudSQL
	ServiceUsage   ConsoleServiceUsage
	Workflows      ConsoleWorkflows
	CloudBuild     ConsoleCloudBuild
	CloudRun       ConsoleCloudRun
	Functions      ConsoleCloudRun
	Memorystore    ConsoleMemorystore
	Bigtable       ConsoleBigtable
	Spanner        ConsoleSpanner
	IAMAdmin       ConsoleIAMAdmin
	IAMCredentials ConsoleIAMCredentials
	Metadata       ConsoleMetadata
	Gemini         ConsoleGemini
}

// Small per-page interfaces. Services implement just what the console
// needs, which keeps the console package decoupled from the full service
// API surface and lets tests stand in fakes.

type ConsoleLogging interface {
	ConsoleEntries(limit int, filter string) ([]map[string]any, error)
}

type ConsoleStorage interface {
	ConsoleBuckets() ([]map[string]any, error)
	ConsoleObjects(bucket string) ([]map[string]any, error)
	ConsoleObjectPreview(bucket, object string, maxBytes int) (map[string]any, error) // record: body (string), isText (bool), contentType (string), size (string), updated (time.Time), md5 (string)
	ConsoleUpload(bucket, object, contentType string, data []byte) error
	// ConsoleDelete deletes the metadata record and the body record; error if the bucket or the object metadata is missing.
	ConsoleDelete(bucket, object string) error
	// ConsoleDownload returns the full object body and the stored content type; error if the bucket, the metadata record or the body record is missing.
	ConsoleDownload(bucket, object string) ([]byte, string, error)
}

type ConsolePubSub interface {
	ConsoleTopics() ([]map[string]any, error)
	ConsoleSubscriptions(topic string) ([]map[string]any, error)
	ConsoleSubscriptionCounts(topic string) ([]map[string]any, error)
	ConsolePeekMessages(subscription string, limit int) ([]map[string]any, error)
	ConsolePublish(topic string, data []byte, attrs map[string]string) (string, error)
}

type ConsoleFirestore interface {
	ConsoleCollections() ([]string, error)
	ConsoleDocuments(collection string) ([]map[string]any, error)
	ConsoleDocument(path string) (map[string]any, error)
	ConsoleDeleteDocument(name string) error
}

type ConsoleSecrets interface {
	ConsoleSecrets() ([]map[string]any, error)
	ConsoleVersions(secret string) ([]map[string]any, error)
	ConsoleVersionPayload(secret, version string) (string, error)
}

type ConsoleTasks interface {
	ConsoleQueues() ([]map[string]any, error)
	ConsoleTasks(queue string) ([]map[string]any, error)
	// ConsoleDeleteTask deletes the task; a missing name errors with status 404.
	ConsoleDeleteTask(name string) error
}

type ConsoleScheduler interface {
	ConsoleJobs() ([]map[string]any, error)
	ConsoleRunJob(name string) (map[string]any, error)
}

type ConsoleKMS interface {
	ConsoleKeyRings() ([]map[string]any, error)
	ConsoleCryptoKeys(keyring string) ([]map[string]any, error)
	ConsoleCryptoKeyVersions(key string) ([]map[string]any, error)
	ConsoleEncrypt(key, plaintext string) (string, error)
	ConsoleDecrypt(key, ciphertext string) (string, error)
}

type ConsoleMonitoring interface {
	ConsoleSeries(limit int) ([]map[string]any, error)
}

type ConsoleBigQuery interface {
	ConsoleDatasets() ([]map[string]any, error)
	ConsoleTables(datasetID string) ([]map[string]any, error)
	ConsoleQuery(query string) (map[string]any, error)
}

type ConsoleCloudSQL interface {
	ConsoleInstances() ([]map[string]any, error)
	ConsoleDatabases(instance string) ([]map[string]any, error)
	ConsoleBackupRuns(instance string) ([]map[string]any, error)
}

// ConsoleServiceUsage is the contract for the Service Usage page. Adapter
// errors carry a StatusCode() so the console handler can map them into
// GCP-style error bodies; the service package defines that error type.
type ConsoleServiceUsage interface {
	// ConsoleServices lists every catalog service in static catalog order.
	// Each record is {name, title, state}: name is the bare service id,
	// title is the catalog display title, state is ENABLED or DISABLED
	// (an absent record means ENABLED).
	ConsoleServices() ([]map[string]any, error)
	// ConsoleEnableService enables one service and returns the refreshed
	// {name, title, state} row. Idempotent (an already-ENABLED service
	// stays ENABLED). An unknown name errors with status 404.
	ConsoleEnableService(name string) (map[string]any, error)
	// ConsoleDisableService disables one service and returns the refreshed
	// row. An unknown name errors with status 404; an already-DISABLED
	// service errors with status 400 (no write).
	ConsoleDisableService(name string) (map[string]any, error)
}

// ConsoleWorkflows is the contract for the Workflows page. Adapter
// errors carry a StatusCode() so the console handler can map them into
// GCP-style error bodies; the service package defines that error type.
type ConsoleWorkflows interface {
	// ConsoleWorkflows lists every workflow newest-first. Each record is
	// {id, name, state, revisionId, description, callLogLevel, labels,
	// createTime, updateTime}; id is the last path segment of the full name.
	ConsoleWorkflows() ([]map[string]any, error)
	// ConsoleWorkflow returns the record above plus sourceContents. name
	// is the full resource name; a missing name errors with status 404.
	ConsoleWorkflow(name string) (map[string]any, error)
	// ConsoleDeleteWorkflow deletes the workflow. name is the full
	// resource name; a missing name errors with status 404.
	ConsoleDeleteWorkflow(name string) error
	// ConsoleExecutions returns the executions of one workflow — newest
	// first — as projected rows. name is the full workflow resource name;
	// a missing workflow errors with status 404.
	ConsoleExecutions(name string, limit int) ([]map[string]any, error)
}

// ConsoleCloudBuild is the contract for the Cloud Build page. Adapter
// errors carry a StatusCode() so the console handler can map them into
// GCP-style error bodies; the service package defines that error type.
type ConsoleCloudBuild interface {
	// ConsoleBuilds lists every build, newest-first (createTime descending,
	// id descending tie-break), one row per build. Each row carries
	// id, status, createTime and timeout, plus startTime and finishTime
	// only while set.
	ConsoleBuilds() ([]map[string]any, error)
	// ConsoleCancelBuild moves a QUEUED or WORKING build to CANCELLED and
	// returns the refreshed row. A terminal build returns a 400 error and
	// an unknown id a 404 error.
	ConsoleCancelBuild(id string) (map[string]any, error)
}

type ConsoleCloudRun interface {
	ConsoleResources() ([]map[string]any, error)
	ConsoleKind() string
}

type ConsoleMemorystore interface {
	ConsoleStatus() map[string]any
}

type ConsoleBigtable interface {
	ConsoleStatus() map[string]any
	ConsoleTables() ([]map[string]any, error)
	ConsoleRows(table string, limit int) ([]map[string]any, error)
}

// ConsoleSpanner is the contract for the Spanner page. Adapter errors
// carry a StatusCode() so the console handler can map them into GCP-style
// error bodies; the service package defines that error type.
type ConsoleSpanner interface {
	ConsoleStatus() map[string]any
	ConsoleDatabases() ([]map[string]any, error)
	ConsoleTables(database string) ([]map[string]any, error)
	ConsoleDDLLog(database string) ([]string, error)
	ConsoleSessions() ([]map[string]any, error)
}

// ConsoleIAMAdmin is the contract for the IAM Admin page. Adapter
// errors carry a StatusCode() so the console handler can map them into
// GCP-style error bodies; the service package defines that error type.
type ConsoleIAMAdmin interface {
	ConsoleAccounts() ([]map[string]any, error)
	ConsoleCreateAccount(accountID, displayName, description string) (map[string]any, error)
	ConsoleDeleteAccount(email string) error
	ConsoleKeys(account string) ([]map[string]any, error)
	ConsoleCreateKey(account string) (map[string]any, error)
	ConsoleDeleteKey(account, keyID string) error
	ConsoleCredentials(account, keyID string) ([]byte, string, error)
}

// ConsoleIAMCredentials is the contract for the IAM Credentials page.
// Adapter errors carry a StatusCode() so the console handler can map them
// into GCP-style error bodies; the service package defines that error type.
type ConsoleIAMCredentials interface {
	// ConsoleAccessToken issues an access token through the metadata
	// sign path. The email must be non-empty (adapter-side 400).
	// Returns {accessToken, expireTime}.
	ConsoleAccessToken(email string) (map[string]any, error)
	// ConsoleIDToken issues an ID token. The email and audience must be
	// non-empty (adapter-side 400). Returns {token, claims} where claims
	// is the decoded JWT payload (iss, sub, aud, exp, iat, email,
	// email_verified).
	ConsoleIDToken(email, audience string, includeEmail bool) (map[string]any, error)
}

// ConsoleMetadata is the contract for the metadata page: project
// identity, service-account tokens, and the JWT signing key set.
type ConsoleMetadata interface {
	ConsoleStatus() map[string]any
	ConsoleAccessToken() map[string]any
	ConsoleIDToken(audience, sub, email string) (string, map[string]any, error)
	ConsoleJWKS() map[string]any
}

// ConsoleGemini is the contract for the Gemini page. Gemini is a
// config-driven fixture service: it holds no state, so the page renders
// the status card only.
type ConsoleGemini interface {
	ConsoleStatus() map[string]any
}

// Service is the console HTTP handler.
type Service struct {
	store   state.Store
	opts    Options
	tmpls   *template.Template
	staticH http.Handler
	pages   []page // ordered sidebar entries
}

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

func New(store state.Store, opts Options) (*Service, error) {
	t, err := template.New("").ParseFS(tmplFS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, fmt.Errorf("static fs: %w", err)
	}
	s := &Service{
		store:   store,
		opts:    opts,
		tmpls:   t,
		staticH: http.StripPrefix("/console/static/", http.FileServer(http.FS(sub))),
	}
	s.pages = []page{
		{ID: "logging", HealthName: "logging", Label: "Cloud Logging", Href: "/console/logging", Icon: "receipt_long", Endpoint: "/v2/entries:*", Enabled: opts.Logging != nil},
		{ID: "storage", HealthName: "storage", Label: "Cloud Storage", Href: "/console/storage", Icon: "folder", Endpoint: "/storage/v1/b", Enabled: opts.Storage != nil},
		{ID: "pubsub", HealthName: "pubsub", Label: "Pub/Sub", Href: "/console/pubsub", Icon: "swap_horiz", Endpoint: "/v1/projects/*/topics, gRPC", Enabled: opts.PubSub != nil},
		{ID: "firestore", HealthName: "firestore", Label: "Firestore", Href: "/console/firestore", Icon: "database", Endpoint: "gRPC (firestore.v1)", Enabled: opts.Firestore != nil},
		{ID: "secrets", HealthName: "secretmanager", Label: "Secret Manager", Href: "/console/secrets", Icon: "lock", Endpoint: "/v1/projects/*/secrets", Enabled: opts.Secrets != nil},
		{ID: "tasks", HealthName: "tasks", Label: "Cloud Tasks", Href: "/console/tasks", Icon: "task_alt", Endpoint: "/v2/projects/*/queues", Enabled: opts.Tasks != nil},
		{ID: "scheduler", HealthName: "scheduler", Label: "Cloud Scheduler", Href: "/console/scheduler", Icon: "schedule", Endpoint: "/v1/projects/*/jobs", Enabled: opts.Scheduler != nil},
		{ID: "kms", HealthName: "kms", Label: "Cloud KMS", Href: "/console/kms", Icon: "vpn_key", Endpoint: "/v1/projects/*/keyRings", Enabled: opts.KMS != nil},
		{ID: "monitoring", HealthName: "monitoring", Label: "Cloud Monitoring", Href: "/console/monitoring", Icon: "show_chart", Endpoint: "/v3/projects/*/timeSeries", Enabled: opts.Monitoring != nil},
		{ID: "bigquery", HealthName: "bigquery", Label: "BigQuery", Href: "/console/bigquery", Icon: "table_chart", Endpoint: "/bigquery/v2/projects/*", Enabled: opts.BigQuery != nil},
		{ID: "cloudsql", HealthName: "cloudsql", Label: "Cloud SQL", Href: "/console/cloudsql", Icon: "storage", Endpoint: "/sql/v1beta4 + pg wire", Enabled: opts.CloudSQL != nil},
		{ID: "serviceusage", HealthName: "serviceusage", Label: "Service Usage", Href: "/console/serviceusage", Icon: "api", Endpoint: "/v1/projects/*/services", Enabled: opts.ServiceUsage != nil},
		{ID: workflowsPageID, HealthName: workflowsPageID, Label: "Workflows", Href: "/console/workflows", Icon: "account_tree", Endpoint: "/v1/projects/*/locations/*/workflows", Enabled: opts.Workflows != nil},
		{ID: cloudbuildPageID, HealthName: cloudbuildPageID, Label: "Cloud Build", Href: "/console/" + cloudbuildPageID, Icon: "build", Endpoint: "/v1/projects/*/builds", Enabled: opts.CloudBuild != nil},
		{ID: "cloudrun", HealthName: "cloudrun", Label: "Cloud Run", Href: "/console/cloudrun", Icon: "rocket_launch", Endpoint: "/v2/projects/*/services", Enabled: opts.CloudRun != nil},
		{ID: "functions", HealthName: "functions", Label: "Cloud Functions", Href: "/console/functions", Icon: "functions", Endpoint: "/v2/projects/*/functions", Enabled: opts.Functions != nil},
		{ID: "memorystore", HealthName: "memorystore", Label: "Memorystore", Href: "/console/memorystore", Icon: "memory", Endpoint: "Redis on its own port", Enabled: opts.Memorystore != nil},
		{ID: bigtableID, HealthName: bigtableID, Label: "Bigtable", Href: "/console/" + bigtableID, Icon: "view_module", Endpoint: "gRPC (bigtable.v2)", Enabled: opts.Bigtable != nil},
		{ID: spannerPageID, HealthName: spannerPageID, Label: "Spanner", Href: "/console/spanner", Icon: "hub", Endpoint: "gRPC (spanner.v1)", Enabled: opts.Spanner != nil},
		{ID: iamadminPageID, HealthName: "iamadmin", Label: "IAM Admin", Href: "/console/iamadmin", Icon: "key", Endpoint: "/v1/projects/*/serviceAccounts", Enabled: opts.IAMAdmin != nil},
		{ID: iamcredentialsPageID, HealthName: "iamcredentials", Label: "IAM Credentials", Href: "/console/iamcredentials", Icon: iconToken, Endpoint: "/v1/projects/-/serviceAccounts/*:generate*Token", Enabled: opts.IAMCredentials != nil},
		{ID: metadataPageID, HealthName: metadataPageID, Label: "Metadata", Href: "/console/metadata", Icon: "cloud", Endpoint: "/computeMetadata/v1", Enabled: opts.Metadata != nil},
		{ID: geminiPageID, HealthName: geminiPageID, Label: "Gemini", Href: "/console/gemini", Icon: "auto_awesome", Endpoint: "/v1beta/models/* (fixture)", Enabled: opts.Gemini != nil},
	}
	for i := range s.pages {
		e, ok := supportTable[s.pages[i].ID]
		if !ok {
			return nil, fmt.Errorf("console: no support entry for page %q", s.pages[i].ID)
		}
		s.pages[i].Support = e.Level
		s.pages[i].Note = e.Note
		s.pages[i].EnvVar = e.EnvVar
	}
	return s, nil
}

// Register mounts the console handlers onto mux. The root path /console
// serves the landing page; per-service pages are at /console/<service>,
// and JSON endpoints at /console/api/<service>/...
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("/console", s.handleIndex)
	mux.HandleFunc("/console/", s.routePage)
	mux.Handle("/console/static/", s.staticH)
	mux.HandleFunc("/console/api/", s.routeAPI)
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

// routePage dispatches /console/<service> to the per-service handler.
func (s *Service) routePage(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/")
	if rest == "" {
		s.handleIndex(w, r)
		return
	}
	// Strip any deeper path segments — pages are single-level; deeper
	// navigation happens via query strings (?bucket=, ?topic=, etc.).
	id := rest
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		id = rest[:i]
	}
	handler, ok := s.pageHandler(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	handler(w, r)
}

// routeAPI dispatches /console/api/<service>/... to per-service JSON
// handlers. The remaining segments are passed to the handler unchanged.
func (s *Service) routeAPI(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/")
	if rest == "" {
		http.NotFound(w, r)
		return
	}
	id := rest
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		id = rest[:i]
	}
	handler, ok := s.apiHandler(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	handler(w, r)
}

// render executes the layout template with the given page content and
// data. activeID matches one of the pages on the sidebar; pageScript is
// inlined into a <script> tag at the foot of the layout.
func (s *Service) render(w http.ResponseWriter, contentTmpl, title, activeID string, data map[string]any) {
	nav := make([]map[string]any, 0, len(s.pages))
	nav = append(nav, map[string]any{
		labelKey: "Overview",
		hrefKey:  "/console",
		"Icon":   "dashboard",
		"Active": activeID == "",
	})
	for _, p := range s.pages {
		if !p.Enabled {
			continue
		}
		nav = append(nav, map[string]any{
			labelKey: p.Label,
			hrefKey:  p.Href,
			"Icon":   p.Icon,
			"Active": p.ID == activeID,
		})
	}
	if data == nil {
		data = map[string]any{}
	}
	data["Title"] = title
	data["Version"] = s.opts.Version
	data["Commit"] = s.opts.Commit
	data["Nav"] = nav
	if _, ok := data[pageScriptKey]; !ok {
		data[pageScriptKey] = template.JS("")
	}

	// We clone the parsed set and reparse just the requested page on top
	// so its `{{define "content"}}` wins. Cloning keeps requests
	// independent and avoids the all-templates-share-one-name pitfall.
	clone, err := s.tmpls.Clone()
	if err != nil {
		http.Error(w, "template clone: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if _, err := clone.ParseFS(tmplFS, "templates/"+contentTmpl); err != nil {
		http.Error(w, "template parse: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := clone.ExecuteTemplate(w, "layout", data); err != nil {
		// Headers already sent; log to stderr via the standard error path.
		fmt.Fprintf(w, "\n<!-- template error: %v -->\n", err)
	}
}
