package logging

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/GuitarWag/gcp-local/internal/state"
)

const nsSinks = "logging/sinks"

// sinkRecord wraps the wire LogSink with the create-time options that the
// LogSink resource cannot round-trip: the uniqueWriterIdentity flag and a
// custom writer identity.
type sinkRecord struct {
	Sink                 map[string]any `json:"sink"`
	UniqueWriterIdentity bool           `json:"uniqueWriterIdentity,omitempty"`
	CustomWriterIdentity string         `json:"customWriterIdentity,omitempty"`
}

var sinkMaskFields = map[string]bool{
	"destination":         true,
	fieldFilter:           true,
	fieldDescription:      true,
	fieldDisabled:         true,
	"includeChildren":     true,
	"exclusions":          true,
	"bigqueryOptions":     true,
	"outputVersionFormat": true,
}

// inScopeDefault is the sink list filter value that matches the real
// default: only sinks owned by this project.
const inScopeDefault = "DEFAULT"

// inScopeAncestor is the sink list filter value that matches only sinks
// owned by ancestor projects.
const inScopeAncestor = "ANCESTOR"

// normalizeScopeFilter maps a sinks.list filter value to either ANCESTOR
// or DEFAULT. The API accepts the bare names and the in_scope("...")
// forms. ALL lists ancestor sinks too, but this emulator has no ancestor
// projects, so ALL matches DEFAULT. An unknown value behaves like DEFAULT.
func normalizeScopeFilter(filter string) string {
	if rest, ok := strings.CutPrefix(filter, `in_scope(`); ok {
		filter = strings.Trim(strings.TrimSuffix(rest, ")"), `"`)
	}
	if filter == inScopeAncestor {
		return inScopeAncestor
	}
	// Everything else, including ALL, lists this project's sinks.
	return inScopeDefault
}

// handleSinks serves POST (create) and GET (list) on /v2/projects/{p}/sinks.
func (s *Service) handleSinks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.handleSinkCreate(w, r)
	case http.MethodGet:
		s.handleSinkList(w, r)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleSinkPath serves GET, PATCH, PUT and DELETE on /v2/projects/{p}/sinks/{s}.
func (s *Service) handleSinkPath(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("p")
	// The route pattern ends in a trailing slash, an anonymous multi
	// wildcard, so ServeMux records no match for it. Parse the sink id
	// from the raw escaped path instead.
	seg, ok := strings.CutPrefix(r.URL.EscapedPath(), "/v2/projects/"+project+"/sinks/")
	if !ok || seg == "" {
		http.NotFound(w, r)
		return
	}
	sinkID := decodeSegment(seg)
	switch r.Method {
	case http.MethodGet:
		s.handleSinkGet(w, project, sinkID)
	case http.MethodPatch, http.MethodPut:
		s.handleSinkUpdate(w, r, project, sinkID)
	case http.MethodDelete:
		s.handleSinkDelete(w, project, sinkID)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func validSinkID(id string) bool {
	if id == "" || len(id) > 100 {
		return false
	}
	for i, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case i > 0 && (c == '_' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return true
}

func sinkKey(project, id string) string {
	return "projects/" + project + "/sinks/" + id
}

// writerIdentity derives the sink's writer identity. The default is the
// legacy Cloud Logging system service account, shared across projects,
// not project-derived. A per-sink identity only exists when the create or
// update request sets uniqueWriterIdentity, and a customWriterIdentity
// request replaces it.
func sinkWriterIdentity(project string, rec sinkRecord) string {
	if rec.CustomWriterIdentity != "" {
		return rec.CustomWriterIdentity
	}
	if rec.UniqueWriterIdentity {
		return fmt.Sprintf("serviceAccount:service-%s-sink@gcp-sa-logging.iam.gserviceaccount.com", project)
	}
	return "serviceAccount:cloud-logs@system.gserviceaccount.com"
}

func (s *Service) loadSink(project, id string) (sinkRecord, bool, error) {
	data, err := s.store.Get(nsSinks, sinkKey(project, id))
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return sinkRecord{}, false, nil
		}
		return sinkRecord{}, false, err
	}
	var rec sinkRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return sinkRecord{}, false, err
	}
	return rec, true, nil
}

func (s *Service) saveSink(project, id string, rec sinkRecord) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return s.store.Put(nsSinks, sinkKey(project, id), data)
}

