package logging

import "net/http"

// handleLogsList serves GET /v2/projects/{p}/logs.
func (s *Service) handleLogsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeErr(w, http.StatusNotImplemented, "not implemented")
}

// handleLogsPath serves DELETE /v2/projects/{p}/logs/{log}.
func (s *Service) handleLogsPath(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeErr(w, http.StatusNotImplemented, "not implemented")
}
