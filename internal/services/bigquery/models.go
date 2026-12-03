package bigquery

import (
	"encoding/json"
	"net/http"
)

type modelReference struct {
	ProjectID string `json:"projectId"`
	DatasetID string `json:"datasetId"`
	ModelID   string `json:"modelId"`
}

type model struct {
	ModelReference   modelReference    `json:"modelReference"`
	FriendlyName     string            `json:"friendlyName,omitempty"`
	Description      string            `json:"description,omitempty"`
	ExpirationTime   string            `json:"expirationTime,omitempty"`
	CreationTime     string            `json:"creationTime"`
	LastModifiedTime string            `json:"lastModifiedTime"`
	Labels           map[string]string `json:"labels,omitempty"`
	Kind             string            `json:"kind"`
	Etag             string            `json:"etag,omitempty"`
}

func (s *Service) handleModels(w http.ResponseWriter, r *http.Request, parts []string) {
	dsID := parts[2]
	switch len(parts) {
	case 4:
		s.modelCollection(w, r, dsID)
	case 5:
		s.modelItem(w, r, dsID, parts[4])
	default:
		http.NotFound(w, r)
	}
}

func (s *Service) modelCollection(w http.ResponseWriter, r *http.Request, dsID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.datasets[dsID]; !ok {
		s.writeErr(w, http.StatusNotFound, "dataset not found")
		return
	}
	if r.Method != http.MethodGet {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	items := []*model{}
	for _, m := range s.models[dsID] {
		items = append(items, m)
	}
	s.writeJSON(w, http.StatusOK, map[string]any{kindKey: "bigquery#modelList", "models": items})
}

func (s *Service) modelItem(w http.ResponseWriter, r *http.Request, dsID, modelID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.datasets[dsID]; !ok {
		s.writeErr(w, http.StatusNotFound, "dataset not found")
		return
	}
	if !validIdent.MatchString(modelID) {
		s.writeErr(w, http.StatusBadRequest, "invalid modelId")
		return
	}
	m, ok := s.models[dsID][modelID]
	if !ok {
		s.writeErr(w, http.StatusNotFound, "model not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.writeJSON(w, http.StatusOK, m)
	case http.MethodPatch:
		var patch struct {
			ModelReference struct {
				ModelID string `json:"modelId"`
			} `json:"modelReference"`
			FriendlyName   *string            `json:"friendlyName"`
			Description    *string            `json:"description"`
			ExpirationTime *string            `json:"expirationTime"`
			Labels         *map[string]string `json:"labels"`
		}
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
			s.writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		if patch.ModelReference.ModelID != "" && patch.ModelReference.ModelID != modelID {
			s.writeErr(w, http.StatusBadRequest, "modelId mismatch")
			return
		}
		if patch.FriendlyName != nil {
			m.FriendlyName = *patch.FriendlyName
		}
		if patch.Description != nil {
			m.Description = *patch.Description
		}
		if patch.ExpirationTime != nil {
			m.ExpirationTime = *patch.ExpirationTime
		}
		if patch.Labels != nil {
			m.Labels = *patch.Labels
		}
		m.LastModifiedTime = millisNow()
		m.Etag = ""
		m.Etag = recordEtag(m)
		s.writeJSON(w, http.StatusOK, m)
	case http.MethodDelete:
		delete(s.models[dsID], modelID)
		w.WriteHeader(http.StatusNoContent)
	default:
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// seedModelRequest is the admin-only seed body. Models have no real
// insert route (they arrive from training jobs, which are out of scope).
type seedModelRequest struct {
	DatasetID    string            `json:"datasetId"`
	ModelID      string            `json:"modelId"`
	FriendlyName string            `json:"friendlyName"`
	Description  string            `json:"description"`
	Labels       map[string]string `json:"labels"`
}

// SeedModel handles POST /admin/bigquery/models, the test-only model seed route.
func (s *Service) SeedModel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body seedModelRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.DatasetID == "" {
		s.writeErr(w, http.StatusBadRequest, "datasetId required")
		return
	}
	if body.ModelID == "" {
		s.writeErr(w, http.StatusBadRequest, "modelId required")
		return
	}
	if !validIdent.MatchString(body.DatasetID) {
		s.writeErr(w, http.StatusBadRequest, "invalid datasetId")
		return
	}
	if !validIdent.MatchString(body.ModelID) {
		s.writeErr(w, http.StatusBadRequest, "invalid modelId")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.datasets[body.DatasetID]; !ok {
		s.writeErr(w, http.StatusNotFound, "dataset not found")
		return
	}
	if s.models[body.DatasetID] == nil {
		s.models[body.DatasetID] = map[string]*model{}
	}
	if _, ok := s.models[body.DatasetID][body.ModelID]; ok {
		s.writeErr(w, http.StatusConflict, "model exists")
		return
	}
	now := millisNow()
	m := &model{
		ModelReference:   modelReference{ProjectID: s.project, DatasetID: body.DatasetID, ModelID: body.ModelID},
		FriendlyName:     body.FriendlyName,
		Description:      body.Description,
		CreationTime:     now,
		LastModifiedTime: now,
		Labels:           body.Labels,
		Kind:             "bigquery#model",
	}
	m.Etag = recordEtag(m)
	s.models[body.DatasetID][body.ModelID] = m
	s.writeJSON(w, http.StatusOK, m)
}