// nowRFC3339 returns the current time in the format the Logging API uses.
func nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// handleSinkCreate serves POST /v2/projects/{p}/sinks.
func (s *Service) handleSinkCreate(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("p")
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	name, _ := body["name"].(string)
	dest, _ := body["destination"].(string)
	if name == "" || dest == "" {
		writeErr(w, http.StatusBadRequest, "name and destination are required")
		return
	}
	if !validSinkID(name) {
		writeErr(w, http.StatusBadRequest, "invalid sink name: "+name)
		return
	}
	if _, ok, err := s.loadSink(project, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	} else if ok {
		writeErr(w, http.StatusConflict, "sink already exists")
		return
	}
	q := r.URL.Query()
	rec := sinkRecord{
		Sink:                 body,
		UniqueWriterIdentity: q.Get("uniqueWriterIdentity") == "true",
		CustomWriterIdentity: q.Get("customWriterIdentity"),
	}
	now := nowRFC3339()
	rec.Sink["name"] = name
	rec.Sink["resourceName"] = "projects/" + project + "/sinks/" + name
	rec.Sink["writerIdentity"] = sinkWriterIdentity(project, rec)
	rec.Sink["createTime"] = now
	rec.Sink["updateTime"] = now
	if err := s.saveSink(project, name, rec); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rec.Sink)
}

// handleSinkList serves GET /v2/projects/{p}/sinks.
func (s *Service) handleSinkList(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("p")
	q := r.URL.Query()
	filter := normalizeScopeFilter(q.Get("filter"))
	// ANCESTOR lists sinks owned by ancestors of the project only. This
	// emulator has no ancestor projects, so the list is empty.
	if filter == inScopeAncestor {
		writeJSON(w, http.StatusOK, map[string]any{"sinks": []any{}})
		return
	}
	all, err := s.store.List(nsSinks, "projects/"+project+"/sinks/")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	prefixLen := len("projects/" + project + "/sinks/")
	ids := make([]string, 0, len(all))
	for key := range all {
		ids = append(ids, key[prefixLen:])
	}
	sort.Strings(ids)
	offset, err := decodePageToken(q.Get("pageToken"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid pageToken")
		return
	}
	pageSize := 0
	if v := q.Get("pageSize"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, "invalid pageSize")
			return
		}
		pageSize = n
	}
	start := min(offset, len(ids))
	end := len(ids)
	if pageSize > 0 {
		end = min(start+pageSize, len(ids))
	}
	sinks := make([]map[string]any, 0, end-start)
	for _, id := range ids[start:end] {
		rec, ok, err := s.loadSink(project, id)
		if err != nil || !ok {
			continue
		}
		sinks = append(sinks, rec.Sink)
	}
	out := map[string]any{"sinks": sinks}
	if end < len(ids) {
		out["nextPageToken"] = encodePageToken(end)
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSinkGet serves GET /v2/projects/{p}/sinks/{s}.
func (s *Service) handleSinkGet(w http.ResponseWriter, project, id string) {
	rec, ok, err := s.loadSink(project, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "sink not found")
		return
	}
	writeJSON(w, http.StatusOK, rec.Sink)
}

// handleSinkUpdate serves PATCH and PUT on /v2/projects/{p}/sinks/{s}.
func (s *Service) handleSinkUpdate(w http.ResponseWriter, r *http.Request, project, id string) {
	mask, err := parseUpdateMask(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, f := range mask {
		if !sinkMaskFields[f] {
			writeErr(w, http.StatusBadRequest, "invalid updateMask field: "+f)
			return
		}
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	rec, ok, err := s.loadSink(project, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "sink not found")
		return
	}
	q := r.URL.Query()
	// An omitted uniqueWriterIdentity query parameter counts as false,
	// matching the real API.
	uw := q.Get("uniqueWriterIdentity") == "true"
	if rec.UniqueWriterIdentity && !uw {
		// The real API forbids flipping uniqueWriterIdentity to false.
		writeErr(w, http.StatusBadRequest, "uniqueWriterIdentity cannot be changed from true to false")
		return
	}
	rec.UniqueWriterIdentity = uw
	if v := q.Get("customWriterIdentity"); v != "" {
		rec.CustomWriterIdentity = v
	}
	if mask == nil {
		mask = []string{"destination", "filter", "includeChildren"}
	}
	for _, f := range mask {
		rec.Sink[f] = body[f]
	}
	rec.Sink["updateTime"] = nowRFC3339()
	rec.Sink["writerIdentity"] = sinkWriterIdentity(project, rec)
	if err := s.saveSink(project, id, rec); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rec.Sink)
}

// handleSinkDelete serves DELETE /v2/projects/{p}/sinks/{s}.
func (s *Service) handleSinkDelete(w http.ResponseWriter, project, id string) {
	rec, ok, err := s.loadSink(project, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "sink not found")
		return
	}
	_ = rec
	if err := s.store.Delete(nsSinks, sinkKey(project, id)); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
