package logging

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const nsMetrics = "logging/metrics"

// handleMetrics serves POST (create) and GET (list) on /v2/projects/{p}/metrics.
func (s *Service) handleMetrics(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.handleMetricCreate(w, r)
	case http.MethodGet:
		s.handleMetricList(w, r)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleMetricCreate creates a metric. The client-assigned name is the
// metric id and may contain "/".
func (s *Service) handleMetricCreate(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	name, _ := body["name"].(string)
	filter, _ := body["filter"].(string)
	if name == "" || filter == "" {
		writeErr(w, http.StatusBadRequest, "name and filter are required")
		return
	}
	project := r.PathValue("p")
	id := metricIDFromName(name, project)
	key := "projects/" + project + "/metrics/" + id
	if _, err := s.store.Get(nsMetrics, key); err == nil {
		writeErr(w, http.StatusConflict, "metric already exists")
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	body["resourceName"] = key
	body["createTime"] = now
	body["updateTime"] = now
	data, _ := json.Marshal(body)
	_ = s.store.Put(nsMetrics, key, data)
	writeJSON(w, http.StatusOK, body)
}

// metricIDFromName returns the bare metric id for a client-supplied
// name, accepting the bare id or the full resource name.
func metricIDFromName(name, project string) string {
	return strings.TrimPrefix(name, "projects/"+project+"/metrics/")
}

// handleMetricList lists the project's metrics, sorted by id.
func (s *Service) handleMetricList(w http.ResponseWriter, r *http.Request) {
	all, err := s.store.List(nsMetrics, "")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	prefix := "projects/" + r.PathValue("p") + "/metrics/"
	var keys []string
	for k := range all {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	offset, err := pageOffset(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid pageToken")
		return
	}
	pageSize := 0
	if v := r.URL.Query().Get("pageSize"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			pageSize = n
		}
	}
	start := min(offset, len(keys))
	end := len(keys)
	if pageSize > 0 {
		end = min(start+pageSize, len(keys))
	}
	metrics := make([]map[string]any, 0, end-start)
	for _, k := range keys[start:end] {
		var m map[string]any
		if json.Unmarshal(all[k], &m) != nil {
			continue
		}
		metrics = append(metrics, m)
	}
	out := struct {
		Metrics       []map[string]any `json:"metrics"`
		NextPageToken string           `json:"nextPageToken,omitempty"`
	}{Metrics: metrics}
	if end < len(keys) {
		out.NextPageToken = encodePageToken(end)
	}
	writeJSON(w, http.StatusOK, out)
}

// pageOffset decodes the pageToken query parameter into a zero-based
// offset.
func pageOffset(r *http.Request) (int, error) {
	return decodePageToken(r.URL.Query().Get("pageToken"))
}

// metricPathID extracts and decodes the metric id from the raw escaped
// path. ServeMux sees the decoded path, so an id containing an encoded
// "/" cannot be captured with a {param} pattern.
func metricPathID(r *http.Request) string {
	prefix := "/v2/projects/" + r.PathValue("p") + "/metrics/"
	seg, ok := strings.CutPrefix(r.URL.EscapedPath(), prefix)
	if !ok || seg == "" {
		return ""
	}
	return decodeSegment(seg)
}

// handleMetricPath serves GET, PUT and DELETE on /v2/projects/{p}/metrics/{m}.
func (s *Service) handleMetricPath(w http.ResponseWriter, r *http.Request) {
	id := metricPathID(r)
	if id == "" {
		writeErr(w, http.StatusNotFound, "metric not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handleMetricGet(w, r, id)
	case http.MethodPut:
		s.handleMetricUpdate(w, r, id)
	case http.MethodDelete:
		s.handleMetricDelete(w, r, id)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) handleMetricGet(w http.ResponseWriter, r *http.Request, id string) {
	data, err := s.store.Get(nsMetrics, "projects/"+r.PathValue("p")+"/metrics/"+id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "metric not found")
		return
	}
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		writeErr(w, http.StatusInternalServerError, "corrupt metric")
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// handleMetricUpdate creates or updates a metric. The body name must
// match the path id.
func (s *Service) handleMetricUpdate(w http.ResponseWriter, r *http.Request, id string) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	name, _ := body["name"].(string)
	filter, _ := body["filter"].(string)
	if name == "" || filter == "" {
		writeErr(w, http.StatusBadRequest, "name and filter are required")
		return
	}
	project := r.PathValue("p")
	if metricIDFromName(name, project) != id {
		writeErr(w, http.StatusBadRequest, "name does not match the metric id in the path")
		return
	}
	key := "projects/" + project + "/metrics/" + id
	now := time.Now().UTC().Format(time.RFC3339)
	if existing, err := s.store.Get(nsMetrics, key); err == nil {
		var m map[string]any
		if json.Unmarshal(existing, &m) == nil {
			if ct, ok := m["createTime"].(string); ok {
				body["createTime"] = ct
			}
		}
	} else {
		body["createTime"] = now
	}
	body["resourceName"] = key
	body["updateTime"] = now
	data, _ := json.Marshal(body)
	_ = s.store.Put(nsMetrics, key, data)
	writeJSON(w, http.StatusOK, body)
}

func (s *Service) handleMetricDelete(w http.ResponseWriter, r *http.Request, id string) {
	key := "projects/" + r.PathValue("p") + "/metrics/" + id
	if _, err := s.store.Get(nsMetrics, key); err != nil {
		writeErr(w, http.StatusNotFound, "metric not found")
		return
	}
	_ = s.store.Delete(nsMetrics, key)
	w.WriteHeader(http.StatusNoContent)
}
