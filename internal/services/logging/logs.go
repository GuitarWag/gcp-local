package logging

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
)

// handleLogsList serves GET /v2/projects/{p}/logs.
func (s *Service) handleLogsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	names, err := s.listLogNames(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	q := r.URL.Query()
	pageSize := 0
	if v := q.Get("pageSize"); v != "" {
		n, err := decodePageToken(v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid pageSize")
			return
		}
		pageSize = n
	}
	offset := 0
	if v := q.Get("pageToken"); v != "" {
		off, err := decodePageToken(v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid pageToken")
			return
		}
		offset = off
	}
	// The parent is always part of the match set, so every log under the
	// project matches; resourceNames members from other scopes do not
	// match project logs.
	if rn := q["resourceNames"]; len(rn) > 0 {
		names = filterResourceNames(names, rn, "projects/"+r.PathValue("p"))
	}
	start := min(offset, len(names))
	end := len(names)
	if pageSize > 0 {
		end = min(start+pageSize, len(names))
	}
	out := struct {
		LogNames      []string `json:"logNames"`
		NextPageToken string   `json:"nextPageToken,omitempty"`
	}{LogNames: names[start:end]}
	if end < len(names) {
		out.NextPageToken = encodePageToken(end)
	}
	writeJSON(w, http.StatusOK, out)
}

// listLogNames returns the distinct, sorted full log names under
// projects/{p}/logs, derived from the stored entries.
func (s *Service) listLogNames(r *http.Request) ([]string, error) {
	all, err := s.store.List(nsEntries, "")
	if err != nil {
		return nil, err
	}
	prefix := "projects/" + r.PathValue("p") + "/logs/"
	seen := map[string]bool{}
	var names []string
	for _, v := range all {
		var e logEntry
		if json.Unmarshal(v, &e) != nil || e.LogName == "" {
			continue
		}
		if !strings.HasPrefix(e.LogName, prefix) {
			continue
		}
		if !seen[e.LogName] {
			seen[e.LogName] = true
			names = append(names, e.LogName)
		}
	}
	sort.Strings(names)
	return names, nil
}

// filterResourceNames keeps names that equal a match-set member or sit
// under one. The parent is always a member, so a log matches when a
// member is its full name or a path-segment prefix of it.
func filterResourceNames(names, resourceNames []string, parent string) []string {
	members := append([]string{parent}, resourceNames...)
	var out []string
	for _, n := range names {
		for _, m := range members {
			if n == m || strings.HasPrefix(n, m+"/") {
				out = append(out, n)
				break
			}
		}
	}
	return out
}

// handleLogsPath serves DELETE /v2/projects/{p}/logs/{log}.
func (s *Service) handleLogsPath(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	// A log id may carry an encoded "/" (example: nginx%2Frequests), so
	// ServeMux cannot capture it with a {param} pattern. Parse it from
	// the raw escaped path instead.
	seg, ok := strings.CutPrefix(r.URL.EscapedPath(), "/v2/projects/"+r.PathValue("p")+"/logs/")
	if !ok || seg == "" {
		http.NotFound(w, r)
		return
	}
	logID := decodeSegment(seg)
	target := "projects/" + r.PathValue("p") + "/logs/" + logID
	all, _ := s.store.List(nsEntries, "")
	found := false
	for k, v := range all {
		var e logEntry
		if json.Unmarshal(v, &e) != nil || e.LogName != target {
			continue
		}
		found = true
		if err := s.store.Delete(nsEntries, k); err != nil {
			writeErr(w, http.StatusInternalServerError, "delete failed: "+err.Error())
			return
		}
	}
	if !found {
		writeErr(w, http.StatusNotFound, "log not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
