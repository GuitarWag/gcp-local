package iamadmin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/GuitarWag/gcp-local/internal/state"
)

// NamespaceRoles holds projects/{p}/roles/{roleId}. The value is the JSON
// role record. Deleted roles are never purged; their IDs stay reserved.
const NamespaceRoles = "iamadmin/roles"

// roleStageAlpha is omitted from the wire JSON while set.
const roleStageAlpha = "ALPHA"

// roleRecord is the stored/wire JSON shape of a custom role.
type roleRecord struct {
	Name                string   `json:"name"`
	Title               string   `json:"title"`
	Description         string   `json:"description,omitempty"`
	IncludedPermissions []string `json:"includedPermissions,omitempty"`
	Stage               string   `json:"stage,omitempty"`
	Deleted             bool     `json:"deleted,omitempty"`
	Etag                string   `json:"etag,omitempty"`
}

func normalizeStage(stage string) string {
	if stage == "" || stage == roleStageAlpha {
		return ""
	}
	return stage
}

func roleName(project, roleID string) string {
	return fmt.Sprintf("projects/%s/roles/%s", project, roleID)
}

func roleIDFromName(name string) string {
	if i := strings.LastIndex(name, "/"); i >= 0 {
		return name[i+1:]
	}
	return name
}

func fullRecordMap(r *roleRecord) map[string]any {
	m := map[string]any{"name": r.Name, "title": r.Title}
	if r.Description != "" {
		m["description"] = r.Description
	}
	if r.IncludedPermissions != nil {
		m["includedPermissions"] = r.IncludedPermissions
	}
	if r.Stage != "" {
		m["stage"] = r.Stage
	}
	if r.Deleted {
		m["deleted"] = true
	}
	if r.Etag != "" {
		m["etag"] = r.Etag
	}
	return m
}

func basicRecordMap(r *roleRecord) map[string]any {
	m := map[string]any{"name": r.Name, "title": r.Title}
	if r.Description != "" {
		m["description"] = r.Description
	}
	if r.Stage != "" {
		m["stage"] = r.Stage
	}
	if r.Deleted {
		m["deleted"] = true
	}
	if r.Etag != "" {
		m["etag"] = r.Etag
	}
	return m
}

var roleIDPattern = regexp.MustCompile(`^[a-z0-9_.]{3,64}$`)

func (s *Service) validateRoleFields(w http.ResponseWriter, role *roleRecord) bool {
	if len([]byte(role.Title)) > 100 {
		s.writeErr(w, http.StatusBadRequest, "title must not exceed 100 bytes")
		return false
	}
	if len([]byte(role.Description)) > 300 {
		s.writeErr(w, http.StatusBadRequest, "description must not exceed 300 bytes")
		return false
	}
	if len(role.IncludedPermissions) > 3000 {
		s.writeErr(w, http.StatusBadRequest, "includedPermissions must not exceed 3000 entries")
		return false
	}
	for _, p := range role.IncludedPermissions {
		if strings.Contains(p, "*") {
			s.writeErr(w, http.StatusBadRequest, "permissions must not contain '*'")
			return false
		}
	}
	return true
}

// --- projects.roles --------------------------------------------------------

func (s *Service) handleProjectsRoles(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) == 3 {
		switch r.Method {
		case http.MethodPost:
			s.createRole(w, r, parts[1])
		case http.MethodGet:
			s.listRoles(w, r, parts[1])
		default:
			s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return true
	}
	if len(parts) == 4 && parts[3] == "" {
		// /v1/projects/{p}/roles/ — treat as the collection.
		if r.Method == http.MethodPost {
			s.createRole(w, r, parts[1])
			return true
		}
		if r.Method == http.MethodGet {
			s.listRoles(w, r, parts[1])
			return true
		}
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	if len(parts) != 4 {
		return false
	}
	if resource, action := splitCol(parts[3]); action != "" {
		if action == "undelete" && r.Method == http.MethodPost {
			s.undeleteRole(w, r, parts[1], resource)
			return true
		}
		return false
	}
	return s.handleRoleItem(w, r, parts)
}

func (s *Service) handleRoleItem(w http.ResponseWriter, r *http.Request, parts []string) bool {
	project := parts[1]
	roleID := parts[3]
	if !roleIDPattern.MatchString(roleID) {
		s.writeErr(w, http.StatusNotFound, "role not found")
		return true
	}
	switch r.Method {
	case http.MethodGet:
		s.getRole(w, project, roleID)
	case http.MethodPatch:
		s.patchRole(w, r, project, roleID)
	case http.MethodDelete:
		s.deleteRole(w, r, project, roleID)
	default:
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
	return true
}

func splitCol(s string) (string, string) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return s, ""
	}
	return s[:i], s[i+1:]
}

