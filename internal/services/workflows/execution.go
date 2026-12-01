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

// NamespaceExecutions is the store namespace for execution records. Wave 3
// adds it to the /admin/reset list and routes the execution paths; the
// constant lives here next to the execution code.
const NamespaceExecutions = "workflows/executions"

// maxArgumentBytes is the real workflowexecutions limit on the argument
// string (32KB).
const maxArgumentBytes = 32 * 1024

// maxPageSizeBasic and maxPageSizeFull are the real v1 page-size caps: 1000
// for the BASIC view, 100 for the FULL view.
const (
	maxPageSizeBasic = 1000
	maxPageSizeFull  = 100
)

const (
	stateActive    = "ACTIVE"
	stateSucceeded = "SUCCEEDED"
	stateFailed    = "FAILED"
	stateCancelled = "CANCELLED"
)

// executionSeq mints execution ids: zero-padded sequence plus a random
// suffix, unique within a process lifetime.
var executionSeq atomic.Int64

// mintExecutionID returns a unique execution id.
func mintExecutionID() string {
	return fmt.Sprintf("%06d-%s", executionSeq.Add(1), randomSuffix(6))
}

// executionName builds the resource name of an execution.
func executionName(project, loc, wfID, exeID string) string {
	return fmt.Sprintf("projects/%s/locations/%s/workflows/%s/executions/%s", project, loc, wfID, exeID)
}

// executionPrefix builds the list prefix of every execution of a workflow.
func executionPrefix(project, loc, wfID string) string {
	return fmt.Sprintf("projects/%s/locations/%s/workflows/%s/executions/", project, loc, wfID)
}

// ExecutionError is the error object of a terminal execution. The payload is
// a JSON string; the context is empty.
type ExecutionError struct {
	Payload string `json:"payload"`
	Context string `json:"context,omitempty"`
}

// Execution mirrors the workflowexecutions.googleapis.com/v1 Execution
// resource. Input fields (argument, labels, callLogLevel,
// executionHistoryLevel, disableConcurrencyQuotaOverflowBuffering) are
// accepted and echoed; everything else is server-owned.
type Execution struct {
	Name                                     string            `json:"name"`
	State                                    string            `json:"state"`
	Argument                                 string            `json:"argument,omitempty"`
	Result                                   string            `json:"result,omitempty"`
	Error                                    *ExecutionError   `json:"error,omitempty"`
	CreateTime                               time.Time         `json:"createTime"`
	StartTime                                time.Time         `json:"startTime"`
	EndTime                                  *time.Time        `json:"endTime,omitempty"`
	Duration                                 string            `json:"duration,omitempty"`
	WorkflowRevisionID                       string            `json:"workflowRevisionId"`
	Labels                                   map[string]string `json:"labels,omitempty"`
	CallLogLevel                             string            `json:"callLogLevel,omitempty"`
	ExecutionHistoryLevel                    string            `json:"executionHistoryLevel,omitempty"`
	DisableConcurrencyQuotaOverflowBuffering bool              `json:"disableConcurrencyQuotaOverflowBuffering,omitempty"`
}

// basicExecution is the BASIC view projection: the only fields the BASIC
// view carries, in spec order.
type basicExecution struct {
	Name               string     `json:"name"`
	StartTime          time.Time  `json:"startTime"`
	EndTime            *time.Time `json:"endTime,omitempty"`
	Duration           string     `json:"duration,omitempty"`
	State              string     `json:"state"`
	WorkflowRevisionID string     `json:"workflowRevisionId"`
}

func basicExecutionOf(exe Execution) basicExecution {
	return basicExecution{
		Name:               exe.Name,
		StartTime:          exe.StartTime,
		EndTime:            exe.EndTime,
		Duration:           exe.Duration,
		State:              exe.State,
		WorkflowRevisionID: exe.WorkflowRevisionID,
	}
}

