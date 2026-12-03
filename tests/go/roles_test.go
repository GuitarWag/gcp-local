package gcplocaltest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	credentialspb "cloud.google.com/go/iam/credentials/apiv1/credentialspb"
	"google.golang.org/api/googleapi"
	iam "google.golang.org/api/iam/v1"
	"google.golang.org/api/option"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// rolesSDK builds an iam v1 REST client bound to the emulator.
func rolesSDK(t *testing.T, em *testutil.Emulator) *iam.Service {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	svc, err := iam.NewService(ctx,
		option.WithEndpoint("http://"+em.Host),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("iam client: %v", err)
	}
	return svc
}

func rawReq(t *testing.T, method, url, body string) (int, []byte) {
	t.Helper()
	var req *http.Request
	var err error
	if body != "" {
		req, err = http.NewRequest(method, url, strings.NewReader(body))
	} else {
		req, err = http.NewRequest(method, url, nil)
	}
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, respBody
}

func gcpErrStatus(t *testing.T, code int, body []byte) (string, string, int) {
	t.Helper()
	var parsed struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("body not JSON: %v (%s)", err, body)
	}
	if parsed.Error.Code != code {
		t.Fatalf("code = %d, want %d (body %s)", parsed.Error.Code, code, body)
	}
	return parsed.Error.Status, parsed.Error.Message, code
}

func assertNoErrorBody(t *testing.T, code int, body []byte) {
	t.Helper()
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("body not JSON: %v (%s)", err, body)
	}
	if _, ok := parsed["error"]; ok {
		t.Fatalf("unexpected error body: %s", body)
	}
}

// createServiceAccountRaw creates an account through the iamadmin REST
// surface and returns its email.
func createServiceAccountRaw(t *testing.T, em *testutil.Emulator, accountID string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"accountId":      accountID,
		"serviceAccount": map[string]any{"displayName": accountID},
	})
	url := em.URL("/v1/projects/" + project + "/serviceAccounts")
	code, respBody := rawReq(t, http.MethodPost, url, string(body))
	if code != http.StatusOK {
		t.Fatalf("create service account: status %d body %s", code, respBody)
	}
	var sa struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal(respBody, &sa); err != nil {
		t.Fatalf("decode service account: %v (%s)", err, respBody)
	}
	if sa.Email == "" {
		t.Fatalf("created service account has no email: %s", respBody)
	}
	return sa.Email
}

func disableEnableRaw(t *testing.T, em *testutil.Emulator, projectArg, resource, action string) (int, []byte) {
	t.Helper()
	url := em.URL(fmt.Sprintf("/v1/projects/%s/serviceAccounts/%s:%s", projectArg, resource, action))
	return rawReq(t, http.MethodPost, url, "{}")
}

func signJwtFor(t *testing.T, em *testutil.Emulator, email string) (*string, error) {
	t.Helper()
	c := signClient(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	payload := fmt.Sprintf(`{"iss":"%s","aud":"https://example.com","exp":%d}`, email, time.Now().Unix()+3600)
	resp, err := c.SignJwt(ctx, &credentialspb.SignJwtRequest{
		Name:    "projects/-/serviceAccounts/" + email,
		Payload: payload,
	})
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.SignedJwt == "" {
		t.Fatalf("signJwt returned empty token")
	}
	return &resp.SignedJwt, nil
}

func signJwtCode(t *testing.T, em *testutil.Emulator, email string) (int, string) {
	t.Helper()
	_, err := signJwtFor(t, em, email)
	if err == nil {
		return 200, ""
	}
	var apiErr *googleapi.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected googleapi.Error, got %v", err)
	}
	return apiErr.Code, apiErr.Body
}

// --- iamcredentials refusal on disabled accounts -----------------------------

