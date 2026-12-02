package cloudsql

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

const nsUsers = "cloudsql/users"

// Passwords live in their own namespace: a sibling key under the users
// prefix would leak into listUsers' listing. They share the same key shape.
const nsUserAuth = "cloudsql/userPasswords"

const kindUser = "sql#user"

// User is the sqladmin v1beta4 User resource. Password bytes are never
// carried on this struct: they live in the userPasswords namespace.
type User struct {
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	Host          string   `json:"host"`
	Project       string   `json:"project"`
	Instance      string   `json:"instance"`
	DatabaseRoles []string `json:"databaseRoles"`
	ServerRoles   []string `json:"serverRoles"`
	SelfLink      string   `json:"selfLink,omitempty"`
}

// userBody is the decode-only request shape. The password is accepted here
// and stored in the userPasswords namespace, never on the user record; the
// wrapper itself is never marshaled.
type userBody struct {
	User
	Password string `json:"password"`
}

func userKey(project, instance, name string) string {
	return fmt.Sprintf("projects/%s/instances/%s/users/%s", project, instance, name)
}

func userSelfLink(r *http.Request, project, instance, name string) string {
	return fmt.Sprintf("%s://%s/sql/v1beta4/projects/%s/instances/%s/users/%s",
		schemeOf(r), r.Host, project, instance, name)
}

// publicUser guarantees non-nil role slices on the stored record.
func publicUser(rec User) User {
	if rec.DatabaseRoles == nil {
		rec.DatabaseRoles = []string{}
	}
	if rec.ServerRoles == nil {
		rec.ServerRoles = []string{}
	}
	return rec
}

func (s *Service) handleUsers(w http.ResponseWriter, r *http.Request, project, instance, tail string) {
	if !s.instanceExists(project, instance) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("instance %q not found", instance))
		return
	}
	if tail == "" {
		switch r.Method {
		case http.MethodPost:
			s.insertUser(w, r, project, instance)
		case http.MethodGet:
			s.listUsers(w, project, instance)
		case http.MethodPut:
			s.updateUser(w, r, project, instance)
		case http.MethodDelete:
			s.deleteUser(w, r, project, instance)
		default:
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.getUser(w, r, project, instance, tail)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) insertUser(w http.ResponseWriter, r *http.Request, project, instance string) {
	now := time.Now().UTC()
	var body userBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if body.Name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	body.Kind = kindUser
	body.Project = project
	body.Instance = instance
	body.SelfLink = userSelfLink(r, project, instance, body.Name)
	if body.DatabaseRoles == nil {
		body.DatabaseRoles = []string{}
	}
	if body.ServerRoles == nil {
		body.ServerRoles = []string{}
	}
	key := userKey(project, instance, body.Name)

	s.mu.Lock()
	if _, err := s.store.Get(nsUsers, key); err == nil {
		s.mu.Unlock()
		writeErr(w, http.StatusConflict, fmt.Sprintf("user %q already exists", body.Name))
		return
	}
	data, err := json.Marshal(body.User)
	if err != nil {
		s.mu.Unlock()
		httpresp.Err(w, http.StatusInternalServerError, "marshal user: "+err.Error())
		return
	}
	if err := s.store.Put(nsUsers, key, data); err != nil {
		s.mu.Unlock()
		httpresp.Err(w, http.StatusInternalServerError, "store user: "+err.Error())
		return
	}
	if body.Password != "" {
		if err := s.store.Put(nsUserAuth, key, []byte(body.Password)); err != nil {
			s.mu.Unlock()
			httpresp.Err(w, http.StatusInternalServerError, "store user password: "+err.Error())
			return
		}
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeCreateUser, body.Name, body.SelfLink, now))
}

func (s *Service) listUsers(w http.ResponseWriter, project, instance string) {
	all, err := s.store.List(nsUsers, fmt.Sprintf("projects/%s/instances/%s/users/", project, instance))
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "list users: "+err.Error())
		return
	}
	items := make([]User, 0, len(all))
	for _, v := range all {
		var rec User
		if json.Unmarshal(v, &rec) == nil {
			items = append(items, publicUser(rec))
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	writeJSON(w, http.StatusOK, struct {
		Kind  string `json:"kind"`
		Items []User `json:"items"`
	}{Kind: "sql#usersList", Items: items})
}

func (s *Service) getUser(w http.ResponseWriter, _ *http.Request, project, instance, name string) {
	data, err := s.store.Get(nsUsers, userKey(project, instance, name))
	if errors.Is(err, state.ErrNotFound) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("user %q not found", name))
		return
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "get user: "+err.Error())
		return
	}
	var rec User
	if json.Unmarshal(data, &rec) != nil {
		httpresp.Err(w, http.StatusInternalServerError, "stored user is corrupt")
		return
	}
	writeJSON(w, http.StatusOK, publicUser(rec))
}

