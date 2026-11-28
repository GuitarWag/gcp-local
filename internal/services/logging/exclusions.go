package logging

import "net/http"

// handleExclusions serves POST (create) and GET (list) on /v2/projects/{p}/exclusions.
func (s *Service) handleExclusions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeErr(w, http.StatusNotImplemented, "not implemented")
}

// handleExclusionPath serves GET, PATCH and DELETE on /v2/projects/{p}/exclusions/{e}.
func (s *Service) handleExclusionPath(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodPatch, http.MethodDelete:
		writeErr(w, http.StatusNotImplemented, "not implemented")
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
