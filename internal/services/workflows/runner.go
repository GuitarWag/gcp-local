package workflows

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// startRunner runs the pinned source snapshot in the background. The
// goroutine writes the terminal record through finishExecution.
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

// cancelRecord marks rec CANCELLED under the held mutex and writes it back.
// The caller decides whether a store failure is fatal or ignored.
func (s *Service) cancelRecord(rec *Execution, now time.Time) error {
	rec.State = stateCancelled
	rec.EndTime = &now
	rec.Duration = formatDuration(now.Sub(rec.StartTime))
	rec.Error = &ExecutionError{Payload: cancelErrorPayload()}
	rec.Result = ""
	return s.storeExecution(rec)
}

// finishExecution writes the terminal record under the service mutex; the
// first terminal write wins (cancel, cascade and shutdown drain hold the same mutex).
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
	switch {
	case err != nil:
		rec.State = stateFailed
		rec.Error = &ExecutionError{Payload: failErrorPayload(err)}
	case result == nil:
		rec.State = stateSucceeded
	default:
		rec.State = stateSucceeded
		data, merr := json.Marshal(result)
		if merr != nil {
			rec.State = stateFailed
			rec.Error = &ExecutionError{Payload: failErrorPayload(merr)}
			break
		}
		rec.Result = string(data)
	}
	_ = s.storeExecution(rec)
}

// deleteWorkflowExecutions runs the bare-DELETE cascade: ACTIVE executions
// are marked CANCELLED, then every record of the workflow is deleted.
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
			_ = s.cancelRecord(&rec, now)
		}
		_ = s.store.Delete(NamespaceExecutions, key)
	}
}

// stopExecutions marks every ACTIVE execution CANCELLED at shutdown. The
// runner goroutine cannot be interrupted (Run has no context); its write
// no-ops once the record is not ACTIVE.
func (s *Service) stopExecutions() {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.store.List(NamespaceExecutions, "")
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for _, data := range all {
		var rec Execution
		if json.Unmarshal(data, &rec) != nil {
			continue
		}
		if rec.State != stateActive {
			continue
		}
		_ = s.cancelRecord(&rec, now)
	}
}

// failErrorPayload renders the JSON string naming the cause. A non-2xx
// HTTP response from a call step fails the execution as an HttpError and
// carries the status code; every other failure is a plain ExecutionError.
func failErrorPayload(err error) string {
	payload := map[string]any{
		"tags":    []string{"ExecutionError"},
		"message": err.Error(),
	}
	var httpErr *httpStatusError
	if errors.As(err, &httpErr) {
		payload["tags"] = []string{"HttpError"}
		payload["code"] = httpErr.status
	}
	data, _ := json.Marshal(payload)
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
