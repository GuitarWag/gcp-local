package cloudbuild

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

// filterRe accepts one equality term: status="<VALUE>" or id="<VALUE>".
var filterRe = regexp.MustCompile(`^(status|id)="([^"]*)"$`)

func (s *Service) buildCollection(w http.ResponseWriter, r *http.Request, project, loc, opPrefix string) {
	switch r.Method {
	case http.MethodPost:
		s.createBuild(w, r, project, loc, opPrefix)
	case http.MethodGet:
		s.listBuilds(w, r, project, loc)
	default:
		s.writeErr(w, http.StatusNotFound, "not found")
	}
}

// buildItem routes the builds/{id} surface: GET resolves the build and
// POST :cancel cancels it. projects.builds.get documents a regional
// name query param (projects/{p}/locations/{l}/builds/{b}); when it
// parses, it wins over the path project and id. Real SDKs send it on
// this legacy URL, sometimes with empty path segments.
func (s *Service) buildItem(w http.ResponseWriter, r *http.Request, project, loc, seg string) bool {
	id, verb := splitVerb(seg)
	switch {
	case verb == "cancel" && r.Method == http.MethodPost:
		_, _ = io.Copy(io.Discard, r.Body) // CancelBuildRequest body is optional
		s.cancelBuild(w, project, loc, id)
	case verb == "" && r.Method == http.MethodGet:
		if p, l, id2, ok := getBuildName(r); ok {
			s.getBuild(w, p, l, id2)
			return true
		}
		s.getBuild(w, project, loc, id)
	default:
		s.writeErr(w, http.StatusNotFound, "not found")
	}
	return true
}

// getBuildName parses the discovery name query param
// (projects/{p}/locations/{l}/builds/{b}). It fails for an absent or
// malformed name.
func getBuildName(r *http.Request) (project, loc, id string, ok bool) {
	name := r.URL.Query().Get("name")
	if name == "" {
		return "", "", "", false
	}
	seg := strings.Split(name, "/")
	if len(seg) != 6 || seg[0] != segProjects || seg[2] != segLocations ||
		seg[4] != "builds" || seg[1] == "" || seg[3] == "" || seg[5] == "" {
		return "", "", "", false
	}
	return seg[1], seg[3], seg[5], true
}

// createBuild stores the request verbatim plus server-set fields and
// responds with the running Operation for the build.
func (s *Service) createBuild(w http.ResponseWriter, r *http.Request, project, loc, opPrefix string) {
	var body map[string]any
	if !decodeBody(w, r, &body) {
		return
	}
	steps, ok := body["steps"].([]any)
	if !ok || len(steps) == 0 {
		s.writeErr(w, http.StatusBadRequest, "build.steps must contain at least one step")
		return
	}
	id := newHexID(32) // 64 lowercase hex characters, the real build id shape
	now := time.Now().UTC().Format(time.RFC3339Nano)
	body["id"] = id
	body["projectId"] = project
	body["name"] = buildName(project, loc, id)
	body["status"] = statusQueued
	body["createTime"] = now
	if _, ok := body["timeout"]; !ok {
		body["timeout"] = defaultTimeout
	}
	data, err := json.Marshal(body)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.Put(nsBuilds, buildKey(project, loc, id), data); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpresp.JSON(w, http.StatusOK, operationView(opPrefix+id, body, false))
}

