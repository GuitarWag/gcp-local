package logging

import "net/http"

// handleSinks serves POST (create) and GET (list) on /v2/projects/{p}/sinks.
func (s *Service) handleSinks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeErr(w, http.StatusNotImplemented, "not implemented")
}

// handleSinkPath serves GET, PATCH, PUT and DELETE on /v2/projects/{p}/sinks/{s}.
func (s *Service) handleSinkPath(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodPatch, http.MethodPut, http.MethodDelete:
		writeErr(w, http.StatusNotImplemented, "not implemented")
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
