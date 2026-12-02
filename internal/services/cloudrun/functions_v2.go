package cloudrun

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
)

// Functions v2 adds operations, locations, runtimes and upload URL
// handling on top of the existing bare-resource v2 surface. Only the
// KindFunction path uses these; the Cloud Run services path keeps its
// bare-resource v2 responses.
const (
	nsFunctionsOperations = "functions/operations"
	nsFunctionsUploads    = "functions/uploads"
	nsFunctionsArchives   = "functions/archives"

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

// operationMetadata mirrors the metadata of a completed functions
// Operation. Operations are write-once and read-only.
type operationMetadata struct {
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

// pendingUpload is the record stored when generateUploadURL is called.
type pendingUpload struct {
	Project     string `json:"project"`
	Location    string `json:"location"`
	KmsKeyName  string `json:"kmsKeyName,omitempty"`
	Environment string `json:"environment,omitempty"`
	Bucket      string `json:"bucket"`
	Object      string `json:"object"`
	Generation  string `json:"generation"`
	CreatedAt   string `json:"createdAt"`
}

func functionsOperationKey(project, loc, opID string) string {
	return fmt.Sprintf(functionsOperationPath, project, loc) + opID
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

// functionsOperation builds one completed Operation record. It does not
// persist it; call putFunctionOperation for that.
func functionsOperation(project, loc, target, verb string, success bool, response map[string]any, errCode int, errMsg string) functionOperation {
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	op := functionOperation{
		Name: functionsOperationKey(project, loc, randomHexID()),
		Done: true,
		Metadata: &operationMetadata{
			Target:     target,
			Verb:       verb,
			CreateTime: ts,
			EndTime:    ts,
			APIVersion: functionsAPIVersion,
		},
	}
	if success {
		op.Response = &response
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

func (s *Service) functionsHandleV2(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) == 3 && parts[2] == "locations" {
		s.listFunctionsLocations(w, r, parts[1])
		return true
	}
	if len(parts) < 5 || parts[2] != "locations" {
		return false
	}
	project, loc := parts[1], parts[3]
	switch parts[4] {
	case segFunctionsOps:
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
	case segFunctionsRuntimes:
		if len(parts) != 5 {
			return false
		}
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.listFunctionsRuntimes(w)
		return true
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
			"locationId":  defaultLocation,
			"displayName": "Iowa",
			"name":        fmt.Sprintf("projects/%s/locations/%s", project, defaultLocation),
		},
	}
	writeJSON(w, http.StatusOK, map[string]any{"locations": locations})
}

// listFunctionsRuntimes never fails. Dates and warnings are left empty on
// purpose: the emulator builds and deploys nothing, so nothing is genuinely
// deprecated.
func (s *Service) listFunctionsRuntimes(w http.ResponseWriter) {
	runtimes := []map[string]any{
		{"name": "nodejs20", "displayName": "Node.js 20"},
		{"name": "python312", "displayName": "Python 3.12"},
		{"name": "go1.22", "displayName": "Go 1.22"},
		{"name": "java21", "displayName": "Java 21"},
	}
	out := make([]map[string]any, 0, len(runtimes))
	for _, rt := range runtimes {
		rt["stage"] = "GA"
		rt["environment"] = "GEN_2"
		rt["warnings"] = []string{}
		rt["deprecationDate"] = nil
		rt["decommissionDate"] = nil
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
		s.recordFunctionOperation(w, project, loc, name, verbCreate, false, nil, 6, "function already exists")
		return
	}
	body.Name = name
	body.Kind = s.kind
	body.CreateTime = time.Now().UTC()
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
		s.recordFunctionOperation(w, project, loc, name, verbUpdate, false, nil, 5, "function not found")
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
		"backendUrl": true,
		"command":    true,
		"env":        true,
	}
	if mask != "" {
		fields = map[string]bool{}
		for _, f := range strings.Split(mask, ",") {
			if f = strings.TrimSpace(f); f != "" {
				fields[f] = true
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
}

func (s *Service) functionsDelete(w http.ResponseWriter, parts []string) {
	project, loc := parts[1], parts[3]
	name := s.resourceName(project, loc, parts[5])
	if _, err := s.store.Get(s.ns, name); err != nil {
		s.recordFunctionOperation(w, project, loc, name, verbDelete, false, nil, 5, "function not found")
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

// generateUploadURL returns a signed-URL-style response. The upload path
// is served by the emulator itself; the pending record lets the PUT route
// answer with 404 for unknown tokens.
func (s *Service) generateUploadURL(w http.ResponseWriter, r *http.Request, project, loc string) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "read body")
		return
	}
	req := struct {
		KmsKeyName  string `json:"kmsKeyName"`
		Environment string `json:"environment"`
	}{}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
	}
	token := randomHexID()
	bucket := defaultUploadBucket
	object := token + "/source.zip"
	generation := "1"
	rec := pendingUpload{
		Project:     project,
		Location:    loc,
		KmsKeyName:  req.KmsKeyName,
		Environment: req.Environment,
		Bucket:      bucket,
		Object:      object,
		Generation:  generation,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	b, _ := json.Marshal(rec)
	if err := s.store.Put(nsFunctionsUploads, token, b); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	uploadURL := fmt.Sprintf("%s://%s/v2/projects/%s/locations/%s/%s?token=%s", scheme, r.Host, project, loc, segFunctionsUpload, token)
	writeJSON(w, http.StatusOK, map[string]any{
		"uploadUrl": uploadURL,
		"storageSource": map[string]any{
			"bucket":     bucket,
			"object":     object,
			"generation": generation,
		},
	})
}

// uploadArchive stores the uploaded archive under the object named in the
// pending upload record. Nothing is built from the archive.
func (s *Service) uploadArchive(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		writeErr(w, http.StatusBadRequest, "token required")
		return
	}
	data, err := s.store.Get(nsFunctionsUploads, token)
	if err != nil {
		writeGCPError(w, http.StatusNotFound, 5, "unknown upload token")
		return
	}
	var rec pendingUpload
	if err := json.Unmarshal(data, &rec); err != nil {
		writeErr(w, http.StatusInternalServerError, "upload record decode failed")
		return
	}
	ct := r.Header.Get("Content-Type")
	if !strings.Contains(ct, "application/zip") {
		writeErr(w, http.StatusBadRequest, "content-type application/zip required")
		return
	}
	archive, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "read body")
		return
	}
	if err := s.store.Put(nsFunctionsArchives, rec.Object, archive); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bucket":     rec.Bucket,
		"object":     rec.Object,
		"generation": rec.Generation,
		"bytes":      len(archive),
	})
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
