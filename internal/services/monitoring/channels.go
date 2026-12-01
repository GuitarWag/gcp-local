package monitoring

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/GuitarWag/gcp-local/internal/state"
)

const nsNotificationChannels = "monitoring/notificationChannels"

var mutableChannelFields = map[string]bool{
	"displayName": true,
	"description": true,
	"userLabels":  true,
	"enabled":     true,
	"labels":      true,
	"type":        true,
}

var readOnlyChannelFields = map[string]bool{
	"name":               true,
	"verificationStatus": true,
	"creationRecord":     true,
	"mutationRecords":    true,
}

// HandleNotificationChannels routes /v3/projects/{p}/notificationChannels and
// /v3/projects/{p}/notificationChannels/{id}. It returns false when the path is
// not a notificationChannels path; monitoring.go's HandleV3 owns the routing
// decision since this file does not edit that file.
func (s *Service) HandleNotificationChannels(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 3 || parts[0] != "projects" || parts[2] != "notificationChannels" {
		return false
	}
	switch len(parts) {
	case 3:
		switch r.Method {
		case http.MethodPost:
			s.createNotificationChannel(w, r, parts[1])
			return true
		case http.MethodGet:
			s.listNotificationChannels(w, parts[1])
			return true
		default:
			writeErr(w, http.StatusMethodNotAllowed, statusMethodNotAllowed, "method not allowed")
			return true
		}
	case 4:
		switch r.Method {
		case http.MethodGet:
			s.getNotificationChannel(w, parts[1], parts[3])
			return true
		case http.MethodPatch:
			s.patchNotificationChannel(w, r, parts[1], parts[3])
			return true
		case http.MethodDelete:
			s.deleteNotificationChannel(w, r, parts[1], parts[3])
			return true
		default:
			writeErr(w, http.StatusMethodNotAllowed, statusMethodNotAllowed, "method not allowed")
			return true
		}
	}
	return false
}

func channelKey(project, id string) string {
	return "projects/" + project + "/notificationChannels/" + id
}

func channelRecord(now string) map[string]any {
	return map[string]any{"mutateTime": now, "mutatedBy": "gcp-local"}
}

func (s *Service) createNotificationChannel(w http.ResponseWriter, r *http.Request, project string) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "invalid json")
		return
	}
	if body == nil {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "invalid json")
		return
	}
	typ, _ := body["type"].(string)
	if strings.TrimSpace(typ) == "" {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "type is required")
		return
	}
	for k := range readOnlyChannelFields {
		delete(body, k)
	}
	id := strconv.FormatUint(atomic.AddUint64(&s.seq, 1), 10)
	now := time.Now().Format(time.RFC3339Nano)
	body["name"] = channelKey(project, id)
	body["creationRecord"] = channelRecord(now)
	body["mutationRecords"] = []map[string]any{channelRecord(now)}
	data, _ := json.Marshal(body)
	if err := s.store.Put(nsNotificationChannels, channelKey(project, id), data); err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Service) getNotificationChannel(w http.ResponseWriter, project, id string) {
	data, err := s.store.Get(nsNotificationChannels, channelKey(project, id))
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			writeErr(w, http.StatusNotFound, statusNotFound, "notification channel not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

type channelListEntry struct {
	id  string
	raw json.RawMessage
}

func (s *Service) listNotificationChannels(w http.ResponseWriter, project string) {
	prefix := "projects/" + project + "/notificationChannels/"
	all, err := s.store.List(nsNotificationChannels, prefix)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	entries := make([]channelListEntry, 0, len(all))
	for k, v := range all {
		id := k[strings.LastIndex(k, "/")+1:]
		entries = append(entries, channelListEntry{id: id, raw: json.RawMessage(v)})
	}
	sort.Slice(entries, func(i, j int) bool {
		ia, errA := strconv.Atoi(entries[i].id)
		jb, errB := strconv.Atoi(entries[j].id)
		if errA == nil && errB == nil {
			return ia < jb
		}
		return entries[i].id < entries[j].id
	})
	channels := make([]json.RawMessage, 0, len(entries))
	for _, e := range entries {
		channels = append(channels, e.raw)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"notificationChannels": channels,
		"totalSize":            len(channels),
	})
}

func isEmptyValue(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(v) == ""
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	default:
		return false
	}
}

