package cloudsql

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

const nsDatabases = "cloudsql/databases"

// Database is the sqladmin v1beta4 Database resource.
type Database struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Charset   string `json:"charset,omitempty"`
	Collation string `json:"collation,omitempty"`
	Project   string `json:"project"`
	Instance  string `json:"instance"`
	SelfLink  string `json:"selfLink,omitempty"`
}

// databasePatch is the partial Database body databases.patch accepts.
type databasePatch struct {
	Charset   *string `json:"charset"`
	Collation *string `json:"collation"`
}

func databaseKey(project, instance, name string) string {
	return fmt.Sprintf("projects/%s/instances/%s/databases/%s", project, instance, name)
}

func (s *Service) instanceExists(project, name string) bool {
	_, err := s.store.Get(nsInstances, keyFor(project, name))
	return err == nil
}

// handleDatabases serves both the collection and the item of the databases
// collection; the tail after /databases is empty for insert and list.
func (s *Service) handleDatabases(w http.ResponseWriter, r *http.Request, project, instance, tail string) {
	if !s.instanceExists(project, instance) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("instance %q not found", instance))
		return
	}
	if tail == "" {
		switch r.Method {
		case http.MethodPost:
			s.insertDatabase(w, r, project, instance)
		case http.MethodGet:
			s.listDatabases(w, r, project, instance)
		default:
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.getDatabase(w, project, instance, tail)
	case http.MethodPut:
		s.updateDatabase(w, r, project, instance, tail)
	case http.MethodPatch:
		s.patchDatabase(w, r, project, instance, tail)
	case http.MethodDelete:
		s.deleteDatabase(w, r, project, instance, tail)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) insertDatabase(w http.ResponseWriter, r *http.Request, project, instance string) {
	now := time.Now().UTC()
	var body Database
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if body.Name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	body.Kind = "sql#database"
	body.Project = project
	body.Instance = instance
	body.SelfLink = databaseSelfLink(r, project, instance, body.Name)
	key := databaseKey(project, instance, body.Name)

	s.mu.Lock()
	if _, err := s.store.Get(nsDatabases, key); err == nil {
		s.mu.Unlock()
		writeErr(w, http.StatusConflict, fmt.Sprintf("database %q already exists", body.Name))
		return
	}
	data, err := json.Marshal(body)
	if err != nil {
		s.mu.Unlock()
		httpresp.Err(w, http.StatusInternalServerError, "marshal database: "+err.Error())
		return
	}
	if err := s.store.Put(nsDatabases, key, data); err != nil {
		s.mu.Unlock()
		httpresp.Err(w, http.StatusInternalServerError, "store database: "+err.Error())
		return
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeCreateDatabase, instance, body.Name, databaseSelfLink(r, project, instance, body.Name), now))
}

func (s *Service) listDatabases(w http.ResponseWriter, _ *http.Request, project, instance string) {
	all, err := s.store.List(nsDatabases, fmt.Sprintf("projects/%s/instances/%s/databases/", project, instance))
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "list databases: "+err.Error())
		return
	}
	items := make([]Database, 0, len(all))
	for _, v := range all {
		var db Database
		if json.Unmarshal(v, &db) == nil {
			items = append(items, db)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	writeJSON(w, http.StatusOK, struct {
		Kind  string     `json:"kind"`
		Items []Database `json:"items"`
	}{Kind: "sql#databasesList", Items: items})
}

func (s *Service) getDatabase(w http.ResponseWriter, project, instance, name string) {
	data, err := s.store.Get(nsDatabases, databaseKey(project, instance, name))
	if errors.Is(err, state.ErrNotFound) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("database %q not found", name))
		return
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "get database: "+err.Error())
		return
	}
	var db Database
	if json.Unmarshal(data, &db) != nil {
		httpresp.Err(w, http.StatusInternalServerError, "stored database is corrupt")
		return
	}
	writeJSON(w, http.StatusOK, db)
}

// update replaces charset and collation with the request values; the body
// name never renames the database the path names.
func (s *Service) updateDatabase(w http.ResponseWriter, r *http.Request, project, instance, name string) {
	now := time.Now().UTC()
	var body Database
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	existing, err := s.store.Get(nsDatabases, databaseKey(project, instance, name))
	if errors.Is(err, state.ErrNotFound) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("database %q not found", name))
		return
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "get database: "+err.Error())
		return
	}
	var db Database
	if json.Unmarshal(existing, &db) != nil {
		httpresp.Err(w, http.StatusInternalServerError, "stored database is corrupt")
		return
	}
	db.Kind = "sql#database"
	db.Project = project
	db.Instance = instance
	db.SelfLink = databaseSelfLink(r, project, instance, name)
	db.Charset = body.Charset
	db.Collation = body.Collation
	data, err := json.Marshal(db)
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "marshal database: "+err.Error())
		return
	}
	if err := s.store.Put(nsDatabases, databaseKey(project, instance, name), data); err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "store database: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeUpdateDatabase, instance, name, databaseSelfLink(r, project, instance, name), now))
}

// patchDatabase merges only the fields the body carries; the shared
// databasesInsert uses pointers so a missing field stays nil.
func (s *Service) patchDatabase(w http.ResponseWriter, r *http.Request, project, instance, name string) {
	now := time.Now().UTC()
	var body databasePatch
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	existing, err := s.store.Get(nsDatabases, databaseKey(project, instance, name))
	if errors.Is(err, state.ErrNotFound) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("database %q not found", name))
		return
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "get database: "+err.Error())
		return
	}
	var db Database
	if json.Unmarshal(existing, &db) != nil {
		httpresp.Err(w, http.StatusInternalServerError, "stored database is corrupt")
		return
	}
	db.Kind = "sql#database"
	db.Project = project
	db.Instance = instance
	db.SelfLink = databaseSelfLink(r, project, instance, name)
	if body.Charset != nil {
		db.Charset = *body.Charset
	}
	if body.Collation != nil {
		db.Collation = *body.Collation
	}
	data, err := json.Marshal(db)
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "marshal database: "+err.Error())
		return
	}
	if err := s.store.Put(nsDatabases, databaseKey(project, instance, name), data); err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "store database: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeUpdateDatabase, instance, name, databaseSelfLink(r, project, instance, name), now))
}

func (s *Service) deleteDatabase(w http.ResponseWriter, r *http.Request, project, instance, name string) {
	now := time.Now().UTC()
	key := databaseKey(project, instance, name)
	if _, err := s.store.Get(nsDatabases, key); errors.Is(err, state.ErrNotFound) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("database %q not found", name))
		return
	} else if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "get database: "+err.Error())
		return
	}
	if err := s.store.Delete(nsDatabases, key); err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "delete database: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeDeleteDatabase, instance, name, databaseSelfLink(r, project, instance, name), now))
}

func databaseSelfLink(r *http.Request, project, instance, name string) string {
	return fmt.Sprintf("%s://%s/sql/v1beta4/projects/%s/instances/%s/databases/%s",
		schemeOf(r), r.Host, project, instance, name)
}

func schemeOf(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}
