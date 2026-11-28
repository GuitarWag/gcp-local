package cloudbuild

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

func (s *Service) triggerCollection(w http.ResponseWriter, r *http.Request, project, loc string) {
	switch r.Method {
	case http.MethodPost:
		s.createTrigger(w, r, project, loc)
	case http.MethodGet:
		s.listTriggers(w, r, project, loc)
	default:
		s.writeErr(w, http.StatusNotFound, "not found")
	}
}

// triggerItem routes GET (id-or-name), PATCH, DELETE and POST :run.
// Only get resolves the identifier by name as a fallback; patch, delete
// and run take an id only, matching the discovery parameter descriptions.
func (s *Service) triggerItem(w http.ResponseWriter, r *http.Request, project, loc, seg, opPrefix string) bool {
	id, verb := splitVerb(seg)
	switch {
	case verb == "run" && r.Method == http.MethodPost:
		s.runTrigger(w, r, project, loc, id, opPrefix)
	case verb == "" && r.Method == http.MethodGet:
		s.getTrigger(w, r, project, loc, id)
	case verb == "" && r.Method == http.MethodPatch:
		s.patchTrigger(w, r, project, loc, id)
	case verb == "" && r.Method == http.MethodDelete:
		s.deleteTrigger(w, project, loc, id)
	default:
		s.writeErr(w, http.StatusNotFound, "not found")
	}
	return true
}

// createTrigger echoes the request fields, ignores a client-supplied id,
// sets id / resourceName / createTime, and rejects a duplicate
// user-assigned name in the same project and location.
func (s *Service) createTrigger(w http.ResponseWriter, r *http.Request, project, loc string) {
	var body map[string]any
	if !decodeBody(w, r, &body) {
		return
	}
	delete(body, "id")
	name := str(body["name"])
	s.mu.Lock()
	defer s.mu.Unlock()
	if name != "" && s.triggerByName(project, loc, name) != nil {
		s.writeErr(w, http.StatusConflict,
			fmt.Sprintf("build trigger with name %q already exists", name))
		return
	}
	id := newHexID(16)
	body["id"] = id
	body["resourceName"] = fmt.Sprintf("projects/%s/locations/%s/triggers/%s", project, loc, id)
	body["createTime"] = time.Now().UTC().Format(time.RFC3339Nano)
	data, err := json.Marshal(body)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.Put(nsTriggers, triggerKey(project, loc, id), data); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpresp.JSON(w, http.StatusOK, body)
}

