package monitoring

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/GuitarWag/gcp-local/internal/state"
)

const nsAlertPolicies = "monitoring/alertPolicies"

var readOnlyAlertPolicyFields = map[string]bool{
	"name":           true,
	"creationRecord": true,
	"mutationRecord": true,
	"validity":       true,
}

var mutableAlertPolicyFields = map[string]bool{
	"displayName":          true,
	"severity":             true,
	"combiner":             true,
	"enabled":              true,
	"conditions":           true,
	"notificationChannels": true,
	"alertStrategy":        true,
	"documentation":        true,
	"userLabels":           true,
}

// HandleAlertPolicies routes /v3/projects/{p}/alertPolicies and
// /v3/projects/{p}/alertPolicies/{id}. It returns false when the path is
// not an alertPolicies path; monitoring.go's HandleV3 owns the routing
// decision since this file does not edit that file.
func (s *Service) HandleAlertPolicies(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 3 || parts[0] != "projects" || parts[2] != "alertPolicies" {
		return false
	}
	project := parts[1]
	if len(parts) == 3 {
		switch r.Method {
		case http.MethodPost:
			s.createAlertPolicy(w, r, project)
		case http.MethodGet:
			s.listAlertPolicies(w, r, project)
		default:
			writeErr(w, http.StatusMethodNotAllowed, statusMethodNotAllowed, "method not allowed")
		}
		return true
	}
	if len(parts) == 4 {
		id := parts[3]
		switch r.Method {
		case http.MethodGet:
			s.getAlertPolicy(w, project, id)
		case http.MethodPatch:
			s.patchAlertPolicy(w, r, project, id)
		case http.MethodDelete:
			s.deleteAlertPolicy(w, project, id)
		default:
			writeErr(w, http.StatusMethodNotAllowed, statusMethodNotAllowed, "method not allowed")
		}
		return true
	}
	return false
}

func alertPolicyKey(project, id string) string {
	return fmt.Sprintf("projects/%s/alertPolicies/%s", project, id)
}

func (s *Service) createAlertPolicy(w http.ResponseWriter, r *http.Request, project string) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "invalid json")
		return
	}
	if body == nil {
		body = map[string]any{}
	}
	for k := range body {
		if readOnlyAlertPolicyFields[k] {
			delete(body, k)
		}
	}
	id := atomic.AddUint64(&s.seq, 1)
	idStr := strconv.FormatUint(id, 10)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	body["name"] = alertPolicyKey(project, idStr)
	body["creationRecord"] = map[string]any{"mutateTime": now, "mutatedBy": "gcp-local"}
	body["mutationRecord"] = map[string]any{"mutateTime": now, "mutatedBy": "gcp-local"}
	data, err := json.Marshal(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "invalid alert policy")
		return
	}
	if err := s.store.Put(nsAlertPolicies, alertPolicyKey(project, idStr), data); err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, "error writing alert policy")
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Service) getAlertPolicy(w http.ResponseWriter, project, id string) {
	data, err := s.store.Get(nsAlertPolicies, alertPolicyKey(project, id))
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			writeErr(w, http.StatusNotFound, statusNotFound, "alert policy not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, statusInternal, "error reading alert policy")
		return
	}
	var policy map[string]any
	if err := json.Unmarshal(data, &policy); err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, "corrupt alert policy")
		return
	}
	writeJSON(w, http.StatusOK, policy)
}

func (s *Service) listAlertPolicies(w http.ResponseWriter, _ *http.Request, project string) {
	prefix := fmt.Sprintf("projects/%s/alertPolicies/", project)
	all, err := s.store.List(nsAlertPolicies, prefix)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, "error listing alert policies")
		return
	}
	type item struct {
		id   string
		data map[string]any
	}
	items := make([]item, 0, len(all))
	for k, v := range all {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		id := strings.TrimPrefix(k, prefix)
		if id == "" || strings.Contains(id, "/") {
			continue
		}
		var policy map[string]any
		if err := json.Unmarshal(v, &policy); err != nil {
			continue
		}
		items = append(items, item{id: id, data: policy})
	}
	sort.Slice(items, func(i, j int) bool {
		a, errA := strconv.ParseUint(items[i].id, 10, 64)
		b, errB := strconv.ParseUint(items[j].id, 10, 64)
		if errA == nil && errB == nil {
			return a < b
		}
		return items[i].id < items[j].id
	})
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, it.data)
	}
	writeJSON(w, http.StatusOK, map[string]any{"alertPolicies": out, "totalSize": len(out)})
}

func (s *Service) patchAlertPolicy(w http.ResponseWriter, r *http.Request, project, id string) {
	key := alertPolicyKey(project, id)
	data, err := s.store.Get(nsAlertPolicies, key)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			writeErr(w, http.StatusNotFound, statusNotFound, "alert policy not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, statusInternal, "error reading alert policy")
		return
	}
	var policy map[string]any
	if err := json.Unmarshal(data, &policy); err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, "corrupt alert policy")
		return
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "invalid json")
		return
	}
	if body == nil {
		body = map[string]any{}
	}
	mask := strings.TrimSpace(r.URL.Query().Get("updateMask"))
	if mask != "" {
		maskFields := []string{}
		for _, raw := range strings.Split(mask, ",") {
			field := strings.TrimSpace(raw)
			if field == "" {
				continue
			}
			if !mutableAlertPolicyFields[field] {
				writeErr(w, http.StatusBadRequest, statusInvalidArgument, "unknown field in updateMask: "+field)
				return
			}
			maskFields = append(maskFields, field)
		}
		for _, field := range maskFields {
			if v, ok := body[field]; ok && v != nil {
				policy[field] = v
			}
		}
	} else {
		for k, v := range body {
			if readOnlyAlertPolicyFields[k] {
				continue
			}
			if v == nil {
				continue
			}
			policy[k] = v
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	policy["mutationRecord"] = map[string]any{"mutateTime": now, "mutatedBy": "gcp-local"}
	data, err = json.Marshal(policy)
	if err != nil {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "invalid alert policy")
		return
	}
	if err := s.store.Put(nsAlertPolicies, key, data); err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, "error writing alert policy")
		return
	}
	writeJSON(w, http.StatusOK, policy)
}

func (s *Service) deleteAlertPolicy(w http.ResponseWriter, project, id string) {
	err := s.store.Delete(nsAlertPolicies, alertPolicyKey(project, id))
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			writeErr(w, http.StatusNotFound, statusNotFound, "alert policy not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, statusInternal, "error deleting alert policy")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}
