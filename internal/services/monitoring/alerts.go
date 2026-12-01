package monitoring

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/GuitarWag/gcp-local/internal/state"
)

const nsAlerts = "monitoring/alerts"

const statusInternal = "INTERNAL"

type alertsResponse struct {
	Alerts    []json.RawMessage `json:"alerts"`
	TotalSize int               `json:"totalSize"`
}

// handleAlertsV3 handles /v3/projects/{p}/alerts
func (s *Service) handleAlertsV3(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 3 || parts[0] != segmentProjects || parts[2] != famAlerts {
		return false
	}
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, statusMethodNotAllowed, "method not allowed")
		return true
	}
	switch len(parts) {
	case 3:
		s.listAlerts(w, parts[1])
		return true
	case 4:
		s.getAlert(w, parts[1], parts[3])
		return true
	}
	return false
}

func (s *Service) listAlerts(w http.ResponseWriter, project string) {
	prefix := "projects/" + project + "/"
	all, err := s.store.List(nsAlerts, prefix)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	alerts := make([]json.RawMessage, 0, len(all))
	for k, v := range all {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		alerts = append(alerts, json.RawMessage(v))
	}
	writeJSON(w, http.StatusOK, alertsResponse{Alerts: alerts, TotalSize: len(alerts)})
}

func (s *Service) getAlert(w http.ResponseWriter, project, alertID string) {
	key := "projects/" + project + "/" + alertID
	data, err := s.store.Get(nsAlerts, key)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			writeErr(w, http.StatusNotFound, statusNotFound, "alert not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