func (s *Service) getTrigger(w http.ResponseWriter, r *http.Request, project, loc, id string) {
	data, err := s.store.Get(nsTriggers, triggerKey(project, loc, id))
	if errors.Is(err, state.ErrNotFound) {
		// Fall back to the user-assigned name.
		s.mu.Lock()
		rec := s.triggerByName(project, loc, id)
		s.mu.Unlock()
		if rec == nil {
			s.writeErr(w, http.StatusNotFound,
				fmt.Sprintf("build trigger %s not found", id))
			return
		}
		httpresp.JSON(w, http.StatusOK, rec)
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

// triggerByName scans the project+location prefix for a trigger whose
// user-assigned name matches. Callers must hold s.mu for create's
// duplicate check; get locks around the scan itself.
func (s *Service) triggerByName(project, loc, name string) map[string]any {
	all, err := s.store.List(nsTriggers,
		fmt.Sprintf("projects/%s/locations/%s/triggers/", project, loc))
	if err != nil {
		return nil
	}
	for _, v := range all {
		var rec map[string]any
		if json.Unmarshal(v, &rec) != nil {
			continue
		}
		if str(rec["name"]) == name {
			return rec
		}
	}
	return nil
}

func (s *Service) listTriggers(w http.ResponseWriter, r *http.Request, project, loc string) {
	recs, nextPage, ok := s.listRecords(w, r, nsTriggers,
		fmt.Sprintf("projects/%s/locations/%s/triggers/", project, loc))
	if !ok {
		return
	}
	out := map[string]any{"triggers": recs}
	if nextPage != "" {
		out["nextPageToken"] = nextPage
	}
	httpresp.JSON(w, http.StatusOK, out)
}

// patchTrigger resolves by id only. With updateMask it patches exactly the
// listed top-level fields (a masked field absent from the body is
// cleared); without it, all mutable fields are replaced by the body and
// the server-set fields survive.
func (s *Service) patchTrigger(w http.ResponseWriter, r *http.Request, project, loc, id string) {
	var body map[string]any
	if !decodeBody(w, r, &body) {
		return
	}
	key := triggerKey(project, loc, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.store.Get(nsTriggers, key)
	if errors.Is(err, state.ErrNotFound) {
		s.writeErr(w, http.StatusNotFound, fmt.Sprintf("build trigger %s not found", id))
		return
	}
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var stored map[string]any
	if err := json.Unmarshal(data, &stored); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var out map[string]any
	if mask := r.URL.Query().Get("updateMask"); mask != "" {
		out = stored
		for _, f := range splitMask(mask) {
			if v, ok := body[f]; ok {
				out[f] = v
			} else {
				delete(out, f)
			}
		}
	} else {
		out = body
		out["id"] = stored["id"]
		out["resourceName"] = stored["resourceName"]
		out["createTime"] = stored["createTime"]
	}
	data, err = json.Marshal(out)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.Put(nsTriggers, key, data); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpresp.JSON(w, http.StatusOK, out)
}

func splitMask(mask string) []string {
	var fields []string
	start := 0
	for i := 0; i <= len(mask); i++ {
		if i == len(mask) || mask[i] == ',' {
			if f := mask[start:i]; f != "" {
				fields = append(fields, f)
			}
			start = i + 1
		}
	}
	return fields
}

func (s *Service) deleteTrigger(w http.ResponseWriter, project, loc, id string) {
	s.mu.Lock()
	err := s.store.Delete(nsTriggers, triggerKey(project, loc, id))
	s.mu.Unlock()
	if errors.Is(err, state.ErrNotFound) {
		s.writeErr(w, http.StatusNotFound, fmt.Sprintf("build trigger %s not found", id))
		return
	}
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusOK)
}

// runTrigger creates a build from the trigger: buildTriggerId = the
// trigger id, source = the request RepoSource, steps and substitutions
// from the trigger's inline build when present. The empty-steps rejection
// does not apply to run-created builds.
func (s *Service) runTrigger(w http.ResponseWriter, r *http.Request, project, loc, id, opPrefix string) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) == 0 {
		_, _ = io.Copy(io.Discard, r.Body)
		s.writeErr(w, http.StatusBadRequest, "run requires a RepoSource in the request body")
		return
	}
	key := triggerKey(project, loc, id)
	s.mu.Lock()
	data, err := s.store.Get(nsTriggers, key)
	if errors.Is(err, state.ErrNotFound) {
		s.mu.Unlock()
		s.writeErr(w, http.StatusNotFound, fmt.Sprintf("build trigger %s not found", id))
		return
	}
	if err != nil {
		s.mu.Unlock()
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var trig map[string]any
	if err := json.Unmarshal(data, &trig); err != nil {
		s.mu.Unlock()
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.mu.Unlock()

	build := map[string]any{
		"buildTriggerId": str(trig["id"]),
		"source":         map[string]any{"repoSource": body},
	}
	if tb, ok := trig["build"].(map[string]any); ok {
		if steps, ok := tb["steps"].([]any); ok && len(steps) > 0 {
			build["steps"] = steps
		}
	}
	if subs, ok := trig["substitutions"].(map[string]any); ok && len(subs) > 0 {
		build["substitutions"] = subs
	} else if tb, ok := trig["build"].(map[string]any); ok {
		if subs, ok := tb["substitutions"].(map[string]any); ok && len(subs) > 0 {
			build["substitutions"] = subs
		}
	}

	bid := newHexID(32)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	build["id"] = bid
	build["projectId"] = project
	build["name"] = buildName(project, loc, bid)
	build["status"] = statusQueued
	build["createTime"] = now
	if _, ok := build["timeout"]; !ok {
		build["timeout"] = defaultTimeout
	}
	bdata, err := json.Marshal(build)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.Put(nsBuilds, buildKey(project, loc, bid), bdata); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpresp.JSON(w, http.StatusOK, operationView(opPrefix+bid, build, false))
}
