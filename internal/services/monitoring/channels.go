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

const mutationRecordKey = "mutateTime"

const mutationRecordMutatedByKey = "mutatedBy"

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
	if len(parts) < 3 || parts[0] != segmentProjects || parts[2] != famNotificationChannels {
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
	return segmentProjects + "/" + project + "/" + famNotificationChannels + "/" + id
}

func channelRecord(now string) map[string]any {
	return map[string]any{mutationRecordKey: now, mutationRecordMutatedByKey: mutatedBy}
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
	prefix := segmentProjects + "/" + project + "/" + famNotificationChannels + "/"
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
		famNotificationChannels: channels,
		"totalSize":             len(channels),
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

// parseUpdateMask returns the validated mask fields and, on failure, a
// non-empty error message. An empty error message signals success.
func parseUpdateMask(mask string) ([]string, string) {
	fields := []string{}
	for _, segment := range strings.Split(mask, ",") {
		field := strings.TrimSpace(segment)
		if field == "" {
			continue
		}
		if !mutableChannelFields[field] {
			return nil, fmt.Sprintf("unknown updateMask field %q", field)
		}
		fields = append(fields, field)
	}
	return fields, ""
}

// applyFields copies non-empty, non-read-only body fields into the channel.
func applyFields(channel, body map[string]any) {
	for k, v := range body {
		if readOnlyChannelFields[k] || isEmptyValue(v) {
			continue
		}
		channel[k] = v
	}
}

func appendMutationRecord(channel map[string]any, now string) {
	var records []any
	if existing, ok := channel["mutationRecords"].([]any); ok {
		records = existing
	}
	channel["mutationRecords"] = append(records, channelRecord(now))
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
		fields, errMsg := parseUpdateMask(mask)
		if errMsg != "" {
			writeErr(w, http.StatusBadRequest, statusInvalidArgument, errMsg)
			return
		}
		for _, field := range fields {
			if val, ok := body[field]; ok {
				channel[field] = val
			}
		}
	} else {
		applyFields(channel, body)
	}
	appendMutationRecord(channel, time.Now().Format(time.RFC3339Nano))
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
	return segmentProjects + "/" + project + "/" + famAlertPolicies + "/" + id
}

type referencingPolicy struct {
	policy map[string]any
	key    string
}

func findReferencingPolicies(policies map[string][]byte, channelName string) []referencingPolicy {
	var out []referencingPolicy
	for key, data := range policies {
		var p map[string]any
		if json.Unmarshal(data, &p) != nil {
			continue
		}
		nc, ok := p["notificationChannels"].([]any)
		if !ok {
			continue
		}
		for _, c := range nc {
			if s, ok := c.(string); ok && s == channelName {
				out = append(out, referencingPolicy{policy: p, key: key})
				break
			}
		}
	}
	return out
}

func referencingMessage(channelName string, referenced []referencingPolicy, project string) string {
	names := make([]string, 0, len(referenced))
	for _, ref := range referenced {
		names = append(names, policyName(ref.policy, ref.key, project))
	}
	return fmt.Sprintf("notification channel %s is referenced by alert policy %s", channelName, strings.Join(names, ", "))
}

func (s *Service) stripChannelRef(ref referencingPolicy, channelName string) error {
	refs, ok := ref.policy["notificationChannels"].([]any)
	if !ok {
		return nil
	}
	filtered := make([]any, 0, len(refs))
	for _, c := range refs {
		if s, ok := c.(string); ok && s == channelName {
			continue
		}
		filtered = append(filtered, c)
	}
	ref.policy["notificationChannels"] = filtered
	data, _ := json.Marshal(ref.policy)
	return s.store.Put(nsAlertPolicies, ref.key, data)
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
	prefix := segmentProjects + "/" + project + "/" + famAlertPolicies + "/"
	policies, err := s.store.List(nsAlertPolicies, prefix)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	referenced := findReferencingPolicies(policies, channelName)
	if len(referenced) > 0 && !force {
		writeErr(w, http.StatusBadRequest, statusFailedPrecondition, referencingMessage(channelName, referenced, project))
		return
	}
	if len(referenced) > 0 && force {
		for _, ref := range referenced {
			if err := s.stripChannelRef(ref, channelName); err != nil {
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
