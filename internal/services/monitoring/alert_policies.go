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

const alertPolicyNotFoundMsg = "alert policy not found"

var readOnlyAlertPolicyFields = map[string]bool{
	"name":           true,
	"creationRecord": true,
	"mutationRecord": true,
	"validity":       true,
}

var mutableAlertPolicyFields = map[string]bool{
	"displayName":           true,
	"severity":              true,
	"combiner":              true,
	"enabled":               true,
	"conditions":            true,
	famNotificationChannels: true,
	"alertStrategy":         true,
	"documentation":         true,
	"userLabels":            true,
}

// HandleAlertPolicies routes /v3/projects/{p}/alertPolicies and
// /v3/projects/{p}/alertPolicies/{id}. It returns false when the path is
// not an alertPolicies path; monitoring.go's HandleV3 owns the routing
// decision since this file does not edit that file.
func (s *Service) HandleAlertPolicies(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 3 || parts[0] != segmentProjects || parts[2] != famAlertPolicies {
		return false
	}
	project := parts[1]
	if len(parts) == 3 {
		return s.handleAlertPolicyCollection(w, r, project)
	}
	if len(parts) == 4 {
		return s.handleAlertPolicyItem(w, r, project, parts[3])
	}
	return false
}

func (s *Service) handleAlertPolicyCollection(w http.ResponseWriter, r *http.Request, project string) bool {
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

func (s *Service) handleAlertPolicyItem(w http.ResponseWriter, r *http.Request, project, id string) bool {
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

func alertPolicyKey(project, id string) string {
	return fmt.Sprintf("%s/%s/%s/%s", segmentProjects, project, famAlertPolicies, id)
}

func alertPolicyRecord() map[string]any {
	return map[string]any{
		"mutateTime": time.Now().UTC().Format(time.RFC3339Nano),
		"mutatedBy":  mutatedBy,
	}
}

// readAlertPolicyBody decodes the request body into a map, tolerating an
// empty body (treated as an empty map). It writes the error response and
// returns false on failure.
func readAlertPolicyBody(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "invalid json")
		return nil, false
	}
	if body == nil {
		body = map[string]any{}
	}
	return body, true
}

// loadAlertPolicy reads the stored policy; it writes the error response
// and returns false on failure.
func (s *Service) loadAlertPolicy(w http.ResponseWriter, key string) (map[string]any, bool) {
	data, err := s.store.Get(nsAlertPolicies, key)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			writeErr(w, http.StatusNotFound, statusNotFound, alertPolicyNotFoundMsg)
			return nil, false
		}
		writeErr(w, http.StatusInternalServerError, statusInternal, "error reading alert policy")
		return nil, false
	}
	var policy map[string]any
	if err := json.Unmarshal(data, &policy); err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, "corrupt alert policy")
		return nil, false
	}
	return policy, true
}

// storeAlertPolicy marshals and writes the policy; it writes the error
// response and returns false on failure.
func (s *Service) storeAlertPolicy(w http.ResponseWriter, key string, policy map[string]any) bool {
	data, err := json.Marshal(policy)
	if err != nil {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "invalid alert policy")
		return false
	}
	if err := s.store.Put(nsAlertPolicies, key, data); err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, "error writing alert policy")
		return false
	}
	return true
}

func (s *Service) createAlertPolicy(w http.ResponseWriter, r *http.Request, project string) {
	body, ok := readAlertPolicyBody(w, r)
	if !ok {
		return
	}
	for k := range body {
		if readOnlyAlertPolicyFields[k] {
			delete(body, k)
		}
	}
	id := atomic.AddUint64(&s.seq, 1)
	idStr := strconv.FormatUint(id, 10)
	body["name"] = alertPolicyKey(project, idStr)
	body["creationRecord"] = alertPolicyRecord()
	body["mutationRecord"] = alertPolicyRecord()
	if !s.storeAlertPolicy(w, alertPolicyKey(project, idStr), body) {
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Service) getAlertPolicy(w http.ResponseWriter, project, id string) {
	policy, ok := s.loadAlertPolicy(w, alertPolicyKey(project, id))
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, policy)
}

func (s *Service) listAlertPolicies(w http.ResponseWriter, _ *http.Request, project string) {
	prefix := fmt.Sprintf("%s/%s/%s/", segmentProjects, project, famAlertPolicies)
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
	policy, ok := s.loadAlertPolicy(w, key)
	if !ok {
		return
	}
	body, ok := readAlertPolicyBody(w, r)
	if !ok {
		return
	}
	maskFields, err := parseAlertPolicyUpdateMask(r.URL.Query().Get("updateMask"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, err.Error())
		return
	}
	if maskFields != nil {
		applyMaskedAlertPolicyPatch(policy, body, maskFields)
	} else {
		applyUnmaskedAlertPolicyPatch(policy, body)
	}
	policy["mutationRecord"] = alertPolicyRecord()
	if !s.storeAlertPolicy(w, key, policy) {
		return
	}
	writeJSON(w, http.StatusOK, policy)
}

func (s *Service) deleteAlertPolicy(w http.ResponseWriter, project, id string) {
	err := s.store.Delete(nsAlertPolicies, alertPolicyKey(project, id))
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			writeErr(w, http.StatusNotFound, statusNotFound, alertPolicyNotFoundMsg)
			return
		}
		writeErr(w, http.StatusInternalServerError, statusInternal, "error deleting alert policy")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// parseAlertPolicyUpdateMask validates a comma-separated mask against
// mutableAlertPolicyFields. It returns nil when the mask is absent or
// empty; the caller then applies all non-empty body fields.
func parseAlertPolicyUpdateMask(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	var fields []string
	for _, part := range strings.Split(trimmed, ",") {
		field := strings.TrimSpace(part)
		if field == "" {
			continue
		}
		if !mutableAlertPolicyFields[field] {
			return nil, fmt.Errorf("unknown field in updateMask: %s", field)
		}
		fields = append(fields, field)
	}
	return fields, nil
}

func applyMaskedAlertPolicyPatch(policy, body map[string]any, fields []string) {
	for _, field := range fields {
		if v, ok := body[field]; ok && v != nil {
			policy[field] = v
		}
	}
}

func applyUnmaskedAlertPolicyPatch(policy, body map[string]any) {
	for k, v := range body {
		if readOnlyAlertPolicyFields[k] || isEmptyValue(v) {
			continue
		}
		policy[k] = v
	}
}
