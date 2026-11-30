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

	// Path segment and list-response keys.
	segBuilds    = "builds"
	segTriggers  = "triggers"
	segProjects  = "projects"
	segLocations = "locations"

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

func (s *Service) Stop() { s.cancel() }

// HandleV1 handles /v1/projects/{p}/... build, trigger and regional
// operation paths. parts[0] is always "projects" (checked by the gateway).
func (s *Service) HandleV1(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) >= 5 && parts[2] == segLocations {
		return s.handleRegional(w, r, parts[1], parts[3], parts[4:])
	}
	switch len(parts) {
	case 3:
		switch parts[2] {
		case segBuilds:
			// projects.builds.create documents a regional parent query
			// param; real SDKs route through it on this legacy URL.
			if p, l, ok := createParent(r); ok {
				s.buildCollection(w, r, p, l, regionalOpPrefix(p, l))
				return true
			}
			s.buildCollection(w, r, parts[1], legacyLocation, "operations/")
			return true
		case segTriggers:
			// projects.buildTriggers.create carries the same parent.
			if p, l, ok := createParent(r); ok {
				s.triggerCollection(w, r, p, l)
				return true
			}
			s.triggerCollection(w, r, parts[1], legacyLocation)
			return true
		case "":
			// A double-slash path never reaches this mux: ServeMux
			// cleans it and 307s to this shape. The SDK's name-only
			// GetBuild sends /v1/projects//builds/.
			if parts[1] == segBuilds && r.Method == http.MethodGet {
				if p, l, id, ok := getBuildName(r); ok {
					s.getBuild(w, p, l, id)
					return true
				}
			}
		}
	case 4:
		switch parts[2] {
		case segBuilds:
			return s.buildItem(w, r, parts[1], legacyLocation, parts[3])
		case segTriggers:
			return s.triggerItem(w, r, parts[1], legacyLocation, parts[3], "operations/")
		}
	}
	return false
}

func (s *Service) handleRegional(w http.ResponseWriter, r *http.Request, project, loc string, rest []string) bool {
	opPrefix := regionalOpPrefix(project, loc)
	switch {
	case len(rest) == 1 && rest[0] == segBuilds:
		s.buildCollection(w, r, project, loc, opPrefix)
		return true
	case len(rest) == 2 && rest[0] == segBuilds:
		return s.buildItem(w, r, project, loc, rest[1])
	case len(rest) == 1 && rest[0] == segTriggers:
		s.triggerCollection(w, r, project, loc)
		return true
	case len(rest) == 2 && rest[0] == segTriggers:
		return s.triggerItem(w, r, project, loc, rest[1], opPrefix)
	case len(rest) == 2 && rest[0] == "operations":
		key := buildKey(project, loc, rest[1])
		return s.getOperation(w, regionalOpName(project, loc, rest[1]), key)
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

// regionalOpPrefix is the regional longrunning operation prefix.
func regionalOpPrefix(project, loc string) string {
	return fmt.Sprintf("projects/%s/locations/%s/operations/", project, loc)
}

// createParent parses the discovery parent query param
// (projects/{p}/locations/{l}) that carries location routing on the
// legacy create URLs. It fails for an absent or malformed parent.
func createParent(r *http.Request) (project, loc string, ok bool) {
	parent := r.URL.Query().Get("parent")
	if parent == "" {
		return "", "", false
	}
	seg := strings.Split(parent, "/")
	if len(seg) != 4 || seg[0] != segProjects || seg[2] != segLocations ||
		seg[1] == "" || seg[3] == "" {
		return "", "", false
	}
	return seg[1], seg[3], true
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
