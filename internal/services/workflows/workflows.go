package workflows

import (
	"net/http"
	"strings"
	"sync"

	"github.com/GuitarWag/gcp-local/internal/config"
	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

// State namespaces. The execution namespace lives in execution.go. They
// go into the /admin/reset namespace list, so they are exported.
const (
	NamespaceWorkflows  = "workflows/workflows"
	NamespaceOperations = "workflows/operations"
)

// Wire literals shared by the CRUD and operations handlers.
const (
	kindWorkflows   = "workflows"
	anyTypeKey      = "@type"
	anyTypeWorkflow = "type.googleapis.com/google.cloud.workflows.v1.Workflow"
	anyTypeEmpty    = "type.googleapis.com/google.protobuf.Empty"
)

// maxSourceBytes is the real workflows:v1 limit on sourceContents
// (128KB). Defined here because it is only used by the CRUD handlers.
const maxSourceBytes = 128 * 1024

// Service implements the workflows:v1 definition surface: workflow CRUD,
// the operations.get endpoint that the real LRO helpers poll, and the
// executions run/get/list/cancel handlers with the background runner.
// mu is the atomicity boundary for execution records: the runner goroutine
// and the cancel/delete/stop paths all write through it, and the first
// terminal write wins.
type Service struct {
	store   state.Store
	project string
	client  *http.Client

	mu sync.Mutex
}

func New(store state.Store, cfg *config.Config) (*Service, error) {
	return &Service{
		store:   store,
		project: cfg.Project,
		// Shared client for the runner; bounded per-call timeout so every
		// run terminates (the runner also caps total step executions).
		client: &http.Client{Timeout: executionHTTPTimeout},
	}, nil
}

func (s *Service) Name() string              { return kindWorkflows }
func (s *Service) Register(_ *http.ServeMux) {}
func (s *Service) Stop()                     { s.stopExecutions() }

// HandleV1 dispatches /v1/projects/{p}/locations/{l}/workflows/... and
// .../operations/... routes for workflows.googleapis.com/v1. It returns
// false when the path does not belong to this service, so later services
// keep dispatching. A matched collection or item with a wrong method is a
// 405, not a false.
//
// parts: [projects, p, locations, l, workflows|operations, ...]
func (s *Service) HandleV1(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 5 || parts[2] != "locations" {
		return false
	}
	switch parts[4] {
	case "workflows":
		return s.dispatchWorkflows(w, r, parts)
	case "operations":
		return s.dispatchOperations(w, r, parts)
	default:
		return false
	}
}

// dispatchWorkflows routes the workflow collection and item paths, plus
// .../workflows/{w}/executions[/{e}[:verb]]. Bare DELETE on a workflow runs
// the executions cascade before the CRUD delete proceeds.
func (s *Service) dispatchWorkflows(w http.ResponseWriter, r *http.Request, parts []string) bool {
	project, loc := parts[1], parts[3]
	switch len(parts) {
	case 5:
		s.workflowCollection(w, r, project, loc)
		return true
	case 6:
		if parts[5] == "" || strings.Contains(parts[5], ":") {
			// Colon-verbs belong to the gateway; leave them unclaimed.
			return false
		}
		if r.Method == http.MethodDelete {
			// Cancel/delete executions before the workflow record goes
			// away; the CRUD delete runs next.
			s.deleteWorkflowExecutions(project, loc, parts[5])
		}
		s.workflowItem(w, r, project, loc, parts[5])
		return true
	case 7:
		if parts[6] != "executions" {
			return false
		}
		s.executionCollection(w, r, project, loc, parts[5])
		return true
	case 8:
		if parts[6] != "executions" {
			return false
		}
		if idx := strings.LastIndex(parts[7], ":"); idx >= 0 {
			if !strings.HasSuffix(parts[7], ":cancel") {
				return false
			}
			s.handleCancelExecution(w, r, project, loc, parts[5], parts[7][:idx])
			return true
		}
		s.handleExecutionItem(w, r, project, loc, parts[5], parts[7])
		return true
	}
	return false
}

// dispatchOperations routes the operations item path. The collection
// (list operations) is not in the v1 surface, so deeper paths fall
// through unclaimed. An unknown operation id also falls through, so
// the cloudrun v1 service answers its own operations.
func (s *Service) dispatchOperations(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) != 6 || parts[5] == "" {
		return false
	}
	return s.operationGet(w, r, parts[1], parts[3], parts[5])
}

// workflowCollection handles POST (create) and GET (list) on
// .../locations/{l}/workflows.
func (s *Service) workflowCollection(w http.ResponseWriter, r *http.Request, project, loc string) {
	switch r.Method {
	case http.MethodPost:
		s.handleCreate(w, r, project, loc)
	case http.MethodGet:
		s.handleList(w, r, project, loc)
	default:
		httpresp.Err(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// workflowItem handles GET, PATCH and DELETE on .../workflows/{w}.
func (s *Service) workflowItem(w http.ResponseWriter, r *http.Request, project, loc, id string) {
	switch r.Method {
	case http.MethodGet:
		s.handleGet(w, project, loc, id)
	case http.MethodPatch:
		s.handlePatch(w, r, project, loc, id)
	case http.MethodDelete:
		s.handleDelete(w, r, project, loc, id)
	default:
		httpresp.Err(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
