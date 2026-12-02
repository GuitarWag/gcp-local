package cloudsql

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
)

func instanceSelfLink(r *http.Request, project, instance string) string {
	return fmt.Sprintf("%s://%s/sql/v1beta4/projects/%s/instances/%s",
		schemeOf(r), r.Host, project, instance)
}

// handleInstanceLifecycle serves the POST lifecycle actions on
// /sql/v1beta4/projects/{p}/instances/{i}/{action}. Every action stores a
// DONE operation and returns it; the emulator does not mutate instance
// state, so lifecycle methods complete immediately.
func (s *Service) handleInstanceLifecycle(w http.ResponseWriter, r *http.Request, project, instance, action string) {
	if !s.instanceExists(project, instance) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("instance %q not found", instance))
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	now := time.Now().UTC()
	switch action {
	case "restart":
		writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeRestart, instance, instanceSelfLink(r, project, instance), now))
	case "failover":
		s.handleFailover(w, r, project, instance, now)
	case "promoteReplica":
		writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypePromoteReplica, instance, instanceSelfLink(r, project, instance), now))
	case "startReplica":
		writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeStartReplica, instance, instanceSelfLink(r, project, instance), now))
	case "stopReplica":
		writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeStopReplica, instance, instanceSelfLink(r, project, instance), now))
	case "clone":
		s.handleClone(w, r, project, instance, now)
	case "resetSslConfig":
		s.handleResetSSLConfig(w, r, project, instance, now)
	default:
		http.NotFound(w, r)
	}
}

// failoverRequest is decoded for validation only; the failover target is
// not modelled.
type failoverRequest struct {
	FailoverContext *failoverContext `json:"failoverContext"`
}

type failoverContext struct {
	Kind            string `json:"kind"`
	SettingsVersion *int64 `json:"settingsVersion"`
}

func (s *Service) handleFailover(w http.ResponseWriter, r *http.Request, project, instance string, now time.Time) {
	var body failoverRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeFailover, instance, instanceSelfLink(r, project, instance), now))
}

func (s *Service) handleClone(w http.ResponseWriter, r *http.Request, project, instance string, now time.Time) {
	var body cloneRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	target := instance
	if body.CloneContext != nil && body.CloneContext.DestinationInstanceName != "" {
		target = body.CloneContext.DestinationInstanceName
	}
	// no new instance is created; the operation records the clone target
	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeClone, target, instanceSelfLink(r, project, target), now))
}

type cloneRequest struct {
	CloneContext *cloneContext `json:"cloneContext"`
}

type cloneContext struct {
	DestinationInstanceName string `json:"destinationInstanceName"`
}

// handleResetSSLConfig deletes every stored client cert for the instance
// and stores a DONE operation. The mode query param is accepted and ignored.
func (s *Service) handleResetSSLConfig(w http.ResponseWriter, r *http.Request, project, instance string, now time.Time) {
	prefix := fmt.Sprintf("projects/%s/instances/%s/sslCerts/", project, instance)
	all, err := s.store.List(nsSSLCerts, prefix)
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "list sslCerts: "+err.Error())
		return
	}
	for key := range all {
		_ = s.store.Delete(nsSSLCerts, key)
	}
	// real enum has no SSL certificate operation type
	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeUnspecified, instance, instanceSelfLink(r, project, instance), now))
}
