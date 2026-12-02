package cloudrun

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
)

// Functions v2 operations: one completed Operation record per mutation,
// keyed by projects/{p}/locations/{l}/operations/{opId}. Records hold name,
// done, metadata (target, verb, createTime, endTime, apiVersion) and
// response or error. Metadata and responses are Any-encoded with their
// type URL, the way the real API serves them. They are write-once and
// read-only.

const (
	metadataType         = "type.googleapis.com/google.cloud.functions.v2.OperationMetadata"
	functionResponseType = "type.googleapis.com/google.cloud.functions.v2.Function"
	emptyResponseType    = "type.googleapis.com/google.protobuf.Empty"
)

func functionsOperationKey(project, loc, opID string) string {
	return fmt.Sprintf(functionsOperationPath, project, loc) + opID
}

// functionsOperation builds one completed Operation record. It does not
// persist it; call putFunctionOperation for that.
func functionsOperation(project, loc, target, verb string, success bool, response map[string]any, errCode int, errMsg string) functionOperation {
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	op := functionOperation{
		Name: functionsOperationKey(project, loc, randomHexID()),
		Done: true,
		Metadata: &operationMetadata{
			Type:       metadataType,
			Target:     target,
			Verb:       verb,
			CreateTime: ts,
			EndTime:    ts,
			APIVersion: functionsAPIVersion,
		},
	}
	if success {
		resp := map[string]any{}
		if verb == verbDelete {
			resp["@type"] = emptyResponseType
		} else {
			for k, v := range response {
				resp[k] = v
			}
			resp["@type"] = functionResponseType
		}
		op.Response = &resp
	} else {
		op.Error = &operationError{Code: errCode, Message: errMsg}
	}
	return op
}

func (s *Service) putFunctionOperation(w http.ResponseWriter, op functionOperation) bool {
	data, err := json.Marshal(op)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return false
	}
	if err := s.store.Put(nsFunctionsOperations, op.Name, data); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return false
	}
	return true
}

// recordFunctionOperation stores the operation and writes the response
// (200 + the Operation). On store failure it writes an error response
// instead.
func (s *Service) recordFunctionOperation(w http.ResponseWriter, project, loc, target, verb string, success bool, response map[string]any, errCode int, errMsg string) {
	op := functionsOperation(project, loc, target, verb, success, response, errCode, errMsg)
	if !s.putFunctionOperation(w, op) {
		return
	}
	writeJSON(w, http.StatusOK, op)
}

// listFunctionsOperations never fails; it serves every operation recorded
// for the project/location.
func (s *Service) listFunctionsOperations(w http.ResponseWriter, project, loc string) {
	prefix := fmt.Sprintf(functionsOperationPath, project, loc)
	all, _ := s.store.List(nsFunctionsOperations, prefix)
	ops := []functionOperation{}
	for _, v := range all {
		var op functionOperation
		if json.Unmarshal(v, &op) == nil {
			ops = append(ops, op)
		}
	}
	sort.Slice(ops, func(i, j int) bool {
		ci := ""
		cj := ""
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
	writeJSON(w, http.StatusOK, map[string]any{"operations": ops})
}

func (s *Service) getFunctionOperation(w http.ResponseWriter, project, loc, id string) {
	key := functionsOperationKey(project, loc, id)
	data, err := s.store.Get(nsFunctionsOperations, key)
	if err != nil {
		writeGCPError(w, http.StatusNotFound, 5, fmt.Sprintf("Operation %s not found.", key))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// writeGCPError writes a GCP-style error with a gRPC-style code so
// operations.get can answer an unknown operation with HTTP 404 while the
// error code stays 5.
func writeGCPError(w http.ResponseWriter, httpCode, grpcCode int, msg string) {
	httpresp.JSON(w, httpCode, map[string]any{
		"error": map[string]any{
			"code":    grpcCode,
			"message": msg,
		},
	})
}
