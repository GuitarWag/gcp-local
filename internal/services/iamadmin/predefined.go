package iamadmin

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
)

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
	resource := body.FullResourceName
	if i := strings.Index(resource, "//"); i >= 0 {
		if j := strings.Index(resource[i+2:], "/"); j >= 0 {
			resource = resource[i+2+j+1:]
		}
	}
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
