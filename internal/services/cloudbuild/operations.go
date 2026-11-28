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

// handleGlobalOperation serves GET /v1/operations/{id}. The operation id
// equals the build id; the build is found by scanning all stored builds.
func (s *Service) handleGlobalOperation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.writeErr(w, http.StatusNotFound, "not found")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/v1/operations/")
	if id == "" || strings.Contains(id, "/") {
		s.writeErr(w, http.StatusNotFound, "not found")
		return
	}
	s.getOperation(w, r, "operations/"+id, "")
}

// getOperation renders the operation view for the build under key. An
// empty key scans every stored build for the id (the global route is not
// location-scoped); a non-empty key is a direct lookup.
func (s *Service) getOperation(w http.ResponseWriter, _ *http.Request, opName, key string) {
	var data []byte
	var err error
	if key == "" {
		var all map[string][]byte
		all, err = s.store.List(nsBuilds, "")
		if err == nil {
			want := opName[len("operations/"):]
			for _, v := range all {
				var rec map[string]any
				if json.Unmarshal(v, &rec) != nil {
					continue
				}
				if str(rec["id"]) == want {
					data = v
					break
				}
			}
			if data == nil {
				err = state.ErrNotFound
			}
		}
	} else {
		data, err = s.store.Get(nsBuilds, key)
	}
	if errors.Is(err, state.ErrNotFound) || (err == nil && data == nil) {
		s.writeErr(w, http.StatusNotFound, "operation not found: "+opName)
		return
	}
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var rec map[string]any
	if err := json.Unmarshal(data, &rec); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	done := str(rec["status"]) == statusSuccess || str(rec["status"]) == statusCancelled
	httpresp.JSON(w, http.StatusOK, operationView(opName, rec, done))
}
