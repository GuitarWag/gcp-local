package pubsub

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// schemaListResponse is the wire shape for list and listRevisions.
type schemaListResponse struct {
	Schemas       []*schemaResource `json:"schemas"`
	NextPageToken string            `json:"nextPageToken,omitempty"`
}

// dispatchSchemas routes /v1/projects/{project}/schemas[:verb]/{id}[:action].
func (s *Service) dispatchSchemas(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	sp := strings.SplitN(path, "/", 4)
	if len(sp) < 3 {
		s.writeErr(w, http.StatusNotFound, "not found")
		return
	}
	kindRaw := sp[2]
	project := sp[1]
	if len(sp) == 3 {
		switch kindRaw {
		case "schemas":
			s.handleSchemaCollection(w, r, project)
			return
		case "schemas:validate":
			s.handleSchemaValidate(w, r)
			return
		case "schemas:validateMessage":
			s.handleSchemaValidateMessage(w, r)
			return
		}
		s.writeErr(w, http.StatusNotFound, "unknown resource: "+kindRaw)
		return
	}
	id := sp[3]
	// strip :action suffix: "{id}", "{id}:commit", "{id}@{rev}:deleteRevision", "{id}:listRevisions".
	action := ""
	name := id
	if idx := strings.LastIndex(id, ":"); idx >= 0 {
		action = id[idx+1:]
		name = id[:idx]
	}
	resourceName := fmt.Sprintf("projects/%s/schemas/%s", project, name)
	switch action {
	case "":
		s.handleSchemaGetDelete(w, r, resourceName)
		return
	case "commit":
		s.handleSchemaCommit(w, r, resourceName)
		return
	case "rollback":
		s.handleSchemaRollback(w, r, resourceName)
		return
	case "deleteRevision":
		s.handleSchemaDeleteRevision(w, r, resourceName)
		return
	case "listRevisions":
		s.handleSchemaListRevisions(w, r, resourceName)
		return
	}
	s.writeErr(w, http.StatusNotFound, "unknown action: "+action)
}

