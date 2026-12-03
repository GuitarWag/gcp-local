package bigquery

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/GuitarWag/gcp-local/internal/iam"
)

type routineReference struct {
	ProjectID string `json:"projectId"`
	DatasetID string `json:"datasetId"`
	RoutineID string `json:"routineId"`
}

type routine struct {
	RoutineReference *routineReference `json:"routineReference"`
	RoutineType      string            `json:"routineType"`
	Language         string            `json:"language,omitempty"`
	Arguments        []any             `json:"arguments,omitempty"`
	DefinitionBody   string            `json:"definitionBody,omitempty"`
	ReturnType       json.RawMessage   `json:"returnType,omitempty"`
	ReturnTableType  json.RawMessage   `json:"returnTableType,omitempty"`
	SecurityMode     string            `json:"securityMode,omitempty"`
	Description      string            `json:"description,omitempty"`
	CreationTime     string            `json:"creationTime"`
	LastModifiedTime string            `json:"lastModifiedTime"`
	Kind             string            `json:"kind"`
	Etag             string            `json:"etag,omitempty"`
}

// routineBody is the PUT/insert shape. It mirrors routine but with a
// plain pointer reference so missing routineReference is distinguishable
// from a present one.
type routineBody struct {
	RoutineReference *routineReference `json:"routineReference"`
	RoutineType      string            `json:"routineType"`
	Language         string            `json:"language"`
	Arguments        []any             `json:"arguments"`
	DefinitionBody   string            `json:"definitionBody"`
	ReturnType       json.RawMessage   `json:"returnType"`
	ReturnTableType  json.RawMessage   `json:"returnTableType"`
	SecurityMode     string            `json:"securityMode"`
	Description      string            `json:"description"`
}

func (s *Service) handleRoutines(w http.ResponseWriter, r *http.Request, parts []string) {
	dsID := parts[2]
	switch len(parts) {
	case 4:
		s.routineCollection(w, r, parts[0], dsID)
	case 5:
		s.routineItem(w, r, parts[0], dsID, parts[4])
	default:
		http.NotFound(w, r)
	}
}

func (s *Service) routineCollection(w http.ResponseWriter, r *http.Request, project, dsID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.datasets[dsID]; !ok {
		s.writeErr(w, http.StatusNotFound, "dataset not found")
		return
	}
	switch r.Method {
	case http.MethodPost:
		var body routineBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			s.writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		rid := ""
		if body.RoutineReference != nil {
			rid = body.RoutineReference.RoutineID
		}
		if rid == "" {
			s.writeErr(w, http.StatusBadRequest, "routineId required")
			return
		}
		if body.RoutineType == "" {
			s.writeErr(w, http.StatusBadRequest, "routineType required")
			return
		}
		if !validIdent.MatchString(rid) {
			s.writeErr(w, http.StatusBadRequest, "invalid routineId")
			return
		}
		if s.routines[dsID] == nil {
			s.routines[dsID] = map[string]*routine{}
		}
		if _, ok := s.routines[dsID][rid]; ok {
			s.writeErr(w, http.StatusConflict, "routine exists")
			return
		}
		now := millisNow()
		rr := &routineReference{ProjectID: project, DatasetID: dsID, RoutineID: rid}
		out := &routine{
			RoutineReference: rr,
			RoutineType:      body.RoutineType,
			Language:         body.Language,
			Arguments:        body.Arguments,
			DefinitionBody:   body.DefinitionBody,
			ReturnType:       body.ReturnType,
			ReturnTableType:  body.ReturnTableType,
			SecurityMode:     body.SecurityMode,
			Description:      body.Description,
			CreationTime:     now,
			LastModifiedTime: now,
			Kind:             "bigquery#routine",
		}
		out.Etag = recordEtag(out)
		s.routines[dsID][rid] = out
		s.writeJSON(w, http.StatusOK, out)
	case http.MethodGet:
		items := []*routine{}
		for _, rt := range s.routines[dsID] {
			items = append(items, rt)
		}
		s.writeJSON(w, http.StatusOK, map[string]any{kindKey: "bigquery#routineList", "routines": items})
	default:
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) routineItem(w http.ResponseWriter, r *http.Request, project, dsID, segment string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.datasets[dsID]; !ok {
		s.writeErr(w, http.StatusNotFound, "dataset not found")
		return
	}
	if cut, action, found := strings.Cut(segment, ":"); found {
		// Colon action (:getIamPolicy / :setIamPolicy / :testIamPermissions).
		if !iam.IsVerb(action) {
			http.NotFound(w, r)
			return
		}
		if _, ok := s.routines[dsID][cut]; !ok {
			s.writeErr(w, http.StatusNotFound, "routine not found")
			return
		}
		s.iam.Handle(w, r, "projects/"+project+"/datasets/"+dsID+"/routines/"+cut, action)
		return
	}
	if !validIdent.MatchString(segment) {
		s.writeErr(w, http.StatusBadRequest, "invalid routineId")
		return
	}
	rt, ok := s.routines[dsID][segment]
	if !ok {
		s.writeErr(w, http.StatusNotFound, "routine not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.writeJSON(w, http.StatusOK, rt)
	case http.MethodPut:
		var body routineBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			s.writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		rt.RoutineType = body.RoutineType
		rt.Language = body.Language
		rt.Arguments = body.Arguments
		rt.DefinitionBody = body.DefinitionBody
		rt.ReturnType = body.ReturnType
		rt.ReturnTableType = body.ReturnTableType
		rt.SecurityMode = body.SecurityMode
		rt.Description = body.Description
		rt.LastModifiedTime = millisNow()
		rt.Etag = ""
		rt.Etag = recordEtag(rt)
		s.writeJSON(w, http.StatusOK, rt)
	case http.MethodDelete:
		delete(s.routines[dsID], segment)
		_ = s.iam.Delete("projects/" + project + "/datasets/" + dsID + "/routines/" + segment)
		w.WriteHeader(http.StatusNoContent)
	default:
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
