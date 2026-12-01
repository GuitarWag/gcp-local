package monitoring

import (
	"net/http"

	"github.com/GuitarWag/gcp-local/internal/config"
	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

const (
	statusInvalidArgument    = "INVALID_ARGUMENT"
	statusNotFound           = "NOT_FOUND"
	statusAlreadyExists      = "ALREADY_EXISTS"
	statusFailedPrecondition = "FAILED_PRECONDITION"
	statusMethodNotAllowed   = "METHOD_NOT_ALLOWED"
)

type Service struct {
	store state.Store
	seq   uint64
}

func New(store state.Store, _ *config.Config) (*Service, error) {
	return &Service{store: store}, nil
}

func (s *Service) Name() string              { return "monitoring" }
func (s *Service) Register(_ *http.ServeMux) {}

// HandleV3 routes /v3/projects/{p}/<family> to the family's handler.
// It returns false for unknown families so the gateway keeps its
// fall-through for other /v3/projects/{p} paths.
func (s *Service) HandleV3(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 3 || parts[0] != "projects" {
		return false
	}
	switch parts[2] {
	case "timeSeries":
		return s.handleSeries(w, r, parts)
	case "metricDescriptors":
		return s.HandleMetricDescriptors(w, r, parts)
	case "monitoredResourceDescriptors", "notificationChannelDescriptors":
		return s.HandleDescriptors(w, r, parts)
	case "alertPolicies":
		return s.HandleAlertPolicies(w, r, parts)
	case "alerts":
		return s.handleAlertsV3(w, r, parts)
	case "notificationChannels":
		return s.HandleNotificationChannels(w, r, parts)
	}
	return false
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	httpresp.JSON(w, code, v)
}

func writeErr(w http.ResponseWriter, code int, status, msg string) {
	writeJSON(w, code, map[string]any{"error": map[string]any{"code": code, "message": msg, "status": status}})
}
