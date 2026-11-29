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

// NamespaceExecutions is the state.Store namespace for execution records,
// keyed by the full execution resource name. It is exported because the
// gateway /admin/reset list needs it.
const NamespaceExecutions = "workflows/executions"

// maxArgumentBytes is the real workflowexecutions:v1 limit on the
// argument field (32KB).
const maxArgumentBytes = 32 * 1024

// executionHTTPTimeout bounds each HTTP call the interpreter makes, so
// every run terminates.
const executionHTTPTimeout = 10 * time.Second

// Page-size caps from the real workflowexecutions:v1 surface: 1000 for
// BASIC, 100 for FULL, 100 by default.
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

// Execution is the wire record of one execution. SourceContents is copied
// at create time and persisted with the record so the runner can evaluate
// the pinned snapshot; it is never echoed on the REST surface.
type Execution struct {
	Name               string            `json:"name"`
	State              string            `json:"state"`
	Argument           string            `json:"argument,omitempty"`
	Result             string            `json:"result,omitempty"`
	Error              *ExecutionError   `json:"error,omitempty"`
	CreateTime         time.Time         `json:"createTime"`
	StartTime          time.Time         `json:"startTime"`
	EndTime            *time.Time        `json:"endTime,omitempty"`
	Duration           string            `json:"duration,omitempty"`
	WorkflowRevisionID string            `json:"workflowRevisionId"`
	Labels             map[string]string `json:"labels,omitempty"`
	CallLogLevel       string            `json:"callLogLevel,omitempty"`
	SourceContents     string            `json:"sourceContents,omitempty"`
}

// ExecutionError mirrors the real Error resource (payload + optional
// context). Payload is a JSON string naming the cause.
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

// executionListToken encodes the pagination cursor for one execution: its
// startTime and name, base64'd so the token is opaque on the wire.
func executionListToken(e Execution) string {
	raw := e.StartTime.Format(time.RFC3339Nano) + "|" + e.Name
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// wireRecord returns the record with the internal snapshot stripped, so
// the response body stays at the real wire shape.
func wireRecord(rec *Execution) Execution {
	out := *rec
	out.SourceContents = ""
	return out
}

// basicRecord returns the BASIC view: only name, state, startTime, endTime,
// duration and workflowRevisionId.
func basicRecord(rec *Execution) Execution {
	return Execution{
		Name:               rec.Name,
		State:              rec.State,
		StartTime:          rec.StartTime,
		EndTime:            rec.EndTime,
		Duration:           rec.Duration,
		WorkflowRevisionID: rec.WorkflowRevisionID,
	}
}

// viewExecution returns the record as shown for the requested view.
func viewExecution(rec *Execution, view string) Execution {
	if view == "BASIC" {
		return basicRecord(rec)
	}
	return wireRecord(rec)
}

// readExecution loads one execution record. Missing records return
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

// parseExecutionArgument validates the request's argument field and
// returns the raw JSON string, the parsed value, and a bad-argument flag
// with its message. An absent argument is valid and yields nil.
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

// executionCollection routes POST (create) and GET (list) on
// .../workflows/{w}/executions. Anything else is a 405.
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

// handleExecutionItem routes GET on an execution item. Anything else is a 405.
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
	name := workflowName(project, loc, wfID)
	wfData, err := s.store.Get(NamespaceWorkflows, name)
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
		CreateTime:         now,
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

	source := []byte(wf.SourceContents)
	s.startRunner(rec.Name, source, parsedArg)

	// The state in the response is whatever the record holds at response
	// time; a fast workflow may already be terminal.
	stored, err := s.readExecution(rec.Name)
	if err != nil {
		// The record must exist; fall back to the record we just wrote.
		httpresp.JSON(w, http.StatusOK, wireRecord(rec))
		return
	}
	httpresp.JSON(w, http.StatusOK, wireRecord(stored))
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

// handleListExecutions implements GET .../executions?pageSize&pageToken&view.
func (s *Service) handleListExecutions(w http.ResponseWriter, r *http.Request, project, loc, wfID string) {
	prefix := fmt.Sprintf("projects/%s/locations/%s/workflows/%s/executions/", project, loc, wfID)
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
			if executionListToken(rec) == tok {
				items = items[i+1:]
				break
			}
		}
	}
	nextPageToken := ""
	if len(items) > pageSize {
		items = items[:pageSize]
		nextPageToken = executionListToken(items[len(items)-1])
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

// handleCancelExecution implements POST .../executions/{e}:cancel.
// The request body is ignored. An ACTIVE execution is marked CANCELLED with
// the error set; a terminal execution is returned unchanged (200, not an
// error); an unknown execution is a 404.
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
		now := time.Now().UTC()
		rec.State = stateCancelled
		rec.EndTime = &now
		rec.Duration = formatDuration(now.Sub(rec.StartTime))
		rec.Error = &ExecutionError{Payload: cancelErrorPayload()}
		rec.Result = ""
		if err := s.storeExecution(rec); err != nil {
			httpresp.Err(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	httpresp.JSON(w, http.StatusOK, wireRecord(rec))
}

// startRunner runs the pinned source snapshot in the background. The
// goroutine writes the terminal record through finishExecution, which is
// the single writer rule: ACTIVE is checked, then the terminal state is
// written under the service mutex.
func (s *Service) startRunner(name string, source []byte, argument any) {
	go func() {
		result, err := runSafely(source, argument, s.client)
		s.finishExecution(name, result, err)
	}()
}

// runSafely recovers a panic from the interpreter so one bad workflow
// cannot crash the emulator process.
func runSafely(source []byte, argument any, client *http.Client) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			result = nil
			err = fmt.Errorf("execution panicked: %v", r)
		}
	}()
	return Run(source, argument, client)
}

