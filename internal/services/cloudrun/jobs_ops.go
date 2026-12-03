package cloudrun

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// jobsOperations store the mutation/async operation record for a Job or
// Execution. Operations are keyed by projects/{p}/locations/{l}/operations/{id}.
// Metadata and response are Any-encoded resources (Job or Execution), matching
// the real run v2 API: the operation metadata IS the resource, with the @type
// field carrying the resource's Any type URL. There is no separate
// OperationMetadata message in this API.

// jobsOperation is the JSON shape of a stored jobs Operation. The pointer
// types keep omitempty working: a pending op has no response yet.
type jobsOperation struct {
	Name     string          `json:"name"`
	Done     bool            `json:"done"`
	Metadata *map[string]any `json:"metadata,omitempty"`
	Response *map[string]any `json:"response,omitempty"`
	Error    *operationError `json:"error,omitempty"`
}

func jobsOperationKey(project, loc, opID string) string {
	return fmt.Sprintf("projects/%s/locations/%s/operations/%s", project, loc, opID)
}

// jobsOperationFor builds one jobs Operation record. It does not persist it;
// call putJobsOperation for that. metadata and response are resource JSON
// views (the same shape the Job/Execution endpoints return); responseType is
// the matching Any type URL.
func jobsOperationFor(project, loc string, done bool, success bool, metadata map[string]any, response map[string]any, responseType string) jobsOperation {
	op := jobsOperation{
		Name: jobsOperationKey(project, loc, randomHexID()),
		Done: done,
	}
	if metadata != nil {
		meta := map[string]any{}
		for k, v := range metadata {
			meta[k] = v
		}
		meta["@type"] = responseType
		op.Metadata = &meta
	}
	if success && responseType != "" && response != nil {
		resp := map[string]any{}
		for k, v := range response {
			resp[k] = v
		}
		resp["@type"] = responseType
		op.Response = &resp
	}
	return op
}

func (s *Service) putJobsOperation(op *jobsOperation) error {
	data, err := json.Marshal(op)
	if err != nil {
		return err
	}
	return s.store.Put(nsJobOperations, op.Name, data)
}

// loadJobsOperation fetches the stored record.
func (s *Service) loadJobsOperation(name string) *jobsOperation {
	data, err := s.store.Get(nsJobOperations, name)
	if err != nil {
		return nil
	}
	var op jobsOperation
	if json.Unmarshal(data, &op) != nil {
		return nil
	}
	return &op
}

func (s *Service) storeJobsOperation(op *jobsOperation) error {
	return s.putJobsOperation(op)
}

// getJobsOperation serves one operation raw, or reports not found. The caller
// owns the response.
func (s *Service) getJobsOperation(w http.ResponseWriter, name string) bool {
	data, err := s.store.Get(nsJobOperations, name)
	if err != nil {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return true
}

// findJobsOperationsByTarget returns operations whose metadata resource is the
// named target (the job or execution).
func (s *Service) findJobsOperationsByTarget(target string) []jobsOperation {
	raw, _ := s.store.List(nsJobOperations, "")
	out := []jobsOperation{}
	for _, v := range raw {
		var op jobsOperation
		if json.Unmarshal(v, &op) != nil {
			continue
		}
		if op.Metadata != nil {
			if name, _ := (*op.Metadata)["name"].(string); name == target {
				out = append(out, op)
			}
		}
	}
	return out
}

// deleteJobsOperation removes one operation from the store.
func (s *Service) deleteJobsOperation(name string) error {
	return s.store.Delete(nsJobOperations, name)
}

// rpcStatusName maps a gRPC status code to its upper-snake name for the
// GCP error body's status field.
func rpcStatusName(code int) string {
	names := map[int]string{
		1:  "CANCELLED",
		2:  "UNKNOWN",
		3:  "INVALID_ARGUMENT",
		4:  "DEADLINE_EXCEEDED",
		5:  "NOT_FOUND",
		6:  "ALREADY_EXISTS",
		7:  "PERMISSION_DENIED",
		8:  "RESOURCE_EXHAUSTED",
		9:  "FAILED_PRECONDITION",
		10: "ABORTED",
		11: "OUT_OF_RANGE",
		12: "UNIMPLEMENTED",
		13: "INTERNAL",
		14: "UNAVAILABLE",
		15: "DATA_LOSS",
		16: "UNAUTHENTICATED",
	}
	return names[code]
}

// writeJobsError writes a GCP-style error body to the response. The body
// code is the HTTP status, as real GCP APIs do; status carries the gRPC
// status name when one is known.
func writeJobsError(w http.ResponseWriter, httpCode, grpcCode int, msg string) {
	body := map[string]any{
		"code":    httpCode,
		"message": msg,
	}
	if name := rpcStatusName(grpcCode); name != "" {
		body["status"] = name
	}
	writeJSON(w, httpCode, map[string]any{"error": body})
}
