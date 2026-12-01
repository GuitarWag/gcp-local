package monitoring

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/GuitarWag/gcp-local/internal/state"
)

const nsMetricDescriptors = "monitoring/metricDescriptors"

// HandleMetricDescriptors routes /v3/projects/{p}/metricDescriptors
// requests. It returns false when the path is not a metric descriptors
// path. monitoring.go's HandleV3 owns the routing decision since this
// file does not edit that file.
func (s *Service) HandleMetricDescriptors(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 3 || parts[0] != segmentProjects || parts[2] != famMetricDescriptors {
		return false
	}
	project := parts[1]
	if len(parts) == 3 {
		switch r.Method {
		case http.MethodPost:
			s.createMetricDescriptor(w, r, project)
		case http.MethodGet:
			s.listMetricDescriptors(w, nil, project)
		default:
			writeErr(w, http.StatusMethodNotAllowed, statusMethodNotAllowed, "method not allowed")
		}
		return true
	}
	typeName := strings.Join(parts[3:], "/")
	if typeName == "" {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "metric descriptor type is required")
		return true
	}
	switch r.Method {
	case http.MethodGet:
		s.getMetricDescriptor(w, project, typeName)
	case http.MethodDelete:
		s.deleteMetricDescriptor(w, project, typeName)
	default:
		writeErr(w, http.StatusMethodNotAllowed, statusMethodNotAllowed, "method not allowed")
	}
	return true
}

func metricDescriptorKey(project, typeName string) string {
	return fmt.Sprintf("projects/%s/metricDescriptors/%s", project, typeName)
}

func (s *Service) createMetricDescriptor(w http.ResponseWriter, r *http.Request, project string) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body == nil {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "invalid json")
		return
	}
	rawType, ok := body["type"].(string)
	if !ok || strings.TrimSpace(rawType) == "" {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "type is required")
		return
	}
	typeName := strings.TrimSpace(rawType)
	key := metricDescriptorKey(project, typeName)
	if _, err := s.store.Get(nsMetricDescriptors, key); err == nil {
		writeErr(w, http.StatusConflict, statusAlreadyExists, "metric descriptor already exists")
		return
	} else if !errors.Is(err, state.ErrNotFound) {
		writeErr(w, http.StatusInternalServerError, statusInternal, "error reading metric descriptor")
		return
	}
	body["name"] = metricDescriptorKey(project, typeName)
	data, err := json.Marshal(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, statusInvalidArgument, "invalid metric descriptor")
		return
	}
	if err := s.store.Put(nsMetricDescriptors, key, data); err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, "error writing metric descriptor")
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Service) getMetricDescriptor(w http.ResponseWriter, project, typeName string) {
	data, err := s.store.Get(nsMetricDescriptors, metricDescriptorKey(project, typeName))
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			writeErr(w, http.StatusNotFound, statusNotFound, "metric descriptor not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, statusInternal, "error reading metric descriptor")
		return
	}
	var descriptor map[string]any
	if err := json.Unmarshal(data, &descriptor); err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, "corrupt metric descriptor")
		return
	}
	writeJSON(w, http.StatusOK, descriptor)
}

func (s *Service) listMetricDescriptors(w http.ResponseWriter, _ *http.Request, project string) {
	prefix := fmt.Sprintf("projects/%s/metricDescriptors/", project)
	all, err := s.store.List(nsMetricDescriptors, prefix)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, statusInternal, "error listing metric descriptors")
		return
	}
	out := make([]map[string]any, 0, len(all))
	for _, data := range all {
		var descriptor map[string]any
		if err := json.Unmarshal(data, &descriptor); err != nil {
			continue
		}
		out = append(out, descriptor)
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := out[i]["type"].(string)
		b, _ := out[j]["type"].(string)
		return a < b
	})
	writeJSON(w, http.StatusOK, map[string]any{"metricDescriptors": out})
}

func (s *Service) deleteMetricDescriptor(w http.ResponseWriter, project, typeName string) {
	err := s.store.Delete(nsMetricDescriptors, metricDescriptorKey(project, typeName))
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			writeErr(w, http.StatusNotFound, statusNotFound, "metric descriptor not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, statusInternal, "error deleting metric descriptor")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}