// finishExecution writes the terminal record under the service mutex. The
// first terminal write wins: a record that is already terminal is left
// alone — the cancel handler and the delete cascade each hold the same
// mutex, so nothing can sneak in between the check and the write.
func (s *Service) finishExecution(name string, result any, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, readErr := s.readExecution(name)
	if readErr != nil {
		return
	}
	if rec.State != stateActive {
		return
	}
	now := time.Now().UTC()
	rec.EndTime = &now
	rec.Duration = formatDuration(now.Sub(rec.StartTime))
	if err != nil {
		rec.State = stateFailed
		rec.Error = &ExecutionError{Payload: failErrorPayload(err.Error())}
	} else {
		rec.State = stateSucceeded
		if result != nil {
			data, merr := json.Marshal(result)
			if merr != nil {
				rec.State = stateFailed
				rec.Error = &ExecutionError{Payload: failErrorPayload(merr.Error())}
			} else {
				rec.Result = string(data)
			}
		}
	}
	_ = s.storeExecution(rec)
}

// deleteWorkflowExecutions runs the bare-DELETE cascade: ACTIVE executions
// of the workflow are marked CANCELLED, then all execution records of the
// workflow are deleted. Returns no response; the caller proceeds to the
// CRUD delete.
func (s *Service) deleteWorkflowExecutions(project, loc, wfID string) {
	prefix := fmt.Sprintf("projects/%s/locations/%s/workflows/%s/executions/", project, loc, wfID)
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.store.List(NamespaceExecutions, prefix)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for key, data := range all {
		var rec Execution
		if json.Unmarshal(data, &rec) != nil {
			continue
		}
		if rec.State == stateActive {
			rec.State = stateCancelled
			rec.EndTime = &now
			rec.Duration = formatDuration(now.Sub(rec.StartTime))
			rec.Error = &ExecutionError{Payload: cancelErrorPayload()}
			rec.Result = ""
			nd, err := json.Marshal(rec)
			if err == nil {
				_ = s.store.Put(NamespaceExecutions, key, nd)
			}
		}
		_ = s.store.Delete(NamespaceExecutions, key)
	}
}

// stopExecutions marks every ACTIVE execution CANCELLED. This is the
// shutdown-time effect; the runner goroutine itself cannot be interrupted
// (Run has no context), but its terminal write no-ops once the record is
// not ACTIVE.
func (s *Service) stopExecutions() {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.store.List(NamespaceExecutions, "")
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for key, data := range all {
		var rec Execution
		if json.Unmarshal(data, &rec) != nil {
			continue
		}
		if rec.State != stateActive {
			continue
		}
		rec.State = stateCancelled
		rec.EndTime = &now
		rec.Duration = formatDuration(now.Sub(rec.StartTime))
		rec.Error = &ExecutionError{Payload: cancelErrorPayload()}
		rec.Result = ""
		nd, err := json.Marshal(rec)
		if err == nil {
			_ = s.store.Put(NamespaceExecutions, key, nd)
		}
	}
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

// failErrorPayload renders the JSON string naming the cause.
func failErrorPayload(cause string) string {
	data, _ := json.Marshal(map[string]any{
		"tags":    []string{"ExecutionError"},
		"message": cause,
	})
	return string(data)
}

// cancelErrorPayload renders the JSON string for a CANCELLED record.
func cancelErrorPayload() string {
	data, _ := json.Marshal(map[string]any{
		"tags":    []string{"Cancelled"},
		"message": "execution cancelled",
	})
	return string(data)
}