func (s *Service) loadRole(project, roleID string) (*roleRecord, error) {
	data, err := s.store.Get(NamespaceRoles, roleName(project, roleID))
	if err != nil {
		return nil, err
	}
	var rec roleRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (s *Service) createRole(w http.ResponseWriter, r *http.Request, project string) {
	var body struct {
		Role   roleRecord `json:"role"`
		RoleID string     `json:"roleId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !roleIDPattern.MatchString(body.RoleID) {
		s.writeErr(w, http.StatusBadRequest, "roleId must match ^[a-z0-9_.]{3,64}$")
		return
	}
	rec := body.Role
	rec.Name = roleName(project, body.RoleID)
	rec.Stage = normalizeStage(rec.Stage)
	rec.Deleted = false
	if !s.validateRoleFields(w, &rec) {
		return
	}
	existing, err := s.loadRole(project, body.RoleID)
	if err == nil && existing != nil {
		if existing.Deleted {
			s.writeErr(w, http.StatusConflict, "roleId is reserved by a deleted role")
		} else {
			s.writeErr(w, http.StatusConflict, "role already exists")
		}
		return
	}
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	rec.Etag = randomID(16)
	data, err := json.Marshal(rec)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.Put(NamespaceRoles, rec.Name, data); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, fullRecordMap(&rec))
}

func (s *Service) getRole(w http.ResponseWriter, project, roleID string) {
	rec, err := s.loadRole(project, roleID)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "role not found")
		return
	}
	s.writeJSON(w, http.StatusOK, fullRecordMap(rec))
}

func parsePageSize(raw string, defaultSize, max int) (int, error) {
	if raw == "" {
		return defaultSize, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("pageSize must be a positive integer")
	}
	if n > max {
		n = max
	}
	return n, nil
}

func (s *Service) listRoles(w http.ResponseWriter, r *http.Request, project string) {
	prefix := fmt.Sprintf("projects/%s/roles/", project)
	all, err := s.store.List(NamespaceRoles, prefix)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	recs := make([]*roleRecord, 0, len(all))
	for _, v := range all {
		var rec roleRecord
		if json.Unmarshal(v, &rec) != nil {
			continue
		}
		recs = append(recs, &rec)
	}
	if r.URL.Query().Get("showDeleted") != "true" {
		var filtered []*roleRecord
		for _, rec := range recs {
			if !rec.Deleted {
				filtered = append(filtered, rec)
			}
		}
		recs = filtered
	}
	sort.Slice(recs, func(i, j int) bool {
		return roleIDFromName(recs[i].Name) < roleIDFromName(recs[j].Name)
	})
	pageSize, err := parsePageSize(r.URL.Query().Get("pageSize"), 300, 1000)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cursor := r.URL.Query().Get("pageToken")
	if cursor != "" {
		var kept []*roleRecord
		for _, rec := range recs {
			if roleIDFromName(rec.Name) > cursor {
				kept = append(kept, rec)
			}
		}
		recs = kept
	}
	total := len(recs)
	page := recs
	if total > pageSize {
		page = page[:pageSize]
	}
	view := r.URL.Query().Get("view")
	out := make([]map[string]any, 0, len(page))
	for _, rec := range page {
		if view == "FULL" {
			out = append(out, fullRecordMap(rec))
		} else {
			out = append(out, basicRecordMap(rec))
		}
	}
	resp := map[string]any{"roles": out}
	if len(page) < total && len(page) > 0 {
		resp["nextPageToken"] = roleIDFromName(page[len(page)-1].Name)
	}
	s.writeJSON(w, http.StatusOK, resp)
}

func (s *Service) patchRole(w http.ResponseWriter, r *http.Request, project, roleID string) {
	rec, err := s.loadRole(project, roleID)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "role not found")
		return
	}
	if rec.Deleted {
		s.writeErr(w, http.StatusConflict, "cannot update a deleted role")
		return
	}
	if etag := r.URL.Query().Get("etag"); etag != "" && etag != rec.Etag {
		s.writeErr(w, http.StatusConflict, "stale etag")
		return
	}
	var body struct {
		Title               *string   `json:"title"`
		Description         *string   `json:"description"`
		Stage               *string   `json:"stage"`
		IncludedPermissions *[]string `json:"includedPermissions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	mask := r.URL.Query().Get("updateMask")
	if mask == "" {
		// No mask: the body replaces title, description, stage and
		// includedPermissions in every write.
		if body.Title != nil {
			rec.Title = *body.Title
		} else {
			rec.Title = ""
		}
		if body.Description != nil {
			rec.Description = *body.Description
		} else {
			rec.Description = ""
		}
		if body.Stage != nil {
			rec.Stage = normalizeStage(*body.Stage)
		} else {
			rec.Stage = ""
		}
		if body.IncludedPermissions != nil {
			rec.IncludedPermissions = *body.IncludedPermissions
		} else {
			rec.IncludedPermissions = nil
		}
	} else {
		for _, m := range strings.Split(mask, ",") {
			m = strings.TrimSpace(m)
			if m == "" {
				continue
			}
			switch m {
			case "title":
				if body.Title != nil {
					rec.Title = *body.Title
				}
			case "description":
				if body.Description != nil {
					rec.Description = *body.Description
				}
			case "stage":
				if body.Stage != nil {
					rec.Stage = normalizeStage(*body.Stage)
				}
			case "includedPermissions":
				if body.IncludedPermissions != nil {
					rec.IncludedPermissions = *body.IncludedPermissions
				}
			default:
				s.writeErr(w, http.StatusBadRequest, "unknown updateMask field: "+m)
				return
			}
		}
	}
	if !s.validateRoleFields(w, rec) {
		return
	}
	rec.Etag = randomID(16)
	data, err := json.Marshal(rec)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.Put(NamespaceRoles, rec.Name, data); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, fullRecordMap(rec))
}

func (s *Service) deleteRole(w http.ResponseWriter, r *http.Request, project, roleID string) {
	rec, err := s.loadRole(project, roleID)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "role not found")
		return
	}
	if rec.Deleted {
		s.writeErr(w, http.StatusConflict, "role is already deleted")
		return
	}
	if etag := r.URL.Query().Get("etag"); etag != "" && etag != rec.Etag {
		s.writeErr(w, http.StatusConflict, "stale etag")
		return
	}
	rec.Deleted = true
	rec.Etag = randomID(16)
	data, err := json.Marshal(rec)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.Put(NamespaceRoles, rec.Name, data); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, fullRecordMap(rec))
}

