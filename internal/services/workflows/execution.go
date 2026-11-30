package workflows

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

// NamespaceExecutions is the state.Store namespace for execution records.
// The key is the full execution resource name; it is exported because the
// gateway /admin/reset list needs it.
const NamespaceExecutions = "workflows/executions"

// maxArgumentBytes is the real workflowexecutions:v1 limit (32KB).
const maxArgumentBytes = 32 * 1024

// executionHTTPTimeout bounds each interpreter HTTP call.
const executionHTTPTimeout = 10 * time.Second

// Page-size caps from the real workflowexecutions:v1 surface.
const (
	maxPageSizeBasic = 1000
	maxPageSizeFull  = 100
	defaultPageSize  = 100
)

// Execution states.
const (
	stateActive    = "ACTIVE"
	stateSucceeded = "SUCCEEDED"
	stateFailed    = "FAILED"
	stateCancelled = "CANCELLED"
)

// Execution is the wire record of one execution. SourceContents is
// copied at create time and persisted with the record so the runner can
// evaluate the pinned snapshot; it is never echoed on the REST surface.
type Execution struct {
	Name               string            `json:"name"`
	State              string            `json:"state"`
	Argument           string            `json:"argument,omitempty"`
	Result             string            `json:"result,omitempty"`
	Error              *ExecutionError   `json:"error,omitempty"`
	CreateTime         *time.Time        `json:"createTime,omitempty"`
	StartTime          time.Time         `json:"startTime"`
	EndTime            *time.Time        `json:"endTime,omitempty"`
	Duration           string            `json:"duration,omitempty"`
	WorkflowRevisionID string            `json:"workflowRevisionId"`
	Labels             map[string]string `json:"labels,omitempty"`
	CallLogLevel       string            `json:"callLogLevel,omitempty"`
	SourceContents     string            `json:"sourceContents,omitempty"`
}

// ExecutionError mirrors the real Error resource.
type ExecutionError struct {
	Payload string `json:"payload"`
	Context string `json:"context,omitempty"`
}

// execSeq mints execution ids within a process lifetime.
var execSeq atomic.Int64

// executionName builds the full resource name of an execution.
func executionName(project, loc, wfID, execID string) string {
	return fmt.Sprintf("projects/%s/locations/%s/workflows/%s/executions/%s", project, loc, wfID, execID)
}

// viewExecution returns the record for the requested view. FULL strips
// the internal snapshot; BASIC returns only name, state, startTime, endTime,
// duration and workflowRevisionId.
func viewExecution(rec *Execution, view string) Execution {
	out := *rec
	out.SourceContents = ""
	if view != "BASIC" {
		return out
	}
	return Execution{
		Name:               rec.Name,
		State:              rec.State,
		StartTime:          rec.StartTime,
		EndTime:            rec.EndTime,
		Duration:           rec.Duration,
		WorkflowRevisionID: rec.WorkflowRevisionID,
	}
}

// readExecution loads one execution record; a missing record returns
// state.ErrNotFound.
func (s *Service) readExecution(name string) (*Execution, error) {
	data, err := s.store.Get(NamespaceExecutions, name)
	if err != nil {
		return nil, err
	}
	var rec Execution
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// storeExecution persists the record, including its pinned snapshot.
func (s *Service) storeExecution(rec *Execution) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return s.store.Put(NamespaceExecutions, rec.Name, data)
}

// parseExecutionArgument returns the raw JSON string and the parsed value;
// an absent argument is valid and yields nil.
func parseExecutionArgument(raw any) (jsonStr string, parsed any, bad bool, msg string) {
	switch v := raw.(type) {
	case nil:
		return "", nil, false, ""
	case string:
		if len(v) == 0 {
			return "", nil, false, ""
		}
		if len(v) > maxArgumentBytes {
			return "", nil, true, "argument exceeds the 32KB limit"
		}
		var parsed any
		if err := json.Unmarshal([]byte(v), &parsed); err != nil {
			return "", nil, true, "argument must be valid JSON"
		}
		return v, parsed, false, ""
	default:
		return "", nil, true, "argument must be a JSON string"
	}
}

