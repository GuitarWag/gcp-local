package logging

import "net/http"

// handleMetrics serves POST (create) and GET (list) on /v2/projects/{p}/metrics.
func (s *Service) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeErr(w, http.StatusNotImplemented, "not implemented")
}

// handleMetricPath serves GET, PUT and DELETE on /v2/projects/{p}/metrics/{m}.
func (s *Service) handleMetricPath(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodPut, http.MethodDelete:
		writeErr(w, http.StatusNotImplemented, "not implemented")
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