func TestServiceAccountDisable(t *testing.T) {
	em := testutil.Start(t)

	t.Run("signJwt lifecycle", func(t *testing.T) {
		email := createServiceAccountRaw(t, em, "sa-lifecycle")

		code, _ := signJwtCode(t, em, email)
		if code != 200 {
			t.Fatalf("signJwt before disable: code %d, want 200", code)
		}

		disableCode, disableBody := disableEnableRaw(t, em, project, email, "disable")
		if disableCode != 200 {
			t.Fatalf("disable: status %d body %s", disableCode, disableBody)
		}

		code, body := signJwtCode(t, em, email)
		if code != 404 {
			t.Fatalf("signJwt after disable: code %d, want 404 (body %s)", code, body)
		}
		if !strings.Contains(body, "Account disabled") {
			t.Errorf("signJwt 404 body %q does not contain \"Account disabled\"", body)
		}

		enableCode, enableBody := disableEnableRaw(t, em, project, email, "enable")
		if enableCode != 200 {
			t.Fatalf("enable: status %d body %s", enableCode, enableBody)
		}

		code, _ = signJwtCode(t, em, email)
		if code != 200 {
			t.Fatalf("signJwt after enable: code %d, want 200", code)
		}
	})

	t.Run("disable is idempotent", func(t *testing.T) {
		email := createServiceAccountRaw(t, em, "sa-idempotent")

		for i := 0; i < 2; i++ {
			code, body := disableEnableRaw(t, em, project, email, "disable")
			if code != 200 {
				t.Fatalf("disable #%d: status %d body %s", i+1, code, body)
			}
		}
		for i := 0; i < 2; i++ {
			code, body := disableEnableRaw(t, em, project, email, "enable")
			if code != 200 {
				t.Fatalf("enable #%d: status %d body %s", i+1, code, body)
			}
		}
	})

	t.Run("unknown account via concrete project", func(t *testing.T) {
		code, body := disableEnableRaw(t, em, project, "no-such@local-project.iam.gserviceaccount.com", "disable")
		if code != 404 {
			t.Fatalf("disable unknown: status %d, want 404 (body %s)", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 404, body); status != "NOT_FOUND" {
			t.Errorf("disable unknown: status %q, want NOT_FOUND", status)
		}
	})

	t.Run("unknown account via wildcard project", func(t *testing.T) {
		code, body := disableEnableRaw(t, em, "-", "no-such@local-project.iam.gserviceaccount.com", "disable")
		if code != 403 {
			t.Fatalf("disable unknown wildcard: status %d, want 403 (body %s)", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 403, body); status != "PERMISSION_DENIED" {
			t.Errorf("disable unknown wildcard: status %q, want PERMISSION_DENIED", status)
		}
	})
}

// --- projects.roles via the SDK ----------------------------------------------

func createRoleSDK(t *testing.T, svc *iam.Service, roleID string, title string, perms []string) *iam.Role {
	t.Helper()
	role, err := svc.Projects.Roles.Create("projects/"+project, &iam.CreateRoleRequest{
		Role:   &iam.Role{Title: title, Description: "", IncludedPermissions: perms},
		RoleId: roleID,
	}).Do()
	if err != nil {
		t.Fatalf("create role %q: %v", roleID, err)
	}
	return role
}

func roleName(roleID string) string {
	return "projects/" + project + "/roles/" + roleID
}

func TestRoles(t *testing.T) {
	em := testutil.Start(t)
	svc := rolesSDK(t, em)

	t.Run("create get list patch delete undelete", func(t *testing.T) {
		created := createRoleSDK(t, svc, "testroles_alpha", "Test Alpha", []string{"roles.test.one", "roles.test.two"})
		if created.Name != roleName("testroles_alpha") {
			t.Errorf("create returned name %q, want %q", created.Name, roleName("testroles_alpha"))
		}
		if created.Etag == "" {
			t.Errorf("create returned empty etag")
		}
		if created.Title != "Test Alpha" {
			t.Errorf("create returned title %q, want %q", created.Title, "Test Alpha")
		}

		// Get the role back; the emulator returns the full record.
		got, err := svc.Projects.Roles.Get(roleName("testroles_alpha")).Do()
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if got.Title != "Test Alpha" || len(got.IncludedPermissions) != 2 {
			t.Errorf("get = %+v", got)
		}
		if got.Etag != created.Etag {
			t.Errorf("get etag %q != create etag %q", got.Etag, created.Etag)
		}

		// Patch with updateMask; the untouched permissions survive.
		patched, err := svc.Projects.Roles.Patch(roleName("testroles_alpha"), &iam.Role{Title: "Test Alpha Patched"}).UpdateMask("title").Do()
		if err != nil {
			t.Fatalf("patch: %v", err)
		}
		if patched.Title != "Test Alpha Patched" {
			t.Errorf("patch title = %q", patched.Title)
		}
		if len(patched.IncludedPermissions) != 2 {
			t.Errorf("patch dropped permissions: %v", patched.IncludedPermissions)
		}
		if patched.Etag == created.Etag {
			t.Errorf("patch etag unchanged after write")
		}

		// Patch without a mask: the body replaces everything.
		replaced, err := svc.Projects.Roles.Patch(roleName("testroles_alpha"), &iam.Role{Title: "Replaced"}).Do()
		if err != nil {
			t.Fatalf("unmasked patch: %v", err)
		}
		if replaced.Title != "Replaced" {
			t.Errorf("unmasked patch title = %q", replaced.Title)
		}
		if len(replaced.IncludedPermissions) != 0 {
			t.Errorf("unmasked patch did not clear permissions: %v", replaced.IncludedPermissions)
		}

		// Fresh role for the delete / undelete leg.
		doomed, err := svc.Projects.Roles.Create("projects/"+project, &iam.CreateRoleRequest{
			Role:   &iam.Role{Title: "Doomed", IncludedPermissions: []string{"roles.test.delete"}},
			RoleId: "testroles_doomed",
		}).Do()
		if err != nil {
			t.Fatalf("create doomed role: %v", err)
		}
		if doomed.Etag == "" {
			t.Fatalf("doomed role has no etag")
		}

		deleted, err := svc.Projects.Roles.Delete(roleName("testroles_doomed")).Etag(doomed.Etag).Do()
		if err != nil {
			t.Fatalf("delete: %v", err)
		}
		if !deleted.Deleted {
			t.Errorf("delete response deleted = false, want true")
		}
		if deleted.Etag == doomed.Etag {
			t.Errorf("delete etag unchanged after write")
		}

		// Undelete restores the role and bumps the etag.
		undeleted, err := svc.Projects.Roles.Undelete(roleName("testroles_doomed"), &iam.UndeleteRoleRequest{Etag: deleted.Etag}).Do()
		if err != nil {
			t.Fatalf("undelete: %v", err)
		}
		if undeleted.Deleted {
			t.Errorf("undelete response deleted = true, want false")
		}
		if undeleted.Etag == deleted.Etag {
			t.Errorf("undelete etag unchanged after write")
		}
	})

	t.Run("mixed-case roleId", func(t *testing.T) {
		created := createRoleSDK(t, svc, "myCustomRole", "Mixed Case", []string{"roles.test.mixed"})
		if created.Name != roleName("myCustomRole") {
			t.Errorf("create returned name %q, want %q", created.Name, roleName("myCustomRole"))
		}

		got, err := svc.Projects.Roles.Get(roleName("myCustomRole")).Do()
		if err != nil {
			t.Fatalf("get mixed-case role: %v", err)
		}
		if got.Title != "Mixed Case" {
			t.Errorf("get title = %q, want %q", got.Title, "Mixed Case")
		}
	})

	t.Run("list pagination and soft-delete visibility", func(t *testing.T) {
		for _, id := range []string{"testroles_list_a", "testroles_list_b", "testroles_list_c", "testroles_list_d"} {
			createRoleSDK(t, svc, id, "List "+id, []string{"roles.test.list"})
		}

		page1, err := svc.Projects.Roles.List("projects/" + project).PageSize(2).View("BASIC").Do()
		if err != nil {
			t.Fatalf("list page 1: %v", err)
		}
		if len(page1.Roles) != 2 {
			t.Fatalf("page 1 has %d roles, want 2 (%v)", len(page1.Roles), page1.Roles)
		}
		for _, r := range page1.Roles {
			if len(r.IncludedPermissions) != 0 {
				t.Errorf("BASIC view role %q carries includedPermissions %v", r.Name, r.IncludedPermissions)
			}
		}
		if page1.NextPageToken == "" {
			t.Fatalf("page 1 has no nextPageToken")
		}

		seen := map[string]int{}
		token := page1.NextPageToken
		for i := 0; i < 10; i++ {
			if token == "" {
				break
			}
			page, err := svc.Projects.Roles.List("projects/" + project).PageSize(2).PageToken(token).View("BASIC").Do()
			if err != nil {
				t.Fatalf("list page %d: %v", i+2, err)
			}
			for _, r := range page.Roles {
				if len(r.IncludedPermissions) != 0 {
					t.Errorf("BASIC view role %q carries includedPermissions %v", r.Name, r.IncludedPermissions)
				}
				last := r.Name[strings.LastIndex(r.Name, "/")+1:]
				seen[last]++
			}
			token = page.NextPageToken
		}
		for _, id := range []string{"testroles_list_a", "testroles_list_b", "testroles_list_c", "testroles_list_d"} {
			if seen[id] != 1 {
				t.Errorf("role %s appeared %d times across pages", id, seen[id])
			}
		}
		_ = page1

		// BASIC view omits includedPermissions; FULL view returns them.
		full, err := svc.Projects.Roles.List("projects/" + project).View("FULL").Do()
		if err != nil {
			t.Fatalf("full list: %v", err)
		}
		ful6 := 0
		for _, r := range full.Roles {
			if len(r.IncludedPermissions) > 0 {
				ful6++
			}
		}
		if ful6 == 0 {
			t.Errorf("FULL view returned no role with includedPermissions")
		}

		// Soft delete: deleted roles are hidden unless showDeleted=true.
		doomed2, err := svc.Projects.Roles.Create("projects/"+project, &iam.CreateRoleRequest{
			Role:   &iam.Role{Title: "To Delete"},
			RoleId: "testroles_hidden",
		}).Do()
		if err != nil {
			t.Fatalf("create hidden role: %v", err)
		}
		if _, err := svc.Projects.Roles.Delete(roleName("testroles_hidden")).Etag(doomed2.Etag).Do(); err != nil {
			t.Fatalf("delete hidden role: %v", err)
		}

		visible, err := svc.Projects.Roles.List("projects/" + project).View("BASIC").Do()
		if err != nil {
			t.Fatalf("list after delete: %v", err)
		}
		for _, r := range visible.Roles {
			if strings.HasSuffix(r.Name, "/roles/testroles_hidden") {
				t.Errorf("deleted role visible in default list")
			}
		}

		shown, err := svc.Projects.Roles.List("projects/" + project).ShowDeleted(true).View("FULL").Do()
		if err != nil {
			t.Fatalf("list showDeleted: %v", err)
		}
		found := false
		for _, r := range shown.Roles {
			if strings.HasSuffix(r.Name, "/roles/testroles_hidden") {
				found = true
				if !r.Deleted {
					t.Errorf("hidden role shown with deleted=false")
				}
			}
		}
		if !found {
			t.Errorf("showDeleted=true did not include the deleted role")
		}
	})
}

func TestRolesRawHTTPErrors(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/v1/projects/" + project + "/roles")

	createRoleRaw := func(body string) (int, []byte) {
		return rawReq(t, http.MethodPost, base, body)
	}

	t.Run("validation", func(t *testing.T) {
		// Bad roleId: letters, digits, underscore and dot only, 3-64 chars.
		code, body := createRoleRaw(`{"roleId":"BAD!","role":{"title":"x"}}`)
		if code != 400 {
			t.Fatalf("bad roleId: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 400, body); status != "INVALID_ARGUMENT" {
			t.Errorf("bad roleId: status %q, want INVALID_ARGUMENT", status)
		}
		// Hyphen is not allowed.
		code, body = createRoleRaw(`{"roleId":"bad-id","role":{"title":"x"}}`)
		if code != 400 {
			t.Fatalf("hyphen roleId: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 400, body); status != "INVALID_ARGUMENT" {
			t.Errorf("hyphen roleId: status %q, want INVALID_ARGUMENT", status)
		}
		// Too short (2 chars).
		code, body = createRoleRaw(`{"roleId":"ab","role":{"title":"x"}}`)
		if code != 400 {
			t.Fatalf("short roleId: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 400, body); status != "INVALID_ARGUMENT" {
			t.Errorf("short roleId: status %q, want INVALID_ARGUMENT", status)
		}
		// Oversize title (>100 bytes).
		code, body = createRoleRaw(`{"roleId":"toolong_title","role":{"title":"` + strings.Repeat("t", 101) + `"}}`)
		if code != 400 {
			t.Fatalf("oversize title: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 400, body); status != "INVALID_ARGUMENT" {
			t.Errorf("oversize title: status %q, want INVALID_ARGUMENT", status)
		}
		// Oversize description (>300 bytes).
		code, body = createRoleRaw(`{"roleId":"toolong_desc","role":{"title":"x","description":"` + strings.Repeat("d", 301) + `"}}`)
		if code != 400 {
			t.Fatalf("oversize description: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 400, body); status != "INVALID_ARGUMENT" {
			t.Errorf("oversize description: status %q, want INVALID_ARGUMENT", status)
		}
		// Permissions containing '*'.
		code, body = createRoleRaw(`{"roleId":"glob_role","role":{"title":"x","includedPermissions":["roles.test.*"]}}`)
		if code != 400 {
			t.Fatalf("wildcard permission: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 400, body); status != "INVALID_ARGUMENT" {
			t.Errorf("wildcard permission: status %q, want INVALID_ARGUMENT", status)
		}
		// More than 3000 includedPermissions.
		perms := make([]string, 3001)
		for i := range perms {
			perms[i] = fmt.Sprintf("roles.test.perm%d", i)
		}
		permsJSON, _ := json.Marshal(perms)
		code, body = createRoleRaw(`{"roleId":"too_many_perms","role":{"title":"x","includedPermissions":` + string(permsJSON) + `}}`)
		if code != 400 {
			t.Fatalf("too many permissions: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 400, body); status != "INVALID_ARGUMENT" {
			t.Errorf("too many permissions: status %q, want INVALID_ARGUMENT", status)
		}
	})

	t.Run("duplicate roleId", func(t *testing.T) {
		code, body := createRoleRaw(`{"roleId":"dupes_role","role":{"title":"x"}}`)
		if code != 200 {
			t.Fatalf("first create: status %d body %s", code, body)
		}
		code, body = createRoleRaw(`{"roleId":"dupes_role","role":{"title":"y"}}`)
		if code != 409 {
			t.Fatalf("duplicate create: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 409, body); status != "ALREADY_EXISTS" {
			t.Errorf("duplicate create: status %q, want ALREADY_EXISTS", status)
		}
	})

	t.Run("reservation after delete", func(t *testing.T) {
		code, body := createRoleRaw(`{"roleId":"reserved_role","role":{"title":"x"}}`)
		if code != 200 {
			t.Fatalf("create reserved role: status %d body %s", code, body)
		}
		code, body = rawReq(t, http.MethodDelete, base+"/reserved_role", "")
		if code != 200 {
			t.Fatalf("delete reserved role: status %d body %s", code, body)
		}
		code, body = createRoleRaw(`{"roleId":"reserved_role","role":{"title":"y"}}`)
		if code != 409 {
			t.Fatalf("reuse reserved role id: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 409, body); status != "FAILED_PRECONDITION" {
			t.Errorf("reuse reserved role id: status %q, want FAILED_PRECONDITION", status)
		}
	})

	t.Run("patch delete undelete of deleted role", func(t *testing.T) {
		code, body := createRoleRaw(`{"roleId":"gone_role","role":{"title":"x"}}`)
		if code != 200 {
			t.Fatalf("create gone role: status %d body %s", code, body)
		}
		code, body = rawReq(t, http.MethodDelete, base+"/gone_role", "")
		if code != 200 {
			t.Fatalf("delete gone role: status %d body %s", code, body)
		}

		code, body = rawReq(t, http.MethodPatch, base+"/gone_role", `{"title":"updated"}`)
		if code != 409 {
			t.Fatalf("patch deleted role: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 409, body); status != "FAILED_PRECONDITION" {
			t.Errorf("patch deleted role: status %q, want FAILED_PRECONDITION", status)
		}

		code, body = rawReq(t, http.MethodDelete, base+"/gone_role", "")
		if code != 409 {
			t.Fatalf("delete deleted role: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 409, body); status != "FAILED_PRECONDITION" {
			t.Errorf("delete deleted role: status %q, want FAILED_PRECONDITION", status)
		}

		code, body = rawReq(t, http.MethodPost, base+"/gone_role:undelete", `{}`)
		if code != 200 {
			t.Fatalf("undelete role with pending delete: status %d body %s", code, body)
		}

		// Active role: undelete is a 409.
		code, body = rawReq(t, http.MethodPost, base+"/gone_role:undelete", `{}`)
		if code != 409 {
			t.Fatalf("undelete active role: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 409, body); status != "FAILED_PRECONDITION" {
			t.Errorf("undelete active role: status %q, want FAILED_PRECONDITION", status)
		}
	})

	t.Run("stale etag", func(t *testing.T) {
		code, body := createRoleRaw(`{"roleId":"etag_role","role":{"title":"x"}}`)
		if code != 200 {
			t.Fatalf("create etag role: status %d body %s", code, body)
		}
		var created struct {
			Etag string `json:"etag"`
		}
		if err := json.Unmarshal(body, &created); err != nil {
			t.Fatalf("decode create: %v", err)
		}

		// Patch with a stale etag.
		code, body = rawReq(t, http.MethodPatch, base+"/etag_role?etag=not-the-etag", `{"title":"y"}`)
		if code != 409 {
			t.Fatalf("patch stale etag: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 409, body); status != "ABORTED" {
			t.Errorf("patch stale etag: status %q, want ABORTED", status)
		}

		// Delete with a stale etag.
		code, body = rawReq(t, http.MethodDelete, base+"/etag_role?etag=not-the-etag", "")
		if code != 409 {
			t.Fatalf("delete stale etag: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 409, body); status != "ABORTED" {
			t.Errorf("delete stale etag: status %q, want ABORTED", status)
		}

		// Undelete the role with a stale etag in the body.
		code, _ = rawReq(t, http.MethodDelete, base+"/etag_role", "")
		if code != 200 {
			t.Fatalf("delete etag role: status %d", code)
		}
		code, body = rawReq(t, http.MethodPost, base+"/etag_role:undelete", `{"etag":"not-the-etag"}`)
		if code != 409 {
			t.Fatalf("undelete stale etag: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 409, body); status != "ABORTED" {
			t.Errorf("undelete stale etag: status %q, want ABORTED", status)
		}

		// Undelete with the current etag, then delete with that etag works.
		code, body = rawReq(t, http.MethodGet, base+"/etag_role", "")
		if code != 200 {
			t.Fatalf("get etag role: status %d", code)
		}
		var current struct {
			Etag string `json:"etag"`
		}
		if err := json.Unmarshal(body, &current); err != nil {
			t.Fatalf("decode get: %v", err)
		}
		code, body = rawReq(t, http.MethodPost, base+"/etag_role:undelete", `{"etag":"`+current.Etag+`"}`)
		if code != 200 {
			t.Fatalf("undelete current etag: status %d body %s", code, body)
		}
		var restored struct {
			Etag    string `json:"etag"`
			Deleted bool   `json:"deleted"`
		}
		if err := json.Unmarshal(body, &restored); err != nil {
			t.Fatalf("decode undelete: %v", err)
		}
		if restored.Deleted {
			t.Errorf("undelete response deleted = true")
		}
		code, body = rawReq(t, http.MethodDelete, base+"/etag_role?etag="+restored.Etag, "")
		if code != 200 {
			t.Fatalf("delete current etag: status %d body %s", code, body)
		}
	})

	t.Run("bad pageSize", func(t *testing.T) {
		code, body := rawReq(t, http.MethodGet, base+"?pageSize=not-a-number", "")
		if code != 400 {
			t.Fatalf("bad pageSize: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 400, body); status != "INVALID_ARGUMENT" {
			t.Errorf("bad pageSize: status %q, want INVALID_ARGUMENT", status)
		}
	})

	t.Run("unknown role 404s", func(t *testing.T) {
		code, body := rawReq(t, http.MethodGet, base+"/no_such_role", "")
		if code != 404 {
			t.Fatalf("get unknown role: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 404, body); status != "NOT_FOUND" {
			t.Errorf("get unknown role: status %q, want NOT_FOUND", status)
		}

		code, body = rawReq(t, http.MethodPatch, base+"/no_such_role", `{"title":"y"}`)
		if code != 404 {
			t.Fatalf("patch unknown role: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 404, body); status != "NOT_FOUND" {
			t.Errorf("patch unknown role: status %q, want NOT_FOUND", status)
		}

		code, body = rawReq(t, http.MethodDelete, base+"/no_such_role", "")
		if code != 404 {
			t.Fatalf("delete unknown role: status %d body %s", code, body)
		}
		if status, _, _ := gcpErrStatus(t, 404, body); status != "NOT_FOUND" {
			t.Errorf("delete unknown role: status %q, want NOT_FOUND", status)
		}
	})
}

// --- roles (predefined catalog) and queryGrantableRoles -----------------------

func TestRolesQueryGrantable(t *testing.T) {
	em := testutil.Start(t)
	svc := rolesSDK(t, em)

	t.Run("get known and unknown catalog roles", func(t *testing.T) {
		known, err := svc.Roles.Get("roles/owner").Do()
		if err != nil {
			t.Fatalf("get roles/owner: %v", err)
		}
		if known.Title == "" {
			t.Errorf("roles/owner title is empty")
		}
		if len(known.IncludedPermissions) == 0 {
			t.Errorf("roles/owner has no includedPermissions")
		}

		_, err = svc.Roles.Get("roles/no_such_catalog_role").Do()
		if err == nil {
			t.Fatalf("get unknown catalog role: expected error")
		}
		var apiErr *googleapi.Error
		if !errors.As(err, &apiErr) {
			t.Fatalf("expected googleapi.Error, got %v", err)
		}
		if apiErr.Code != 404 {
			t.Fatalf("get unknown catalog role: code %d, want 404", apiErr.Code)
		}
	})

	t.Run("list views", func(t *testing.T) {
		basic, err := svc.Roles.List().View("BASIC").Do()
		if err != nil {
			t.Fatalf("list BASIC: %v", err)
		}
		if len(basic.Roles) == 0 {
			t.Fatalf("list BASIC: no roles")
		}
		for _, r := range basic.Roles {
			if len(r.IncludedPermissions) != 0 {
				t.Errorf("BASIC view role %q carries includedPermissions %v", r.Name, r.IncludedPermissions)
			}
		}

		full, err := svc.Roles.List().View("FULL").Do()
		if err != nil {
			t.Fatalf("list FULL: %v", err)
		}
		fullWithPerms := 0
		for _, r := range full.Roles {
			if len(r.IncludedPermissions) > 0 {
				fullWithPerms++
			}
		}
		if fullWithPerms == 0 {
			t.Errorf("FULL view returned no role with includedPermissions")
		}
	})

	t.Run("queryGrantableRoles", func(t *testing.T) {
		resp, err := svc.Roles.QueryGrantableRoles(&iam.QueryGrantableRolesRequest{
			FullResourceName: "//iam.googleapis.com/projects/" + project,
		}).Do()
		if err != nil {
			t.Fatalf("queryGrantableRoles: %v", err)
		}
		if resp == nil || len(resp.Roles) == 0 {
			t.Fatalf("queryGrantableRoles: no roles returned")
		}

		// Missing fullResourceName -> 400.
		_, err = svc.Roles.QueryGrantableRoles(&iam.QueryGrantableRolesRequest{}).Do()
		if err == nil {
			t.Fatalf("queryGrantableRoles without fullResourceName: expected error")
		}
		var apiErr *googleapi.Error
		if !errors.As(err, &apiErr) {
			t.Fatalf("expected googleapi.Error, got %v", err)
		}
		if apiErr.Code != 400 {
			t.Fatalf("queryGrantableRoles missing name: code %d, want 400", apiErr.Code)
		}
	})

	t.Run("queryGrantableRoles raw request", func(t *testing.T) {
		code, body := rawReq(t, http.MethodPost, em.URL("/v1/roles:queryGrantableRoles"),
			`{"fullResourceName":"//iam.googleapis.com/projects/`+project+`"}`)
		if code != 200 {
			t.Fatalf("raw queryGrantableRoles: status %d body %s", code, body)
		}
		var parsed struct {
			Roles []map[string]any `json:"roles"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			t.Fatalf("body not JSON: %v", err)
		}
		if len(parsed.Roles) == 0 {
			t.Errorf("raw queryGrantableRoles returned no roles")
		}

		code, body = rawReq(t, http.MethodPost, em.URL("/v1/roles:queryGrantableRoles"), `{}`)
		if code != 400 {
			t.Fatalf("raw queryGrantableRoles missing name: status %d body %s", code, body)
		}
		_, msg, _ := gcpErrStatus(t, 400, body)
		if !strings.Contains(msg, "fullResourceName") {
			t.Errorf("raw queryGrantableRoles missing name: message %q", msg)
		}

		code, body = rawReq(t, http.MethodPost, em.URL("/v1/roles:queryGrantableRoles"), `not json`)
		if code != 400 {
			t.Fatalf("raw queryGrantableRoles bad json: status %d body %s", code, body)
		}
	})
}