// executionCollection routes POST and GET on .../workflows/{w}/executions.
func (s *Service) executionCollection(w http.ResponseWriter, r *http.Request, project, loc, wfID string) {
	switch r.Method {
	case http.MethodPost:
		s.handleCreateExecution(w, r, project, loc, wfID)
	case http.MethodGet:
		s.handleListExecutions(w, r, project, loc, wfID)
	default:
		httpresp.Err(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleExecutionItem routes GET on an execution item; others are a 405.
func (s *Service) handleExecutionItem(w http.ResponseWriter, r *http.Request, project, loc, wfID, execID string) {
	switch r.Method {
	case http.MethodGet:
		s.handleGetExecution(w, r, project, loc, wfID, execID)
	default:
		httpresp.Err(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleCreateExecution implements POST .../executions.
func (s *Service) handleCreateExecution(w http.ResponseWriter, r *http.Request, project, loc, wfID string) {
	wfData, err := s.store.Get(NamespaceWorkflows, workflowName(project, loc, wfID))
	if errors.Is(err, state.ErrNotFound) {
		httpresp.Err(w, http.StatusNotFound, "workflow not found")
		return
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	var wf Workflow
	if err := json.Unmarshal(wfData, &wf); err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}

	var body struct {
		Argument     any               `json:"argument"`
		Labels       map[string]string `json:"labels"`
		CallLogLevel string            `json:"callLogLevel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpresp.Err(w, http.StatusBadRequest, "invalid json")
		return
	}
	jsonStr, parsedArg, bad, msg := parseExecutionArgument(body.Argument)
	if bad {
		httpresp.Err(w, http.StatusBadRequest, msg)
		return
	}

	callLogLevel := body.CallLogLevel
	if callLogLevel == "" {
		callLogLevel = "CALL_LOG_LEVEL_UNSPECIFIED"
	}
	now := time.Now().UTC()
	rec := &Execution{
		Name:               executionName(project, loc, wfID, fmt.Sprintf("%012d", execSeq.Add(1))),
		State:              stateActive,
		Argument:           jsonStr,
		CreateTime:         &now,
		StartTime:          now,
		WorkflowRevisionID: wf.RevisionID,
		Labels:             body.Labels,
		CallLogLevel:       callLogLevel,
		SourceContents:     wf.SourceContents,
	}
	if err := s.storeExecution(rec); err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.startRunner(rec.Name, []byte(wf.SourceContents), parsedArg)

	// Re-read the record: a fast workflow may already be terminal.
	stored, err := s.readExecution(rec.Name)
	if err != nil {
		stored = rec
	}
	httpresp.JSON(w, http.StatusOK, viewExecution(stored, "FULL"))
}

// handleGetExecution implements GET .../executions/{e}?view=BASIC|FULL.
func (s *Service) handleGetExecution(w http.ResponseWriter, r *http.Request, project, loc, wfID, execID string) {
	name := executionName(project, loc, wfID, execID)
	rec, err := s.readExecution(name)
	if errors.Is(err, state.ErrNotFound) {
		httpresp.Err(w, http.StatusNotFound, "execution not found")
		return
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	view := r.URL.Query().Get("view")
	if view == "" {
		view = "FULL"
	}
	httpresp.JSON(w, http.StatusOK, viewExecution(rec, view))
}

// handleListExecutions implements GET .../executions?view&pageSize&pageToken.
func (s *Service) handleListExecutions(w http.ResponseWriter, r *http.Request, project, loc, wfID string) {
	if _, err := s.store.Get(NamespaceWorkflows, workflowName(project, loc, wfID)); errors.Is(err, state.ErrNotFound) {
		httpresp.Err(w, http.StatusNotFound, "workflow not found")
		return
	} else if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}

	view := r.URL.Query().Get("view")
	if view == "" {
		view = "BASIC"
	}
	maxSize := maxPageSizeBasic
	if view == "FULL" {
		maxSize = maxPageSizeFull
	}
	pageSize := defaultPageSize
	if ps := r.URL.Query().Get("pageSize"); ps != "" {
		if n, err := strconv.Atoi(ps); err == nil && n >= 1 {
			pageSize = n
		}
	}
	if pageSize > maxSize {
		pageSize = maxSize
	}

	prefix := fmt.Sprintf("projects/%s/locations/%s/workflows/%s/executions/", project, loc, wfID)
	all, err := s.store.List(NamespaceExecutions, prefix)
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := []Execution{}
	for _, data := range all {
		var rec Execution
		if json.Unmarshal(data, &rec) == nil {
			items = append(items, rec)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].StartTime.Equal(items[j].StartTime) {
			return items[i].StartTime.After(items[j].StartTime)
		}
		return items[i].Name > items[j].Name
	})
	if tok := r.URL.Query().Get("pageToken"); tok != "" {
		for i, rec := range items {
			raw := rec.StartTime.Format(time.RFC3339Nano) + "|" + rec.Name
			if base64.RawURLEncoding.EncodeToString([]byte(raw)) == tok {
				items = items[i+1:]
				break
			}
		}
	}
	nextPageToken := ""
	if len(items) > pageSize {
		items = items[:pageSize]
		last := items[len(items)-1]
		nextPageToken = base64.RawURLEncoding.EncodeToString([]byte(last.StartTime.Format(time.RFC3339Nano) + "|" + last.Name))
	}
	out := make([]Execution, 0, len(items))
	for i := range items {
		out = append(out, viewExecution(&items[i], view))
	}
	resp := struct {
		Executions    []Execution `json:"executions"`
		NextPageToken string      `json:"nextPageToken,omitempty"`
	}{Executions: out, NextPageToken: nextPageToken}
	httpresp.JSON(w, http.StatusOK, resp)
}

// handleCancelExecution implements POST .../executions/{e}:cancel. Active
// is marked CANCELLED; terminal is returned unchanged; unknown is 404.
func (s *Service) handleCancelExecution(w http.ResponseWriter, r *http.Request, project, loc, wfID, execID string) {
	if r.Method != http.MethodPost {
		httpresp.Err(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	name := executionName(project, loc, wfID, execID)
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.readExecution(name)
	if errors.Is(err, state.ErrNotFound) {
		httpresp.Err(w, http.StatusNotFound, "execution not found")
		return
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	if rec.State == stateActive {
		if err := s.cancelRecord(rec, time.Now().UTC()); err != nil {
			httpresp.Err(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	httpresp.JSON(w, http.StatusOK, viewExecution(rec, "FULL"))
}

// formatDuration renders a google-duration string ("0.512s", "1.5s").
func formatDuration(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	s := fmt.Sprintf("%.3f", d.Seconds())
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s + "s"
}
