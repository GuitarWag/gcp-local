package cloudrun

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Functions v2 adds operations, locations, runtimes and upload URL
// handling on top of the existing bare-resource v2 surface. Only the
// KindFunction path uses these; the Cloud Run services path keeps its
// bare-resource v2 responses. Operation handling lives in functions_ops.go,
// upload handling in functions_upload.go.
const (
	nsFunctionsOperations = "functions/operations"
	nsFunctionsUploads    = "functions/uploads"
	nsFunctionsArchives   = "functions/archives"

	segLocations           = "locations"
	segFunctions           = "functions"
	segFunctionsOps        = "operations"
	segFunctionsRuntimes   = "runtimes"
	segFunctionsUpload     = "functions:upload"
	segFunctionsUploadURL  = "functions:generateUploadUrl"
	functionsAPIVersion    = "v2"
	defaultUploadBucket    = "functions-sources"
	functionsOperationPath = "projects/%s/locations/%s/operations/"
)

const (
	verbCreate = "CREATE"
	verbUpdate = "UPDATE"
	verbDelete = "DELETE"
)

// the real API deploys synchronously, so a stored function is ACTIVE.
const functionsStateActive = "ACTIVE"

// operationMetadata mirrors the metadata of a completed functions
// Operation. Operations are write-once and read-only (see functions_ops.go).
type operationMetadata struct {
	Type       string `json:"@type"`
	Target     string `json:"target"`
	Verb       string `json:"verb"`
	CreateTime string `json:"createTime"`
	EndTime    string `json:"endTime"`
	APIVersion string `json:"apiVersion"`
}

type operationError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// functionOperation is the JSON shape of a stored functions Operation.
// Response must stay a pointer so a success with an empty (delete)
// response still serializes as "response": {}.
type functionOperation struct {
	Name     string             `json:"name"`
	Done     bool               `json:"done"`
	Metadata *operationMetadata `json:"metadata,omitempty"`
	Response *map[string]any    `json:"response,omitempty"`
	Error    *operationError    `json:"error,omitempty"`
}

func functionViewMap(res resource) map[string]any {
	data, err := json.Marshal(v2View(res))
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return map[string]any{}
	}
	return out
}

func (s *Service) functionsHandleV2(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) == 3 && parts[2] == segLocations {
		s.listFunctionsLocations(w, r, parts[1])
		return true
	}
	if len(parts) < 5 || parts[2] != segLocations {
		return false
	}
	project, loc := parts[1], parts[3]
	switch parts[4] {
	case segFunctionsOps:
		return s.functionsOperations(w, r, project, loc, parts)
	case segFunctionsRuntimes:
		return s.functionsRuntimes(w, r, parts)
	case segFunctionsUploadURL:
		if len(parts) != 5 {
			return false
		}
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.generateUploadURL(w, r, project, loc)
		return true
	case segFunctionsUpload:
		if len(parts) != 5 {
			return false
		}
		if r.Method != http.MethodPut {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.uploadArchive(w, r)
		return true
	case segFunctions:
		return s.functionsItems(w, r, parts)
	}
	return false
}

// functionsOperations dispatches the operations collection and item paths.
func (s *Service) functionsOperations(w http.ResponseWriter, r *http.Request, project, loc string, parts []string) bool {
	if len(parts) == 5 {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.listFunctionsOperations(w, project, loc)
		return true
	}
	if len(parts) == 6 {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.getFunctionOperation(w, project, loc, parts[5])
		return true
	}
	return false
}

// functionsRuntimes dispatches the runtimes collection path.
func (s *Service) functionsRuntimes(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) != 5 {
		return false
	}
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	s.listFunctionsRuntimes(w)
	return true
}

// functionsItems routes the /functions collection and item paths. It
// returns true when the functions service claimed the path, so the
// dispatcher can stop.
func (s *Service) functionsItems(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) == 5 {
		switch r.Method {
		case http.MethodPost:
			s.functionsCreate(w, r, parts[1], parts[3])
			return true
		case http.MethodGet:
			s.collection(w, r, parts)
			return true
		}
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	if len(parts) == 6 {
		switch r.Method {
		case http.MethodGet:
			s.item(w, r, parts)
			return true
		case http.MethodPatch:
			s.functionsPatch(w, r, parts)
			return true
		case http.MethodDelete:
			s.functionsDelete(w, parts)
			return true
		}
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	if len(parts) == 7 && parts[6] == "invoke" {
		s.invoke(w, r, parts)
		return true
	}
	return false
}

// listFunctionsLocations never fails; it serves the locations the
// emulator can actually use.
func (s *Service) listFunctionsLocations(w http.ResponseWriter, r *http.Request, project string) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	locations := []map[string]any{
		{
			"locationId":   defaultLocation,
			keyDisplayName: "Iowa",
			keyName:        fmt.Sprintf("projects/%s/locations/%s", project, defaultLocation),
		},
	}
	writeJSON(w, http.StatusOK, map[string]any{segLocations: locations})
}