func (s *Service) updateUser(w http.ResponseWriter, r *http.Request, project, instance string) {
	now := time.Now().UTC()
	var body userBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	q := r.URL.Query()
	name := q.Get("name")
	if name == "" {
		name = body.Name
	}
	if name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	host := q.Get("host")
	if host == "" {
		host = body.Host
	}
	dbRoles := roleValues(q, "databaseRoles")
	serverRoles := roleValues(q, "serverRoles")
	revokeDB := boolQuery(q, "revokeExistingRoles")
	revokeServer := boolQuery(q, "revokeExistingServerRoles")

	key := userKey(project, instance, name)
	s.mu.Lock()
	rec, exists, ok := s.loadUserForUpdate(w, key, project, instance, name, host)
	if !ok {
		s.mu.Unlock()
		return
	}

	if body.Password != "" {
		if err := s.store.Put(nsUserAuth, key, []byte(body.Password)); err != nil {
			s.mu.Unlock()
			httpresp.Err(w, http.StatusInternalServerError, "store user password: "+err.Error())
			return
		}
	}

	rec.SelfLink = userSelfLink(r, project, instance, name)
	rec.DatabaseRoles = applyRoles(exists, revokeDB, rec.DatabaseRoles, dbRoles)
	rec.ServerRoles = applyRoles(exists, revokeServer, rec.ServerRoles, serverRoles)

	enc, err := json.Marshal(rec)
	if err != nil {
		s.mu.Unlock()
		httpresp.Err(w, http.StatusInternalServerError, "marshal user: "+err.Error())
		return
	}
	if err := s.store.Put(nsUsers, key, enc); err != nil {
		s.mu.Unlock()
		httpresp.Err(w, http.StatusInternalServerError, "store user: "+err.Error())
		return
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeUpdateUser, name, rec.SelfLink, now))
}

// loadUserForUpdate reads the stored user or returns a fresh record for a
// name that does not exist yet. It writes the error response and returns
// ok=false when the request cannot proceed (corrupt record, host mismatch,
// or a storage error).
func (s *Service) loadUserForUpdate(w http.ResponseWriter, key, project, instance, name, host string) (rec User, exists, ok bool) {
	data, err := s.store.Get(nsUsers, key)
	if errors.Is(err, state.ErrNotFound) {
		return User{Kind: kindUser, Name: name, Host: host, Project: project, Instance: instance}, false, true
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "get user: "+err.Error())
		return User{}, false, false
	}
	if json.Unmarshal(data, &rec) != nil {
		httpresp.Err(w, http.StatusInternalServerError, "stored user is corrupt")
		return User{}, false, false
	}
	if host != "" && rec.Host != host {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("host for user %q cannot be updated", name))
		return User{}, false, false
	}
	return rec, true, true
}

// applyRoles resolves the final role list for an update: a new user gets
// exactly the given sets; an existing user gets the given sets appended, or
// replaced outright when the revoke flag is set.
func applyRoles(exists, revoke bool, existing, given []string) []string {
	given = cleanStrings(given)
	if len(given) == 0 {
		if existing == nil {
			return []string{}
		}
		return existing
	}
	if revoke || !exists {
		return given
	}
	return unionStrings(existing, given)
}

func cleanStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

func roleValues(q map[string][]string, name string) []string {
	v := make([]string, 0)
	v = append(v, q[name]...)
	v = append(v, q[name+"[]"]...)
	return v
}

func boolQuery(q map[string][]string, name string) bool {
	v := getFirst(q, name)
	if v == "" {
		return false
	}
	b, err := strconv.ParseBool(v)
	return err == nil && b
}

func getFirst(q map[string][]string, name string) string {
	for _, v := range q[name] {
		if v != "" {
			return v
		}
	}
	return ""
}

func unionStrings(existing, added []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(existing)+len(added))
	for _, v := range existing {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	for _, v := range added {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func (s *Service) deleteUser(w http.ResponseWriter, r *http.Request, project, instance string) {
	now := time.Now().UTC()
	q := r.URL.Query()
	name := q.Get("name")
	if name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	key := userKey(project, instance, name)
	if !s.deleteStored(w, nsUsers, key, "user", name) {
		return
	}
	_ = s.store.Delete(nsUserAuth, key)
	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeDeleteUser, name, userSelfLink(r, project, instance, name), now))
}
