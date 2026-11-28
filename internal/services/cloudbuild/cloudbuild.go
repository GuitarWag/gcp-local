// Package cloudbuild emulates the Cloud Build v1 REST surface: builds CRUD
// with a timed QUEUED → WORKING → SUCCESS lifecycle, build triggers, and
// longrunning operation views over builds. gRPC and webhook endpoints are
// out of scope; see the #67 spec.
package cloudbuild

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/GuitarWag/gcp-local/internal/config"
	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

const (
	nsBuilds   = "cloudbuild/builds"
	nsTriggers = "cloudbuild/triggers"

	// Legacy paths operate on location "global" only.
	legacyLocation = "global"
	// Real default when the request omits Build.timeout.
	defaultTimeout = "3600s"

	tickInterval = 100 * time.Millisecond
)

// Fixture subset of the real Build.Status enum. PENDING, FAILURE,
// INTERNAL_ERROR, TIMEOUT and EXPIRED are never produced.
const (
	statusQueued    = "QUEUED"
	statusWorking   = "WORKING"
	statusSuccess   = "SUCCESS"
	statusCancelled = "CANCELLED"
)

type Service struct {
	store state.Store
	cfg   *config.Config

	// mu guards read-modify-write transitions on stored builds so the
	// lifecycle ticker and client cancel calls cannot interleave.
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
}

func New(store state.Store, cfg *config.Config) (*Service, error) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{store: store, cfg: cfg, ctx: ctx, cancel: cancel}
	go s.runLifecycle()
	return s, nil
}

func (s *Service) Name() string { return "cloudbuild" }

// Register mounts the global Operations route. The gateway only dispatches
// /v1/projects/, so the service owns /v1/operations/ itself.
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("/v1/operations/", s.handleGlobalOperation)
}

func (s *Service) Stop() { s.cancel() }

// HandleV1 handles /v1/projects/{p}/... build, trigger and regional
// operation paths. parts[0] is always "projects" (checked by the gateway).
func (s *Service) HandleV1(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) >= 5 && parts[2] == "locations" {
		return s.handleRegional(w, r, parts[1], parts[3], parts[4:])
	}
	switch len(parts) {
	case 3:
		switch parts[2] {
		case "builds":
			s.buildCollection(w, r, parts[1], legacyLocation, "operations/")
			return true
		case "triggers":
			s.triggerCollection(w, r, parts[1], legacyLocation)
			return true
		}
	case 4:
		switch parts[2] {
		case "builds":
			return s.buildItem(w, r, parts[1], legacyLocation, parts[3])
		case "triggers":
			return s.triggerItem(w, r, parts[1], legacyLocation, parts[3], "operations/")
		}
	}
	return false
}

func (s *Service) handleRegional(w http.ResponseWriter, r *http.Request, project, loc string, rest []string) bool {
	opPrefix := fmt.Sprintf("projects/%s/locations/%s/operations/", project, loc)
	switch {
	case len(rest) == 1 && rest[0] == "builds":
		s.buildCollection(w, r, project, loc, opPrefix)
		return true
	case len(rest) == 2 && rest[0] == "builds":
		return s.buildItem(w, r, project, loc, rest[1])
	case len(rest) == 1 && rest[0] == "triggers":
		s.triggerCollection(w, r, project, loc)
		return true
	case len(rest) == 2 && rest[0] == "triggers":
		return s.triggerItem(w, r, project, loc, rest[1], opPrefix)
	case len(rest) == 2 && rest[0] == "operations":
		key := buildKey(project, loc, rest[1])
		s.getOperation(w, r, regionalOpName(project, loc, rest[1]), key)
		return true
	}
	return false
}

func (s *Service) writeErr(w http.ResponseWriter, code int, msg string) {
	httpresp.Err(w, code, msg)
}

func buildKey(project, loc, id string) string {
	return fmt.Sprintf("projects/%s/locations/%s/builds/%s", project, loc, id)
}

func triggerKey(project, loc, id string) string {
	return fmt.Sprintf("projects/%s/locations/%s/triggers/%s", project, loc, id)
}

func buildName(project, loc, id string) string {
	return fmt.Sprintf("projects/%s/locations/%s/builds/%s", project, loc, id)
}

func regionalOpName(project, loc, id string) string {
	return fmt.Sprintf("projects/%s/locations/%s/operations/%s", project, loc, id)
}

// splitVerb splits a trailing "<id>:<verb>" path segment.
func splitVerb(seg string) (id, verb string) {
	if i := strings.LastIndex(seg, ":"); i >= 0 {
		return seg[:i], seg[i+1:]
	}
	return seg, ""
}

func newHexID(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand failure is fatal in practice; fall back to a
		// time-derived id so the request still gets a unique key.
		return fmt.Sprintf("%x", time.Now().UTC().UnixNano())
	}
	return hex.EncodeToString(b)
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func parseTime(v any) (time.Time, error) {
	s := str(v)
	if s == "" {
		return time.Time{}, errors.New("missing timestamp")
	}
	return time.Parse(time.RFC3339, s)
}

func decodeBody(w http.ResponseWriter, r *http.Request, out *map[string]any) bool {
	if err := json.NewDecoder(r.Body).Decode(out); err != nil {
		httpresp.Err(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}