func (s *Service) handleSchemaCollection(w http.ResponseWriter, r *http.Request, project string) {
	switch r.Method {
	case http.MethodPost:
		s.handleSchemaCreate(w, r, project)
	case http.MethodGet:
		s.handleSchemaList(w, r, project)
	default:
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) handleSchemaCreate(w http.ResponseWriter, r *http.Request, project string) {
	if r.Method != http.MethodPost {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	schemaID := strings.TrimSpace(r.URL.Query().Get("schemaId"))
	if schemaID == "" {
		var err error
		schemaID, err = newSchemaID()
		if err != nil {
			s.handleSchemaError(w, err)
			return
		}
	}
	var body struct {
		Name                string `json:"name"` // ignored
		Type                string `json:"type"`
		Definition          string `json:"definition"`
		CompiledProtoSchema string `json:"compiledProtoSchema"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	resourceName, err := fullSchemaName("projects/"+project, schemaID)
	if err != nil {
		s.handleSchemaError(w, err)
		return
	}
	res, err := s.createSchema(resourceName, body.Type, body.Definition)
	if err != nil {
		s.handleSchemaError(w, err)
		return
	}
	s.writeSchemaResource(w, http.StatusOK, res, body.CompiledProtoSchema)
}

func (s *Service) handleSchemaList(w http.ResponseWriter, r *http.Request, project string) {
	view, err := schemaViewFromQuery(r)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	pageSize, offset, err := schemaPageFromQuery(r)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	schemas, err := s.listSchemas(project, view)
	if err != nil {
		s.handleSchemaError(w, err)
		return
	}
	paged, next := paginateResources(schemas, pageSize, offset)
	s.writeJSON(w, http.StatusOK, &schemaListResponse{
		Schemas:       paginatedOrEmpty(paged),
		NextPageToken: next,
	})
}

func (s *Service) handleSchemaGetDelete(w http.ResponseWriter, r *http.Request, resourceName string) {
	switch r.Method {
	case http.MethodGet:
		view, err := schemaViewFromQuery(r)
		if err != nil {
			s.writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		res, err := s.getSchema(resourceName, view)
		if err != nil {
			s.handleSchemaError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, res)
	case http.MethodDelete:
		if err := s.deleteSchema(resourceName); err != nil {
			s.handleSchemaError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) handleSchemaCommit(w http.ResponseWriter, r *http.Request, resourceName string) {
	if r.Method != http.MethodPost {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Name   string `json:"name"` // ignored
		Schema struct {
			Type                string `json:"type"`
			Definition          string `json:"definition"`
			CompiledProtoSchema string `json:"compiledProtoSchema"`
		} `json:"schema"`
		CompiledProtoSchema string `json:"compiledProtoSchema"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	res, err := s.commitSchema(resourceName, body.Schema.Type, body.Schema.Definition)
	if err != nil {
		s.handleSchemaError(w, err)
		return
	}
	compiled := body.Schema.CompiledProtoSchema
	if compiled == "" {
		compiled = body.CompiledProtoSchema
	}
	s.writeSchemaResource(w, http.StatusOK, res, compiled)
}

func (s *Service) handleSchemaRollback(w http.ResponseWriter, r *http.Request, resourceName string) {
	if r.Method != http.MethodPost {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RevisionID string `json:"revisionId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(body.RevisionID) == "" {
		s.writeErr(w, http.StatusBadRequest, "missing revisionId")
		return
	}
	res, err := s.rollbackSchema(resourceName + "@" + body.RevisionID)
	if err != nil {
		s.handleSchemaError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Service) handleSchemaDeleteRevision(w http.ResponseWriter, r *http.Request, resourceName string) {
	if r.Method != http.MethodDelete {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if err := s.deleteSchemaRevision(resourceName); err != nil {
		s.handleSchemaError(w, err)
		return
	}
	// Fetch the new head and return it.
	baseName, _ := splitSchemaName(resourceName)
	res, err := s.getSchema(baseName, SchemaViewFull)
	if err != nil {
		s.handleSchemaError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Service) handleSchemaListRevisions(w http.ResponseWriter, r *http.Request, resourceName string) {
	if r.Method != http.MethodGet {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	view, err := schemaViewFromQuery(r)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	pageSize, offset, err := schemaPageFromQuery(r)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	revisions, err := s.listSchemaRevisions(resourceName, view)
	if err != nil {
		s.handleSchemaError(w, err)
		return
	}
	paged, next := paginateResources(revisions, pageSize, offset)
	s.writeJSON(w, http.StatusOK, &schemaListResponse{
		Schemas:       paginatedOrEmpty(paged),
		NextPageToken: next,
	})
}

func (s *Service) handleSchemaValidate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Name   string `json:"name"` // ignored
		Schema struct {
			Type       string `json:"type"`
			Definition string `json:"definition"`
		} `json:"schema"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.validateSchema(body.Schema.Type, body.Schema.Definition); err != nil {
		s.handleSchemaError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleSchemaValidateMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Name   string `json:"name"`
		Schema *struct {
			Type       string `json:"type"`
			Definition string `json:"definition"`
		} `json:"schema"`
		Message  string `json:"message"`
		Encoding string `json:"encoding"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	var adhoc *schemaInput
	if body.Schema != nil {
		adhoc = &schemaInput{Type: body.Schema.Type, Definition: body.Schema.Definition}
	}
	if err := s.validateMessage(body.Name, adhoc); err != nil {
		s.handleSchemaError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleSchemaError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrSchemaNotFound):
		s.writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrAlreadyExists):
		s.writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrSchemaInvalidArgument):
		s.writeErr(w, http.StatusBadRequest, err.Error())
	default:
		s.writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// writeSchemaResource writes the resource, echoing compiledProtoSchema when
// the request sent one.
func (s *Service) writeSchemaResource(w http.ResponseWriter, code int, res *schemaResource, compiled string) {
	if compiled == "" {
		s.writeJSON(w, code, res)
		return
	}
	data, err := json.Marshal(res)
	if err != nil {
		s.writeJSON(w, code, res)
		return
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		s.writeJSON(w, code, res)
		return
	}
	m["compiledProtoSchema"] = compiled
	s.writeJSON(w, code, m)
}

func schemaViewFromQuery(r *http.Request) (SchemaView, error) {
	switch v := r.URL.Query().Get("view"); v {
	case "", "SCHEMA_VIEW_UNSPECIFIED":
		return "", nil
	case "BASIC":
		return SchemaViewBasic, nil
	case "FULL":
		return SchemaViewFull, nil
	default:
		return "", schemaInvalidArgument("invalid view: " + v)
	}
}

func schemaPageFromQuery(r *http.Request) (pageSize int, offset int, err error) {
	q := r.URL.Query()
	if v := q.Get("pageSize"); v != "" {
		n, convErr := strconv.Atoi(v)
		if convErr != nil {
			return 0, 0, fmt.Errorf("invalid pageSize: %s", v)
		}
		if n <= 0 {
			n = 0
		}
		pageSize = n
	}
	if token := q.Get("pageToken"); token != "" {
		b, decodeErr := base64.StdEncoding.DecodeString(token)
		if decodeErr != nil {
			return 0, 0, fmt.Errorf("invalid pageToken")
		}
		offset, err = strconv.Atoi(string(b))
		if err != nil || offset < 0 {
			return 0, 0, fmt.Errorf("invalid pageToken")
		}
	}
	return pageSize, offset, nil
}

// paginateResources applies pageSize/offset to a full slice of resources.
// An unset or non-positive pageSize returns all entries and no next token.
func paginateResources(items []*schemaResource, pageSize, offset int) ([]*schemaResource, string) {
	total := len(items)
	if pageSize <= 0 {
		return items, ""
	}
	if offset >= total {
		return []*schemaResource{}, ""
	}
	end := offset + pageSize
	next := ""
	if end < total {
		next = base64.StdEncoding.EncodeToString([]byte(strconv.Itoa(end)))
	} else {
		end = total
	}
	return items[offset:end], next
}

func paginatedOrEmpty(items []*schemaResource) []*schemaResource {
	if items == nil {
		return []*schemaResource{}
	}
	return items
}