func (s *Service) getBuild(w http.ResponseWriter, project, loc, id string) {
	data, err := s.store.Get(nsBuilds, buildKey(project, loc, id))
	if errors.Is(err, state.ErrNotFound) {
		s.writeErr(w, http.StatusNotFound, fmt.Sprintf("build %s not found", buildName(project, loc, id)))
		return
	}
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// cancelBuild moves a QUEUED or WORKING build to CANCELLED under the
// service mutex. A terminal build fails with FAILED_PRECONDITION (400);
// per the real API a cancelled build completes with a response, never an
// error, so its Operation still renders normally.
func (s *Service) cancelBuild(w http.ResponseWriter, project, loc, id string) {
	key := buildKey(project, loc, id)
	s.mu.Lock()
	data, err := s.store.Get(nsBuilds, key)
	if errors.Is(err, state.ErrNotFound) {
		s.mu.Unlock()
		s.writeErr(w, http.StatusNotFound, fmt.Sprintf("build %s not found", buildName(project, loc, id)))
		return
	}
	if err != nil {
		s.mu.Unlock()
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var rec map[string]any
	if err := json.Unmarshal(data, &rec); err != nil {
		s.mu.Unlock()
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	status := str(rec["status"])
	if status == statusSuccess || status == statusCancelled {
		s.mu.Unlock()
		s.writeErr(w, http.StatusBadRequest,
			fmt.Sprintf("build %s is already finished and cannot be cancelled", buildName(project, loc, id)))
		return
	}
	rec["status"] = statusCancelled
	rec["finishTime"] = time.Now().UTC().Format(time.RFC3339Nano)
	data, _ = json.Marshal(rec)
	if err := s.store.Put(nsBuilds, key, data); err != nil {
		s.mu.Unlock()
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.mu.Unlock()
	httpresp.JSON(w, http.StatusOK, rec)
}

func (s *Service) listBuilds(w http.ResponseWriter, r *http.Request, project, loc string) {
	recs, nextPage, ok := s.listRecords(w, r, nsBuilds,
		fmt.Sprintf("projects/%s/locations/%s/builds/", project, loc))
	if !ok {
		return
	}
	out := map[string]any{segBuilds: recs}
	if nextPage != "" {
		out["nextPageToken"] = nextPage
	}
	httpresp.JSON(w, http.StatusOK, out)
}

// listRecords implements the shared list semantics: sort createTime
// descending, apply the single-equality-term filter, and page with
// pageSize/pageToken. pageSize absent (or 0) returns all records with no
// nextPageToken.
func (s *Service) listRecords(w http.ResponseWriter, r *http.Request, ns, prefix string) ([]map[string]any, string, bool) {
	pageSize, offset, ok := s.pageParams(w, r)
	if !ok {
		return nil, "", false
	}
	filterField, filterValue, ok := s.listFilter(w, r)
	if !ok {
		return nil, "", false
	}

	all, err := s.store.List(ns, prefix)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return nil, "", false
	}
	recs := make([]map[string]any, 0, len(all))
	for _, v := range all {
		var rec map[string]any
		if json.Unmarshal(v, &rec) != nil {
			continue
		}
		recs = append(recs, rec)
	}
	sortRecords(recs)
	recs = applyFilter(recs, filterField, filterValue)
	if offset > len(recs) {
		offset = len(recs)
	}
	recs = recs[offset:]
	var nextPage string
	if pageSize > 0 && len(recs) > pageSize {
		recs = recs[:pageSize]
		nextPage = encodePageToken(offset + pageSize)
	}
	return recs, nextPage, true
}

// pageParams parses pageSize and pageToken. pageSize absent (or 0) means
// "all records".
func (s *Service) pageParams(w http.ResponseWriter, r *http.Request) (pageSize, offset int, ok bool) {
	q := r.URL.Query()
	if v := q.Get("pageSize"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			s.writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid pageSize: %q", v))
			return 0, 0, false
		}
		pageSize = n
	}
	if tok := q.Get("pageToken"); tok != "" {
		raw, err := base64.RawURLEncoding.DecodeString(tok)
		if err != nil {
			s.writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid pageToken: %q", tok))
			return 0, 0, false
		}
		offset, err = strconv.Atoi(string(raw))
		if err != nil || offset < 0 {
			s.writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid pageToken: %q", tok))
			return 0, 0, false
		}
	}
	return pageSize, offset, true
}

// listFilter parses the single-equality-term filter: status="X" or
// id="X". Any other expression is an error.
func (s *Service) listFilter(w http.ResponseWriter, r *http.Request) (field, value string, ok bool) {
	f := r.URL.Query().Get("filter")
	if f == "" {
		return "", "", true
	}
	m := filterRe.FindStringSubmatch(f)
	if m == nil {
		s.writeErr(w, http.StatusBadRequest, fmt.Sprintf("unsupported filter: %q", f))
		return "", "", false
	}
	return m[1], m[2], true
}

// sortRecords orders createTime descending, id descending as a
// deterministic tie-break.
func sortRecords(recs []map[string]any) {
	sort.SliceStable(recs, func(i, j int) bool {
		ti, _ := parseTime(recs[i]["createTime"])
		tj, _ := parseTime(recs[j]["createTime"])
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return str(recs[i]["id"]) > str(recs[j]["id"])
	})
}

// applyFilter keeps records whose field equals value. An empty field
// keeps everything.
func applyFilter(recs []map[string]any, field, value string) []map[string]any {
	if field == "" {
		return recs
	}
	kept := recs[:0]
	for _, rec := range recs {
		if str(rec[field]) == value {
			kept = append(kept, rec)
		}
	}
	return kept
}

// encodePageToken renders an offset as the opaque next-page token.
func encodePageToken(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset)))
}
