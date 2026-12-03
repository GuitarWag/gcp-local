package cloudrun

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Jobs/operations dispatch under /v2/projects/{p}/locations/{loc}/operations.
// The list path serves the union of job and function operations for the
// location. The get path serves a job operation when its record exists in the
// jobs operations namespace and otherwise defers to the functions operation
// handler, so functions keep their own ops undisturbed. Delete removes a
// jobs operation; waiting polls until the operation reports done.
func (s *Service) jobsOperationsHandleV2(w http.ResponseWriter, r *http.Request, parts []string) bool {
	project, loc := parts[1], parts[3]
	if len(parts) == 5 {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.jobsOperationsList(w, project, loc)
		return true
	}
	if len(parts) == 6 {
		head := parts[5]
		if i := strings.Index(head, ":"); i >= 0 {
			id, verb := head[:i], head[i+1:]
			if verb == "wait" && r.Method == http.MethodPost {
				s.jobsOperationsWait(w, r, project, loc, id)
				return true
			}
			return false
		}
		switch r.Method {
		case http.MethodGet:
			s.jobsOperationsGet(w, project, loc, parts[5])
			return true
		case http.MethodDelete:
			s.jobsOperationsDelete(w, project, loc, parts[5])
			return true
		case http.MethodPost:
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	return false
}

// jobsOperationsList serves the union of job and functions operations,
// sorted by creation time descending.
func (s *Service) jobsOperationsList(w http.ResponseWriter, project, loc string) {
	ops := s.listJobsOperations(project, loc)
	writeJSON(w, http.StatusOK, map[string]any{"operations": ops})
}

// jobsOperationsGet serves one operation. Job operations are served from the
// jobs namespace; anything else falls through to the functions operations
// handler, so the functions ops are served by the same code path.
func (s *Service) jobsOperationsGet(w http.ResponseWriter, project, loc, opID string) {
	key := jobsOperationKey(project, loc, opID)
	if s.getJobsOperation(w, key) {
		return
	}
	s.getFunctionOperation(w, project, loc, opID)
}

// jobsOperationsDelete removes one jobs operation. Functions operations are
// write-once and stay in place.
func (s *Service) jobsOperationsDelete(w http.ResponseWriter, project, loc, opID string) {
	key := jobsOperationKey(project, loc, opID)
	if err := s.deleteJobsOperation(key); err != nil {
		writeGCPError(w, http.StatusNotFound, 5, fmt.Sprintf("Operation %s not found.", key))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":     key,
		"done":     true,
		"response": map[string]any{"@type": emptyResponseType},
	})
}

// jobsOperationsWait polls the operation until it reports done or the timeout
// lapses, then returns the stored operation (best-effort).
func (s *Service) jobsOperationsWait(w http.ResponseWriter, r *http.Request, project, loc, opID string) {
	key := jobsOperationKey(project, loc, opID)
	if _, err := s.store.Get(nsJobOperations, key); err != nil {
		writeGCPError(w, http.StatusNotFound, 5, fmt.Sprintf("Operation %s not found.", key))
		return
	}
	var body struct {
		Timeout *string `json:"timeout"`
	}
	err := json.NewDecoder(r.Body).Decode(&body)
	if err != nil {
		if errors.Is(err, io.EOF) {
			body.Timeout = nil
		} else {
			writeGCPError(w, http.StatusBadRequest, 3, "invalid json")
			return
		}
	}
	timeout := 30 * time.Second
	if body.Timeout != nil && *body.Timeout != "" {
		d, err := time.ParseDuration(*body.Timeout)
		if err != nil {
			writeGCPError(w, http.StatusBadRequest, 3, fmt.Sprintf("invalid timeout %q", *body.Timeout))
			return
		}
		if d <= 0 {
			writeGCPError(w, http.StatusBadRequest, 3, "timeout must be positive")
			return
		}
		timeout = d
	}
	deadline := time.Now().Add(timeout)
	for {
		op := s.loadJobsOperation(key)
		if op == nil {
			writeGCPError(w, http.StatusNotFound, 5, fmt.Sprintf("Operation %s not found.", key))
			return
		}
		if op.Done {
			data, _ := json.Marshal(op)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
		if time.Now().After(deadline) {
			data, _ := json.Marshal(op)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