// executionToken encodes the pagination cursor for one execution: its
// startTime and name, base64'd so the token is opaque on the wire.
func executionToken(exe Execution) string {
	raw := exe.StartTime.Format(time.RFC3339Nano) + "|" + exe.Name
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// executionErrorPayload builds the JSON payload string for a terminal
// state: tags, message, and an optional HTTP status code.
func executionErrorPayload(tags []string, message string, code *int) string {
	payload := map[string]any{"tags": tags, "message": message}
	if code != nil {
		payload["code"] = *code
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return `{"tags":["ExecutionError"],"message":"execution failed"}`
	}
	return string(data)
}

// errorPayload renders any runner failure as the payload string: a
// stepError keeps its tags and code, everything else degrades to
// ExecutionError.
func errorPayload(err error) string {
	var se *stepError
	if errors.As(err, &se) {
		return executionErrorPayload(se.tags, se.message, se.code)
	}
	return executionErrorPayload([]string{"ExecutionError"}, err.Error(), nil)
}

// cancelPayload builds the CANCELLED payload string.
func cancelPayload() string {
	return executionErrorPayload([]string{"Cancelled"}, "execution cancelled", nil)
}

// writeTerminal stamps the given terminal state onto the stored record of
// name (first-terminal-write-wins: only ACTIVE records change), persists
// it, and reports whether it wrote. It is the single terminal-write path
// for the cancel handler, the delete cascade, stopRunners and the runner.
func (s *Service) writeTerminal(name, target string, result any, payload *ExecutionError) bool {
	s.execMu.Lock()
	defer s.execMu.Unlock()
	data, err := s.store.Get(NamespaceExecutions, name)
	if err != nil {
		return false
	}
	var cur Execution
	if err := json.Unmarshal(data, &cur); err != nil {
		return false
	}
	if cur.State != stateActive {
		return false
	}
	now := time.Now().UTC()
	cur.State = target
	cur.EndTime = &now
	cur.Duration = now.Sub(cur.StartTime).Round(time.Millisecond).String()
	if target == stateSucceeded {
		if result != nil {
			data, err := json.Marshal(result)
			if err == nil {
				cur.Result = string(data)
			}
		}
	} else {
		cur.Error = payload
	}
	out, err := json.Marshal(cur)
	if err != nil {
		return false
	}
	if err := s.store.Put(NamespaceExecutions, name, out); err != nil {
		return false
	}
	return true
}

// handleCreateExecution implements POST .../executions. The body is an
// Execution; argument, labels, callLogLevel, executionHistoryLevel and
// disableConcurrencyQuotaOverflowBuffering are accepted and echoed. The
// record is stored ACTIVE with the source snapshot pinned and the runner
// goroutine started before the response returns.
func (s *Service) handleCreateExecution(w http.ResponseWriter, r *http.Request, project, loc, wfID string) {
	wfName := workflowName(project, loc, wfID)
	data, err := s.store.Get(NamespaceWorkflows, wfName)
	if errors.Is(err, state.ErrNotFound) {
		httpresp.Err(w, http.StatusNotFound, "workflow not found")
		return
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	var wf Workflow
	if err := json.Unmarshal(data, &wf); err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	var in Execution
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpresp.Err(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Argument == "" {
		httpresp.Err(w, http.StatusBadRequest, "argument is required and must be valid JSON (max 32KB)")
		return
	}
	if len(in.Argument) > maxArgumentBytes {
		httpresp.Err(w, http.StatusBadRequest, "argument exceeds the 32KB limit")
		return
	}
	var params any
	if err := json.Unmarshal([]byte(in.Argument), &params); err != nil {
		httpresp.Err(w, http.StatusBadRequest, "argument is not valid JSON")
		return
	}
	now := time.Now().UTC()
	exe := Execution{
		Name:                                     executionName(project, loc, wfID, mintExecutionID()),
		State:                                    stateActive,
		Argument:                                 in.Argument,
		CreateTime:                               now,
		StartTime:                                now,
		WorkflowRevisionID:                       wf.RevisionID,
		Labels:                                   in.Labels,
		CallLogLevel:                             in.CallLogLevel,
		ExecutionHistoryLevel:                    in.ExecutionHistoryLevel,
		DisableConcurrencyQuotaOverflowBuffering: in.DisableConcurrencyQuotaOverflowBuffering,
	}
	out, err := json.Marshal(exe)
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.Put(NamespaceExecutions, exe.Name, out); err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.startExecutionRunner(exe, wf.SourceContents)
	httpresp.JSON(w, http.StatusOK, exe)
}

// handleGetExecution implements GET .../executions/{e}?view=BASIC|FULL.
// Default view is FULL.
func (s *Service) handleGetExecution(w http.ResponseWriter, r *http.Request, project, loc, wfID, exeID string) {
	name := executionName(project, loc, wfID, exeID)
	data, err := s.store.Get(NamespaceExecutions, name)
	if errors.Is(err, state.ErrNotFound) {
		httpresp.Err(w, http.StatusNotFound, "execution not found")
		return
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	var exe Execution
	if err := json.Unmarshal(data, &exe); err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	if strings.ToUpper(r.URL.Query().Get("view")) == "BASIC" {
		httpresp.JSON(w, http.StatusOK, basicExecutionOf(exe))
		return
	}
	httpresp.JSON(w, http.StatusOK, exe)
}

// handleListExecutions implements GET .../executions?pageSize&pageToken&view.
// Default view is BASIC, order newest startTime first, pageSize defaults to
// 100 and coerces down above 1000 (BASIC) / 100 (FULL); the last page carries
// no nextPageToken.
func (s *Service) handleListExecutions(w http.ResponseWriter, r *http.Request, project, loc, wfID string) {
	wfName := workflowName(project, loc, wfID)
	if _, err := s.store.Get(NamespaceWorkflows, wfName); errors.Is(err, state.ErrNotFound) {
		httpresp.Err(w, http.StatusNotFound, "workflow not found")
		return
	} else if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	prefix := executionPrefix(project, loc, wfID)
	all, err := s.store.List(NamespaceExecutions, prefix)
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := []Execution{}
	for _, v := range all {
		var exe Execution
		if json.Unmarshal(v, &exe) == nil {
			items = append(items, exe)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].StartTime.Equal(items[j].StartTime) {
			return items[i].StartTime.After(items[j].StartTime)
		}
		return items[i].Name > items[j].Name
	})
	if tok := r.URL.Query().Get("pageToken"); tok != "" {
		for i, exe := range items {
			if executionToken(exe) == tok {
				items = items[i+1:]
				break
			}
		}
	}
	full := strings.ToUpper(r.URL.Query().Get("view")) == "FULL"
	maxPageSize := maxPageSizeBasic
	if full {
		maxPageSize = maxPageSizeFull
	}
	pageSize := 100
	if ps := r.URL.Query().Get("pageSize"); ps != "" {
		if n, err := strconv.Atoi(ps); err == nil && n > 0 {
			pageSize = n
		}
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}
	nextPageToken := ""
	if len(items) > pageSize {
		items = items[:pageSize]
		nextPageToken = executionToken(items[len(items)-1])
	}
	if !full {
		projected := make([]basicExecution, len(items))
		for i := range items {
			projected[i] = basicExecutionOf(items[i])
		}
		httpresp.JSON(w, http.StatusOK, struct {
			Executions    []basicExecution `json:"executions"`
			NextPageToken string           `json:"nextPageToken,omitempty"`
		}{Executions: projected, NextPageToken: nextPageToken})
		return
	}
	httpresp.JSON(w, http.StatusOK, struct {
		Executions    []Execution `json:"executions"`
		NextPageToken string      `json:"nextPageToken,omitempty"`
	}{Executions: items, NextPageToken: nextPageToken})
}

// handleCancelExecution implements POST .../executions/{e}:cancel. The empty
// body is ignored. On an ACTIVE execution the record is written CANCELLED
// with the Cancelled payload; on a terminal execution the record is
// unchanged. Unknown executions are 404.
func (s *Service) handleCancelExecution(w http.ResponseWriter, _ *http.Request, project, loc, wfID, exeID string) {
	name := executionName(project, loc, wfID, exeID)
	if _, err := s.store.Get(NamespaceExecutions, name); errors.Is(err, state.ErrNotFound) {
		httpresp.Err(w, http.StatusNotFound, "execution not found")
		return
	} else if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeTerminal(name, stateCancelled, nil, &ExecutionError{Payload: cancelPayload()})
	data, err := s.store.Get(NamespaceExecutions, name)
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	var exe Execution
	if err := json.Unmarshal(data, &exe); err != nil {
		httpresp.Err(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpresp.JSON(w, http.StatusOK, exe)
}

// deleteExecutionsCascade cancels every ACTIVE execution of the workflow and
// deletes all of its execution records. A finishing run that wrote first is
// left as-is for the delete to reason about; the cancel never overwrites a
// terminal record.
func (s *Service) deleteExecutionsCascade(project, loc, wfID string) {
	prefix := executionPrefix(project, loc, wfID)
	all, err := s.store.List(NamespaceExecutions, prefix)
	if err != nil {
		return
	}
	for key := range all {
		s.writeTerminal(key, stateCancelled, nil, &ExecutionError{Payload: cancelPayload()})
		s.store.Delete(NamespaceExecutions, key)
	}
}