// listFunctionsRuntimes never fails. Dates and warnings are left empty on
// purpose: the emulator builds and deploys nothing, so nothing is genuinely
// deprecated.
func (s *Service) listFunctionsRuntimes(w http.ResponseWriter) {
	runtimes := []map[string]any{
		{keyName: "nodejs20", keyDisplayName: "Node.js 20"},
		{keyName: "python312", keyDisplayName: "Python 3.12"},
		{keyName: "go1.22", keyDisplayName: "Go 1.22"},
		{keyName: "java21", keyDisplayName: "Java 21"},
	}
	out := make([]map[string]any, 0, len(runtimes))
	for _, rt := range runtimes {
		rt["stage"] = "GA"
		rt["environment"] = "GEN_2"
		rt["warnings"] = []string{}
		out = append(out, rt)
	}
	writeJSON(w, http.StatusOK, map[string]any{"runtimes": out})
}

// functionsCreate records an ALREADY_EXISTS error operation when the id is
// taken; otherwise it stores the function and records a CREATE operation.
// Either way the HTTP response is 200 with the Operation.
func (s *Service) functionsCreate(w http.ResponseWriter, r *http.Request, project, loc string) {
	var body resource
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	id := body.Name
	if strings.Contains(id, "/") {
		id = id[strings.LastIndex(id, "/")+1:]
	}
	if id == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	name := s.resourceName(project, loc, id)
	if _, err := s.store.Get(s.ns, name); err == nil {
		s.recordFunctionOperation(w, project, loc, name, verbCreate, false, nil, 6, fmt.Sprintf("Function %s already exists.", name))
		return
	}
	body.Name = name
	body.Kind = s.kind
	// the real API ignores any client-sent state
	body.State = functionsStateActive
	body.CreateTime = time.Now().UTC()
	body.UpdateTime = time.Now().UTC().Format(time.RFC3339)
	data, _ := json.Marshal(body)
	if err := s.store.Put(s.ns, name, data); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordFunctionOperation(w, project, loc, name, verbCreate, true, functionViewMap(body), 0, "")
}

func (s *Service) functionsPatch(w http.ResponseWriter, r *http.Request, parts []string) {
	project, loc := parts[1], parts[3]
	name := s.resourceName(project, loc, parts[5])
	data, err := s.store.Get(s.ns, name)
	if err != nil {
		s.recordFunctionOperation(w, project, loc, name, verbUpdate, false, nil, 5, fmt.Sprintf("Function %s not found.", name))
		return
	}
	var prev resource
	if err := json.Unmarshal(data, &prev); err != nil {
		writeErr(w, http.StatusInternalServerError, "stored record decode failed")
		return
	}
	var body resource
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	applyFunctionsMask(&prev, body, r.URL.Query().Get("updateMask"))
	prev.UpdateTime = time.Now().UTC().Format(time.RFC3339)
	prev.Name = name
	next, _ := json.Marshal(prev)
	if err := s.store.Put(s.ns, name, next); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordFunctionOperation(w, project, loc, name, verbUpdate, true, functionViewMap(prev), 0, "")
}

func applyFunctionsMask(prev *resource, body resource, mask string) {
	fields := map[string]bool{
		"backendUrl":    true,
		"command":       true,
		"env":           true,
		"description":   true,
		"buildConfig":   true,
		"serviceConfig": true,
		"eventTrigger":  true,
		"environment":   true,
		"kmsKeyName":    true,
		"satisfiesPzs":  true,
	}
	if mask != "" {
		fields = map[string]bool{}
		for _, f := range strings.Split(mask, ",") {
			if f = strings.TrimSpace(f); f != "" {
				fields[normalizeMaskPath(f)] = true
			}
		}
	}
	if fields["backendUrl"] {
		prev.BackendURL = body.BackendURL
	}
	if fields["command"] {
		prev.Command = body.Command
	}
	if fields["env"] {
		prev.Env = body.Env
	}
	if fields["description"] {
		prev.Description = body.Description
	}
	if fields["buildConfig"] {
		prev.BuildConfig = body.BuildConfig
	}
	if fields["serviceConfig"] {
		prev.ServiceConfig = body.ServiceConfig
	}
	if fields["eventTrigger"] {
		prev.EventTrigger = body.EventTrigger
	}
	if fields["environment"] {
		prev.Environment = body.Environment
	}
	if fields["kmsKeyName"] {
		prev.KmsKeyName = body.KmsKeyName
	}
	if fields["satisfiesPzs"] {
		prev.SatisfiesPzs = body.SatisfiesPzs
	}
}

// normalizeMaskPath converts a snake_case updateMask path to its camelCase
// form; unknown entries pass through unchanged and are ignored by the caller.
func normalizeMaskPath(path string) string {
	parts := strings.Split(path, "_")
	for i, part := range parts {
		if i == 0 || part == "" {
			continue
		}
		parts[i] = strings.ToUpper(part[:1]) + part[1:]
	}
	return strings.Join(parts, "")
}

func (s *Service) functionsDelete(w http.ResponseWriter, parts []string) {
	project, loc := parts[1], parts[3]
	name := s.resourceName(project, loc, parts[5])
	if _, err := s.store.Get(s.ns, name); err != nil {
		s.recordFunctionOperation(w, project, loc, name, verbDelete, false, nil, 5, fmt.Sprintf("Function %s not found.", name))
		return
	}
	if err := s.store.Delete(s.ns, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.runner.stop(name)
	empty := map[string]any{}
	s.recordFunctionOperation(w, project, loc, name, verbDelete, true, empty, 0, "")
}
