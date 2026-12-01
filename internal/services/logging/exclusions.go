package logging

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const nsExclusions = "logging/exclusions"

// handleExclusions serves POST (create) and GET (list) on
// /v2/projects/{p}/exclusions.
func (s *Service) handleExclusions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.handleExclusionCreate(w, r)
	case http.MethodGet:
		s.handleExclusionList(w, r)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleExclusionCreate creates an exclusion. The optional client name
// is the exclusion id; a generated id is used when absent.
func (s *Service) handleExclusionCreate(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	filter, _ := body[fieldFilter].(string)
	if filter == "" {
		writeErr(w, http.StatusBadRequest, "filter is required")
		return
	}
	name, _ := body["name"].(string)
	if name == "" {
		// The real API requires a client-assigned name; the spec makes
		// it optional, so generate a collision-free id.
		name = "exclusion-" + strconv.FormatInt(time.Now().UnixNano(), 10)
		body["name"] = name
	}
	project := r.PathValue("p")
	key := "projects/" + project + "/exclusions/" + name
	if _, err := s.store.Get(nsExclusions, key); err == nil {
		writeErr(w, http.StatusConflict, "exclusion already exists")
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	wire := exclusionWire(name, body, now, now)
	data, _ := json.Marshal(wire)
	_ = s.store.Put(nsExclusions, key, data)
	writeJSON(w, http.StatusOK, wire)
}

// exclusionWire builds the LogExclusion wire shape. It has exactly six
// keys — the real shape has no resourceName field.
func exclusionWire(name string, body map[string]any, createTime, updateTime string) map[string]any {
	filter, _ := body[fieldFilter].(string)
	description, _ := body[fieldDescription].(string)
	disabled, _ := body[fieldDisabled].(bool)
	return map[string]any{
		"name":           name,
		fieldFilter:      filter,
		fieldDescription: description,
		fieldDisabled:    disabled,
		"createTime":     createTime,
		"updateTime":     updateTime,
	}
}

// handleExclusionList lists the project's exclusions, sorted by id.
func (s *Service) handleExclusionList(w http.ResponseWriter, r *http.Request) {
	all, keys, token, ok := s.pageKeys(w, r, nsExclusions, "exclusions")
	if !ok {
		return
	}
	exclusions := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		var e map[string]any
		if json.Unmarshal(all[k], &e) != nil {
			continue
		}
		exclusions = append(exclusions, e)
	}
	out := struct {
		Exclusions    []map[string]any `json:"exclusions"`
		NextPageToken string           `json:"nextPageToken,omitempty"`
	}{Exclusions: exclusions, NextPageToken: token}
	writeJSON(w, http.StatusOK, out)
}

// exclusionPathID extracts and decodes the exclusion id from the raw
// escaped path. Exclusion ids are restricted to safe characters, but
// decoding keeps them consistent with the other resources.
func exclusionPathID(r *http.Request) string {
	prefix := "/v2/projects/" + r.PathValue("p") + "/exclusions/"
	seg, ok := strings.CutPrefix(r.URL.EscapedPath(), prefix)
	if !ok || seg == "" {
		return ""
	}
	return decodeSegment(seg)
}

// handleExclusionPath serves GET, PATCH and DELETE on
// /v2/projects/{p}/exclusions/{e}. There is no PUT: the real API has
// only patch.
func (s *Service) handleExclusionPath(w http.ResponseWriter, r *http.Request) {
	id := exclusionPathID(r)
	if id == "" {
		writeErr(w, http.StatusNotFound, "exclusion not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handleExclusionGet(w, r, id)
	case http.MethodPatch:
		s.handleExclusionPatch(w, r, id)
	case http.MethodDelete:
		s.handleExclusionDelete(w, r, id)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) handleExclusionGet(w http.ResponseWriter, r *http.Request, id string) {
	data, err := s.store.Get(nsExclusions, "projects/"+r.PathValue("p")+"/exclusions/"+id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "exclusion not found")
		return
	}
	var e map[string]any
	if json.Unmarshal(data, &e) != nil {
		writeErr(w, http.StatusInternalServerError, "corrupt exclusion")
		return
	}
	writeJSON(w, http.StatusOK, e)
}

// handleExclusionPatch updates only the masked fields. The mask is
// required and non-empty, and it accepts only filter, description and
// disabled.
func (s *Service) handleExclusionPatch(w http.ResponseWriter, r *http.Request, id string) {
	fields, err := parseUpdateMask(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid updateMask: "+err.Error())
		return
	}
	if len(fields) == 0 {
		writeErr(w, http.StatusBadRequest, "updateMask is required")
		return
	}
	for _, f := range fields {
		if f != fieldFilter && f != fieldDescription && f != fieldDisabled {
			writeErr(w, http.StatusBadRequest, "invalid updateMask field: "+f)
			return
		}
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	key := "projects/" + r.PathValue("p") + "/exclusions/" + id
	data, err := s.store.Get(nsExclusions, key)
	if err != nil {
		writeErr(w, http.StatusNotFound, "exclusion not found")
		return
	}
	var cur map[string]any
	if json.Unmarshal(data, &cur) != nil {
		writeErr(w, http.StatusInternalServerError, "corrupt exclusion")
		return
	}
	for _, f := range fields {
		switch f {
		case fieldFilter:
			v, _ := body[fieldFilter].(string)
			cur[fieldFilter] = v
		case fieldDescription:
			v, _ := body[fieldDescription].(string)
			cur[fieldDescription] = v
		case fieldDisabled:
			v, _ := body[fieldDisabled].(bool)
			cur[fieldDisabled] = v
		}
	}
	cur["updateTime"] = time.Now().UTC().Format(time.RFC3339)
	data, _ = json.Marshal(cur)
	_ = s.store.Put(nsExclusions, key, data)
	writeJSON(w, http.StatusOK, cur)
}

func (s *Service) handleExclusionDelete(w http.ResponseWriter, r *http.Request, id string) {
	key := "projects/" + r.PathValue("p") + "/exclusions/" + id
	if _, err := s.store.Get(nsExclusions, key); err != nil {
		writeErr(w, http.StatusNotFound, "exclusion not found")
		return
	}
	_ = s.store.Delete(nsExclusions, key)
	w.WriteHeader(http.StatusNoContent)
}