func (s *Service) patchNotificationChannel(w http.ResponseWriter, r *http.Request, project, id string) {
	key := channelKey(project, id)
	data, err := s.store.Get(nsNotificationChannels, key)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			writeErr(w, http.StatusNotFound, statusNotFound, "notification channel not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	var channel map[string]any
	if err := json.Unmarshal(data, &channel); err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, "corrupt stored notification channel")
		return
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "invalid json")
		return
	}
	mask := strings.TrimSpace(r.URL.Query().Get("updateMask"))
	if mask != "" {
		for _, segment := range strings.Split(mask, ",") {
			field := strings.TrimSpace(segment)
			if field == "" {
				continue
			}
			if !mutableChannelFields[field] {
				writeErr(w, http.StatusBadRequest, statusInvalidArgument, fmt.Sprintf("unknown updateMask field %q", field))
				return
			}
			if val, ok := body[field]; ok {
				channel[field] = val
			}
		}
	} else {
		for k, v := range body {
			if readOnlyChannelFields[k] {
				continue
			}
			if isEmptyValue(v) {
				continue
			}
			channel[k] = v
		}
	}
	var records []any
	if existing, ok := channel["mutationRecords"].([]any); ok {
		records = existing
	}
	now := time.Now().Format(time.RFC3339Nano)
	channel["mutationRecords"] = append(records, channelRecord(now))
	out, _ := json.Marshal(channel)
	if err := s.store.Put(nsNotificationChannels, key, out); err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, channel)
}

func parseForce(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "true" || v == "1"
}

func policyName(p map[string]any, key, project string) string {
	if n, ok := p["name"].(string); ok && strings.TrimSpace(n) != "" {
		return n
	}
	id := key[strings.LastIndex(key, "/")+1:]
	return "projects/" + project + "/alertPolicies/" + id
}

type referencingPolicy struct {
	policy map[string]any
	key    string
}

func (s *Service) deleteNotificationChannel(w http.ResponseWriter, r *http.Request, project, id string) {
	key := channelKey(project, id)
	if _, err := s.store.Get(nsNotificationChannels, key); err != nil {
		if errors.Is(err, state.ErrNotFound) {
			writeErr(w, http.StatusNotFound, statusNotFound, "notification channel not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	channelName := channelKey(project, id)
	force := parseForce(r.URL.Query().Get("force"))
	prefix := "projects/" + project + "/alertPolicies/"
	policies, err := s.store.List(nsAlertPolicies, prefix)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	var referenced []referencingPolicy
	for pk, pv := range policies {
		var p map[string]any
		if json.Unmarshal(pv, &p) != nil {
			continue
		}
		nc, _ := p["notificationChannels"].([]any)
		for _, c := range nc {
			if s, ok := c.(string); ok && s == channelName {
				referenced = append(referenced, referencingPolicy{policy: p, key: pk})
				break
			}
		}
	}
	if len(referenced) > 0 && !force {
		names := make([]string, 0, len(referenced))
		for _, ref := range referenced {
			names = append(names, policyName(ref.policy, ref.key, project))
		}
		writeErr(w, http.StatusBadRequest, statusFailedPrecondition,
			fmt.Sprintf("notification channel %s is referenced by alert policy %s", channelName, strings.Join(names, ", ")))
		return
	}
	if len(referenced) > 0 && force {
		for _, ref := range referenced {
			filtered := make([]any, 0, len(ref.policy["notificationChannels"].([]any)))
			for _, c := range ref.policy["notificationChannels"].([]any) {
				if s, ok := c.(string); ok && s == channelName {
					continue
				}
				filtered = append(filtered, c)
			}
			ref.policy["notificationChannels"] = filtered
			data, _ := json.Marshal(ref.policy)
			if err := s.store.Put(nsAlertPolicies, ref.key, data); err != nil {
				writeErr(w, http.StatusInternalServerError, statusInternal, err.Error())
				return
			}
		}
	}
	if err := s.store.Delete(nsNotificationChannels, key); err != nil && !errors.Is(err, state.ErrNotFound) {
		writeErr(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
