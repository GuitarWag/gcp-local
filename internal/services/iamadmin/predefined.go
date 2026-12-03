package iamadmin

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
)

// --- roles (predefined catalog) ────────────────────────────────-----------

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
	{Name: "owner", Title: "Project Owner", Description: "Grants full access to the project.", IncludedPermissions: []string{permProjectsGet, permProjectsUpdate, "resourcemanager.projects.setIamPolicy"}, Stage: "GA"},
	{Name: "editor", Title: "Project Editor", Description: "Grants edit access to all resources in the project.", IncludedPermissions: []string{permProjectsGet, permProjectsUpdate}, Stage: "GA"},
	{Name: "viewer", Title: "Project Viewer", Description: "Grants read-only access to all resources in the project.", IncludedPermissions: []string{permProjectsGet}, Stage: "GA"},
	{Name: "browser", Title: "Project Browser", Description: "Grants read-only access to a subset of resources.", IncludedPermissions: []string{permProjectsGet}, Stage: "ALPHA"},
	{Name: "commenter", Title: "Project Commenter", Description: "Grants access to add comments.", IncludedPermissions: []string{permProjectsGet}, Stage: "ALPHA"},
	{Name: "configEditor", Title: "Config Editor", Description: "Grants edit access to project configuration.", IncludedPermissions: []string{permProjectsUpdate}, Stage: "BETA"},
	{Name: "configViewer", Title: "Config Viewer", Description: "Grants read-only access to project configuration.", IncludedPermissions: []string{permProjectsGet}, Stage: "BETA"},
	{Name: "iam.serviceAccountUser", Title: "Service Account User", Description: "Grants use of a service account.", IncludedPermissions: []string{"iam.serviceAccounts.get"}, Stage: "GA"},
	{Name: "iam.serviceAccountAdmin", Title: "Service Account Admin", Description: "Grants full control of service accounts.", IncludedPermissions: []string{"iam.serviceAccounts.get", "iam.serviceAccounts.update", "iam.serviceAccounts.delete"}, Stage: "GA"},
	{Name: "iam.roleViewer", Title: "Role Viewer", Description: "Grants read-only access to custom roles.", IncludedPermissions: []string{permProjectsGet}, Stage: "GA"},
	{Name: "iam.roleAdmin", Title: "Role Admin", Description: "Grants full control of custom roles.", IncludedPermissions: []string{permProjectsGet}, Stage: "GA"},
	{Name: "resourcemanager.projectIamViewer", Title: "Project IAM Viewer", Description: "Grants read-only access to a project's IAM policy.", IncludedPermissions: []string{permProjectsGet}, Stage: "GA"},
	{Name: "resourcemanager.projectIamAdmin", Title: "Project IAM Admin", Description: "Grants admin access to a project's IAM policy.", IncludedPermissions: []string{"resourcemanager.projects.setIamPolicy"}, Stage: "GA"},
	{Name: "resourcemanager.projectDeleter", Title: "Project Deleter", Description: "Grants deletion of a project.", IncludedPermissions: []string{"resourcemanager.projects.delete"}, Stage: "GA"},
}

func init() {
	sort.Slice(predefinedRoles, func(i, j int) bool {
		return predefinedRoles[i].Name < predefinedRoles[j].Name
	})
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
		fieldName:          segmentRolesPrefix + c.Name,
		fieldTitle:         c.Title,
		fieldDescription:   c.Description,
		fieldIncludedPerms: c.IncludedPermissions,
	}
	if c.Stage != "" && c.Stage != roleStageAlpha {
		m[fieldStage] = c.Stage
	}
	if c.Description == "" {
		delete(m, fieldDescription)
	}
	if len(c.IncludedPermissions) == 0 {
		delete(m, fieldIncludedPerms)
	}
	return m
}

func basicCatalogEntry(c *catalogRole) map[string]any {
	m := map[string]any{
		fieldName:        segmentRolesPrefix + c.Name,
		fieldTitle:       c.Title,
		fieldDescription: c.Description,
	}
	if c.Stage != "" && c.Stage != roleStageAlpha {
		m[fieldStage] = c.Stage
	}
	if c.Description == "" {
		delete(m, fieldDescription)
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
	if parts[0] != segmentRoles {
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
	roleName = strings.TrimPrefix(roleName, segmentRolesPrefix)
	if r.Method != http.MethodGet {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	s.getPredefinedRole(w, roleName)
	return true
}

func (s *Service) listPredefinedRoles(w http.ResponseWriter, r *http.Request) {
	view := r.URL.Query().Get("view")
	pageSize, err := parsePageSize(r.URL.Query().Get("pageSize"), 300, 1000)
	if err != nil {
		s.writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, err.Error())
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
		if view == viewFull {
			out = append(out, fullCatalogEntry(&c))
		} else {
			out = append(out, basicCatalogEntry(&c))
		}
	}
	resp := map[string]any{segmentRoles: out}
	if len(page) < total && len(page) > 0 {
		resp["nextPageToken"] = page[len(page)-1].Name
	}
	s.writeJSON(w, http.StatusOK, resp)
}

func (s *Service) getPredefinedRole(w http.ResponseWriter, roleName string) {
	c := catalogByName(roleName)
	if c == nil {
		s.writeErrStatus(w, http.StatusNotFound, statusNotFound, "role not found")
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
		s.writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, "invalid json")
		return
	}
	if strings.TrimSpace(body.FullResourceName) == "" {
		s.writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, "fullResourceName is required")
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
	if pageSize > 3000 {
		pageSize = 3000
	}
	total := len(avail)
	page := avail
	if total > pageSize {
		page = page[:pageSize]
	}
	out := make([]map[string]any, 0, len(page))
	for _, c := range page {
		if body.View == viewFull {
			out = append(out, fullCatalogEntry(&c))
		} else {
			out = append(out, basicCatalogEntry(&c))
		}
	}
	resp := map[string]any{segmentRoles: out}
	if len(page) < total && len(page) > 0 {
		resp["nextPageToken"] = page[len(page)-1].Name
	}
	s.writeJSON(w, http.StatusOK, resp)
}
