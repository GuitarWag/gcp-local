package cloudbuild

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

const (
	metadataType      = "type.googleapis.com/google.devtools.cloudbuild.v1.BuildOperationMetadata"
	buildResponseType = "type.googleapis.com/google.devtools.cloudbuild.v1.Build"
)

// operationView renders an Operation over a build. A running build gets
// done:false and the current Build as metadata; a finished build adds
// done:true and the final Build as response (a cancelled build completes
// with a response, never an error).
func operationView(opName string, build map[string]any, done bool) map[string]any {
	op := map[string]any{
		"name": opName,
		"metadata": map[string]any{
			"@type": metadataType,
			"build": build,
		},
		"done": done,
	}
	if done {
		response := make(map[string]any, len(build)+1)
		for k, v := range build {
			response[k] = v
		}
		response["@type"] = buildResponseType
		op["response"] = response
	}
	return op
}

// lookupBuildOp returns the stored build JSON for an operation id. An
// empty key scans every stored build for the id (the global route is
// not location-scoped); a non-empty key is a direct lookup.
func (s *Service) lookupBuildOp(opName, key string) ([]byte, error) {
	if key != "" {
		return s.store.Get(nsBuilds, key)
	}
	all, err := s.store.List(nsBuilds, "")
	if err != nil {
		return nil, err
	}
	want := opName[len("operations/"):]
	for _, v := range all {
		var rec map[string]any
		if json.Unmarshal(v, &rec) != nil {
			continue
		}
		if str(rec["id"]) == want {
			return v, nil
		}
	}
	return nil, state.ErrNotFound
}

// HandleOperation serves GET /v1/operations/{id} for Cloud Build. The
// operation id equals the build id. It returns false when the id is
// unknown, so the gateway can try the next global-operations handler.
func (s *Service) HandleOperation(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	id := strings.TrimPrefix(r.URL.Path, "/v1/operations/")
	if id == "" || strings.Contains(id, "/") {
		return false
	}
	opName := "operations/" + id
	data, err := s.lookupBuildOp(opName, "")
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return false
		}
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return true
	}
	if data == nil {
		return false
	}
	s.writeOperation(w, opName, data)
	return true
}

// writeOperation renders the stored build as an Operation response.
func (s *Service) writeOperation(w http.ResponseWriter, opName string, data []byte) {
	var rec map[string]any
	if err := json.Unmarshal(data, &rec); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	done := str(rec["status"]) == statusSuccess || str(rec["status"]) == statusCancelled
	httpresp.JSON(w, http.StatusOK, operationView(opName, rec, done))
}

// getOperation renders the operation view for the build under key. It
// serves the regional route. When the id is unknown it writes nothing and
// returns false so later services in the dispatch chain (cloudrun) can
// claim the request.
func (s *Service) getOperation(w http.ResponseWriter, opName, key string) bool {
	data, err := s.lookupBuildOp(opName, key)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return true
	}
	if err != nil || data == nil {
		return false
	}
	s.writeOperation(w, opName, data)
	return true
}