func (s *Service) undeleteRole(w http.ResponseWriter, r *http.Request, project, roleID string) {
	rec, err := s.loadRole(project, roleID)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "role not found")
		return
	}
	if !rec.Deleted {
		s.writeErr(w, http.StatusConflict, "role is not deleted")
		return
	}
	var body struct {
		Etag string `json:"etag"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	if body.Etag != "" && body.Etag != rec.Etag {
		s.writeErr(w, http.StatusConflict, "stale etag")
		return
	}
	rec.Deleted = false
	rec.Etag = randomID(16)
	data, err := json.Marshal(rec)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.Put(NamespaceRoles, rec.Name, data); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, fullRecordMap(rec))
}

// --- roles (predefined catalog) -------------------------------------------

type catalogRole struct {
	Name                string
	Title               string
	Description         string
	IncludedPermissions []string
	Stage               string
}

// predefinedRoles is the static catalog of well-known predefined roles.
// It is not stored: no storage means no mutations and no drift.
var predefinedRoles = []catalogRole{
	{Name: "owner", Title: "Project Owner", Description: "Grants full access to the project.", IncludedPermissions: []string{"resourcemanager.projects.get", "resourcemanager.projects.update", "resourcemanager.projects.setIamPolicy"}, Stage: "GA"},
	{Name: "editor", Title: "Project Editor", Description: "Grants edit access to all resources in the project.", IncludedPermissions: []string{"resourcemanager.projects.get", "resourcemanager.projects.update"}, Stage: "GA"},
	{Name: "viewer", Title: "Project Viewer", Description: "Grants read-only access to all resources in the project.", IncludedPermissions: []string{"resourcemanager.projects.get"}, Stage: "GA"},
	{Name: "browser", Title: "Project Browser", Description: "Grants read-only access to a subset of resources.", IncludedPermissions: []string{"resourcemanager.projects.get"}, Stage: "ALPHA"},
	{Name: "commenter", Title: "Project Commenter", Description: "Grants access to add comments.", IncludedPermissions: []string{"resourcemanager.projects.get"}, Stage: "ALPHA"},
	{Name: "configEditor", Title: "Config Editor", Description: "Grants edit access to project configuration.", IncludedPermissions: []string{"resourcemanager.projects.update"}, Stage: "BETA"},
	{Name: "configViewer", Title: "Config Viewer", Description: "Grants read-only access to project configuration.", IncludedPermissions: []string{"resourcemanager.projects.get"}, Stage: "BETA"},
	{Name: "iam.serviceAccountUser", Title: "Service Account User", Description: "Grants use of a service account.", IncludedPermissions: []string{"iam.serviceAccounts.get"}, Stage: "GA"},
	{Name: "iam.serviceAccountAdmin", Title: "Service Account Admin", Description: "Grants full control of service accounts.", IncludedPermissions: []string{"iam.serviceAccounts.get", "iam.serviceAccounts.update", "iam.serviceAccounts.delete"}, Stage: "GA"},
	{Name: "iam.roleViewer", Title: "Role Viewer", Description: "Grants read-only access to custom roles.", IncludedPermissions: []string{"resourcemanager.projects.get"}, Stage: "GA"},
	{Name: "iam.roleAdmin", Title: "Role Admin", Description: "Grants full control of custom roles.", IncludedPermissions: []string{"resourcemanager.projects.get"}, Stage: "GA"},
	{Name: "resourcemanager.projectIamViewer", Title: "Project IAM Viewer", Description: "Grants read-only access to a project's IAM policy.", IncludedPermissions: []string{"resourcemanager.projects.get"}, Stage: "GA"},
	{Name: "resourcemanager.projectIamAdmin", Title: "Project IAM Admin", Description: "Grants admin access to a project's IAM policy.", IncludedPermissions: []string{"resourcemanager.projects.setIamPolicy"}, Stage: "GA"},
	{Name: "resourcemanager.projectDeleter", Title: "Project Deleter", Description: "Grants deletion of a project.", IncludedPermissions: []string{"resourcemanager.projects.delete"}, Stage: "GA"},
}

func catalogByName(name string) *catalogRole {
	for i := range predefinedRoles {
		if predefinedRoles[i].Name == name {
			return &predefinedRoles[i]
		}
	}
	return nil
}

func fullCatalogEntry(c *catalogRole) map[string]any {
	m := map[string]any{
		"name":                "roles/" + c.Name,
		"title":               c.Title,
		"description":         c.Description,
		"includedPermissions": c.IncludedPermissions,
	}
	if c.Stage != "" && c.Stage != roleStageAlpha {
		m["stage"] = c.Stage
	}
	if c.Description == "" {
		delete(m, "description")
	}
	if len(c.IncludedPermissions) == 0 {
		delete(m, "includedPermissions")
	}
	return m
}

func basicCatalogEntry(c *catalogRole) map[string]any {
	m := map[string]any{
		"name":        "roles/" + c.Name,
		"title":       c.Title,
		"description": c.Description,
	}
	if c.Stage != "" && c.Stage != roleStageAlpha {
		m["stage"] = c.Stage
	}
	if c.Description == "" {
		delete(m, "description")
	}
	return m
}

func (s *Service) HandleRolesV1(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 1 {
		return false
	}
	if parts[0] == "roles:queryGrantableRoles" {
		if r.Method != http.MethodPost {
			s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.queryGrantableRoles(w, r)
		return true
	}
	if parts[0] != "roles" {
		return false
	}
	if len(parts) == 1 || (len(parts) == 2 && parts[1] == "") {
		if r.Method != http.MethodGet {
			s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.listPredefinedRoles(w, r)
		return true
	}
	if len(parts) != 2 {
		return false
	}
	roleName := parts[1]
	if strings.HasPrefix(roleName, "roles/") {
		roleName = roleName[len("roles/"):]
	}
	if r.Method != http.MethodGet {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	s.getPredefinedRole(w, roleName)
	return true
}

func (s *Service) listPredefinedRoles(w http.ResponseWriter, r *http.Request) {
	view := r.URL.Query().Get("view")
	sort.Slice(predefinedRoles, func(i, j int) bool {
		return predefinedRoles[i].Name < predefinedRoles[j].Name
	})
	pageSize, err := parsePageSize(r.URL.Query().Get("pageSize"), 300, 1000)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cursor := r.URL.Query().Get("pageToken")
	active := make([]catalogRole, 0, len(predefinedRoles))
	for _, c := range predefinedRoles {
		if cursor == "" || c.Name > cursor {
			active = append(active, c)
		}
	}
	total := len(active)
	page := active
	if total > pageSize {
		page = page[:pageSize]
	}
	out := make([]map[string]any, 0, len(page))
	for _, c := range page {
		c := c
		if view == "FULL" {
			out = append(out, fullCatalogEntry(&c))
		} else {
			out = append(out, basicCatalogEntry(&c))
		}
	}
	resp := map[string]any{"roles": out}
	if len(page) < total && len(page) > 0 {
		resp["nextPageToken"] = page[len(page)-1].Name
	}
	s.writeJSON(w, http.StatusOK, resp)
}

func (s *Service) getPredefinedRole(w http.ResponseWriter, roleName string) {
	c := catalogByName(roleName)
	if c == nil {
		s.writeErr(w, http.StatusNotFound, "role not found")
		return
	}
	s.writeJSON(w, http.StatusOK, fullCatalogEntry(c))
}

func (s *Service) queryGrantableRoles(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FullResourceName string `json:"fullResourceName"`
		PageSize         int    `json:"pageSize"`
		PageToken        string `json:"pageToken"`
		View             string `json:"view"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(body.FullResourceName) == "" {
		s.writeErr(w, http.StatusBadRequest, "fullResourceName is required")
		return
	}
	resource := strings.TrimPrefix(body.FullResourceName, "//iam.googleapis.com/")
	segs := strings.Split(resource, "/")
	var avail []catalogRole
	if len(segs) >= 2 && segs[0] == "projects" {
		sort.Slice(predefinedRoles, func(i, j int) bool {
			return predefinedRoles[i].Name < predefinedRoles[j].Name
		})
		avail = make([]catalogRole, 0, len(predefinedRoles))
		for _, c := range predefinedRoles {
			if body.PageToken == "" || c.Name > body.PageToken {
				avail = append(avail, c)
			}
		}
	}
	pageSize := body.PageSize
	if pageSize <= 0 {
		pageSize = 300
	}
	if pageSize > 1000 {
		pageSize = 1000
	}
	total := len(avail)
	page := avail
	if total > pageSize {
		page = page[:pageSize]
	}
	out := make([]map[string]any, 0, len(page))
	for _, c := range page {
		c := c
		if body.View == "FULL" {
			out = append(out, fullCatalogEntry(&c))
		} else {
			out = append(out, basicCatalogEntry(&c))
		}
	}
	resp := map[string]any{"roles": out}
	if len(page) < total && len(page) > 0 {
		resp["nextPageToken"] = page[len(page)-1].Name
	}
	s.writeJSON(w, http.StatusOK, resp)
}
