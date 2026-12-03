package cloudrun

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"
)

// jobsOperations store the mutation/async operation record for a Job or
// Execution. Operations are keyed by projects/{p}/locations/{l}/operations/{id},
// same shape as the functions operations, Any-encoded by type URL.

type jobsOperationMetadata struct {
	Type       string `json:"@type"`
	Target     string `json:"target"`
	Verb       string `json:"verb"`
	CreateTime string `json:"createTime"`
	EndTime    string `json:"endTime,omitempty"`
	APIVersion string `json:"apiVersion"`
}

// jobsOperation is the JSON shape of a stored jobs Operation. Response must
// stay a pointer so a success with an empty response still serializes.
type jobsOperation struct {
	Name     string                 `json:"name"`
	Done     bool                   `json:"done"`
	Metadata *jobsOperationMetadata `json:"metadata,omitempty"`
	Response *map[string]any        `json:"response,omitempty"`
	Error    *operationError        `json:"error,omitempty"`
}

func jobsOperationKey(project, loc, opID string) string {
	return fmt.Sprintf("projects/%s/locations/%s/operations/%s", project, loc, opID)
}

// jobsOperationFor builds one jobs Operation record. It does not persist it;
// call jobOperationPut for that. responseType is the Any type URL of the
// response resource (Job or Execution).
func jobsOperationFor(project, loc, target, verb string, done bool, success bool, response map[string]any, endTime *time.Time, responseType string) jobsOperation {
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	op := jobsOperation{
		Name: jobsOperationKey(project, loc, randomHexID()),
		Done: done,
		Metadata: &jobsOperationMetadata{
			Type:       jobsMetadataType,
			Target:     target,
			Verb:       verb,
			CreateTime: ts,
			APIVersion: "v2",
		},
	}
	if endTime != nil {
		op.Metadata.EndTime = endTime.Format(time.RFC3339)
	}
	if success && responseType != "" {
		resp := map[string]any{}
		if response != nil {
			for k, v := range response {
				resp[k] = v
			}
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

// listJobsOperations returns the union of jobs and functions operations for
// the project/location, sorted by metadata.createTime descending. Jobs ops
// come from the jobs namespace; function ops from the functions namespace.
func (s *Service) listJobsOperations(project, loc string) []jobsOperation {
	// Jobs ops
	prefix := fmt.Sprintf("projects/%s/locations/%s/operations/", project, loc)
	raw, _ := s.store.List(nsJobOperations, prefix)
	ops := []jobsOperation{}
	for _, v := range raw {
		var op jobsOperation
		if json.Unmarshal(v, &op) == nil {
			ops = append(ops, op)
		}
	}
	// Functions ops (same envelope, tagged for the union listing)
	rawF, _ := s.store.List(nsFunctionsOperations, prefix)
	for _, v := range rawF {
		var op functionOperation
		if json.Unmarshal(v, &op) != nil {
			continue
		}
		if op.Metadata == nil {
			continue
		}
		jop := jobsOperation{
			Name: op.Name,
			Done: op.Done,
			Metadata: &jobsOperationMetadata{
				Type:       op.Metadata.Type,
				Target:     op.Metadata.Target,
				Verb:       op.Metadata.Verb,
				CreateTime: op.Metadata.CreateTime,
				EndTime:    op.Metadata.EndTime,
				APIVersion: op.Metadata.APIVersion,
			},
			Response: op.Response,
			Error:    op.Error,
		}
		ops = append(ops, jop)
	}
	sort.Slice(ops, func(i, j int) bool {
		ci, cj := "", ""
		if ops[i].Metadata != nil {
			ci = ops[i].Metadata.CreateTime
		}
		if ops[j].Metadata != nil {
			cj = ops[j].Metadata.CreateTime
		}
		if ci != cj {
			return ci > cj
		}
		return ops[i].Name < ops[j].Name
	})
	return ops
}

// findJobsOperationsByTarget returns operations whose metadata target matches.
func (s *Service) findJobsOperationsByTarget(target string) []jobsOperation {
	raw, _ := s.store.List(nsJobOperations, "")
	out := []jobsOperation{}
	for _, v := range raw {
		var op jobsOperation
		if json.Unmarshal(v, &op) != nil {
			continue
		}
		if op.Metadata != nil && op.Metadata.Target == target {
			out = append(out, op)
		}
	}
	return out
}

// deleteJobsOperation removes one operation from the store.
func (s *Service) deleteJobsOperation(name string) error {
	return s.store.Delete(nsJobOperations, name)
}
