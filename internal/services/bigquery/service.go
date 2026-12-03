package bigquery

import (
	"crypto/sha1" //nolint:gosec // etag, not a security primitive
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/GuitarWag/gcp-local/internal/config"
	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/iam"
)

type Service struct {
	project  string
	db       *sql.DB
	iam      *iam.Store
	mu       sync.Mutex
	datasets map[string]*dataset
	tables   map[string]map[string]*table // datasetID -> tableID -> table
	models   map[string]map[string]*model
	routines map[string]map[string]*routine
	jobs     map[string]*jobRecord // jobID -> cached job resource + results
	jobOrder []string              // FIFO of jobIDs for cache eviction
}

func New(_ any, cfg *config.Config, iamStore *iam.Store) (*Service, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	return &Service{
		project:  cfg.Project,
		db:       db,
		iam:      iamStore,
		datasets: map[string]*dataset{},
		tables:   map[string]map[string]*table{},
		models:   map[string]map[string]*model{},
		routines: map[string]map[string]*routine{},
		jobs:     map[string]*jobRecord{},
	}, nil
}

func (s *Service) Name() string { return "bigquery" }

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("/bigquery/v2/projects/", s.dispatch)
}

func (s *Service) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *Service) dispatch(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/bigquery/v2/projects/")
	parts := strings.Split(rest, "/")
	// parts: project, datasets[, dsId[, tables[, tblId[, action]]]]
	// or:    project, queries  (jobs.query)
	// or:    project, jobs
	if len(parts) < 2 {
		http.NotFound(w, r)
		return
	}
	switch parts[1] {
	case "datasets":
		if len(parts) >= 4 {
			switch parts[3] {
			case "models":
				s.handleModels(w, r, parts)
				return
			case "routines":
				s.handleRoutines(w, r, parts)
				return
			}
		}
		s.handleDatasets(w, r, parts)
	case "serviceAccount":
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		s.getServiceAccount(w, r, parts[0])
	case "queries":
		if len(parts) == 3 {
			if r.Method != http.MethodGet {
				s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			s.queryResults(w, parts[2])
			return
		}
		s.handleQuery(w, r, parts[0])
	case "jobs":
		s.handleJobs(w, r, parts)
	default:
		http.NotFound(w, r)
	}
}

// recordEtag derives a deterministic hash of a resource record,
// mirroring the iam store's policy etag. Records must carry a zero
// Etag field so the digest is stable across updates.
func recordEtag(rec any) string {
	data, err := json.Marshal(rec)
	if err != nil {
		return ""
	}
	sum := sha1.Sum(data)
	return base64.StdEncoding.EncodeToString(sum[:8])
}

func (s *Service) writeJSON(w http.ResponseWriter, code int, v any) {
	httpresp.JSON(w, code, v)
}

func (s *Service) writeErr(w http.ResponseWriter, code int, msg string) {
	s.writeJSON(w, code, map[string]any{"error": map[string]any{"code": code, "message": msg}})
}
