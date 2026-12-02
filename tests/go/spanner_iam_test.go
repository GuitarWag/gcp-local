package gcplocaltest

import (
	"context"
	"testing"
	"time"

	iampb "cloud.google.com/go/iam/apiv1/iampb"
	database "cloud.google.com/go/spanner/admin/database/apiv1"
	adminpb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

const spannerIAMParent = "projects/local-project/instances/test"

func createSpannerIAMDatabase(t *testing.T, admin *database.DatabaseAdminClient, dbID string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	op, err := admin.CreateDatabase(ctx, &adminpb.CreateDatabaseRequest{
		Parent:          spannerIAMParent,
		CreateStatement: "CREATE DATABASE `" + dbID + "`",
	})
	if err != nil {
		t.Fatalf("CreateDatabase(%s): %v", dbID, err)
	}
	if _, err := op.Wait(ctx); err != nil {
		t.Fatalf("CreateDatabase(%s) wait: %v", dbID, err)
	}
	return spannerIAMParent + "/databases/" + dbID
}

func TestSpannerIamPolicy(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db := createSpannerIAMDatabase(t, admin, "iam-disc")

	// fresh database → version 1, no bindings, non-empty etag
	p, err := admin.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: db})
	if err != nil {
		t.Fatalf("GetIamPolicy (fresh): %v", err)
	}
	if p.GetVersion() != 1 {
		t.Errorf("version = %d, want 1", p.GetVersion())
	}
	if len(p.GetBindings()) != 0 {
		t.Errorf("fresh bindings = %v, want none", p.GetBindings())
	}
	if len(p.GetEtag()) == 0 {
		t.Error("fresh etag is empty")
	}
	freshEtag := string(p.GetEtag())

	// set a policy with one binding → returned policy carries it
	setResp, err := admin.SetIamPolicy(ctx, &iampb.SetIamPolicyRequest{
		Resource: db,
		Policy: &iampb.Policy{
			Version: 1,
			Bindings: []*iampb.Binding{
				{Role: "roles/spanner.databaseAdmin", Members: []string{"user:iam-test@example.com"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("SetIamPolicy: %v", err)
	}
	if len(setResp.GetBindings()) != 1 || setResp.GetBindings()[0].GetRole() != "roles/spanner.databaseAdmin" {
		t.Fatalf("SetIamPolicy returned %+v", setResp)
	}
	if string(setResp.GetEtag()) == freshEtag {
		t.Error("etag did not change after set")
	}

	// follow-up get round-trips role, members and etag
	got, err := admin.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: db})
	if err != nil {
		t.Fatalf("GetIamPolicy (after set): %v", err)
	}
	if len(got.GetBindings()) != 1 {
		t.Fatalf("round-trip bindings = %v, want 1", got.GetBindings())
	}
	b := got.GetBindings()[0]
	if b.GetRole() != "roles/spanner.databaseAdmin" {
		t.Errorf("role = %q, want roles/spanner.databaseAdmin", b.GetRole())
	}
	if len(b.GetMembers()) != 1 || b.GetMembers()[0] != "user:iam-test@example.com" {
		t.Errorf("members = %v, want [user:iam-test@example.com]", b.GetMembers())
	}
	if string(got.GetEtag()) != string(setResp.GetEtag()) {
		t.Errorf("etag changed between set and get: %q vs %q", setResp.GetEtag(), got.GetEtag())
	}

	// testIamPermissions echoes the requested permissions
	resp, err := admin.TestIamPermissions(ctx, &iampb.TestIamPermissionsRequest{
		Resource:    db,
		Permissions: []string{"spanner.databases.get", "spanner.databases.list"},
	})
	if err != nil {
		t.Fatalf("TestIamPermissions: %v", err)
	}
	if len(resp.GetPermissions()) != 2 ||
		resp.GetPermissions()[0] != "spanner.databases.get" ||
		resp.GetPermissions()[1] != "spanner.databases.list" {
		t.Errorf("permissions = %v, want [spanner.databases.get spanner.databases.list]", resp.GetPermissions())
	}

	// drop the database → IAM reports NotFound; recreate with the SAME name
	// → policy is empty again (asserts DropDatabase cleanup)
	if err := admin.DropDatabase(ctx, &adminpb.DropDatabaseRequest{Database: db}); err != nil {
		t.Fatalf("DropDatabase: %v", err)
	}
	if _, err = admin.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: db}); status.Code(err) != codes.NotFound {
		t.Errorf("GetIamPolicy (after drop) = %v, want NOT_FOUND", err)
	}
	db2 := createSpannerIAMDatabase(t, admin, "iam-disc")
	p2, err := admin.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: db2})
	if err != nil {
		t.Fatalf("GetIamPolicy (recreated): %v", err)
	}
	if len(p2.GetBindings()) != 0 {
		t.Errorf("bindings after drop + recreate = %v, want none", p2.GetBindings())
	}
	if p2.GetVersion() != 1 {
		t.Errorf("version after drop + recreate = %d, want 1", p2.GetVersion())
	}
}

func TestSpannerIamPolicyNotFound(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	missing := spannerIAMParent + "/databases/iam-missing"
	if _, err := admin.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: missing}); status.Code(err) != codes.NotFound {
		t.Errorf("GetIamPolicy (missing) = %v, want NOT_FOUND", err)
	}
	if _, err := admin.SetIamPolicy(ctx, &iampb.SetIamPolicyRequest{Resource: missing, Policy: &iampb.Policy{Version: 1}}); status.Code(err) != codes.NotFound {
		t.Errorf("SetIamPolicy (missing) = %v, want NOT_FOUND", err)
	}
	if _, err := admin.TestIamPermissions(ctx, &iampb.TestIamPermissionsRequest{Resource: missing}); status.Code(err) != codes.NotFound {
		t.Errorf("TestIamPermissions (missing) = %v, want NOT_FOUND", err)
	}
}

func TestSpannerIamPolicyInvalidArgument(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// malformed resources → InvalidArgument
	for _, resource := range []string{
		"bogus",
		"projects/local-project/instances/test", // instance path, not a database
	} {
		if _, err := admin.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: resource}); status.Code(err) != codes.InvalidArgument {
			t.Errorf("GetIamPolicy (%q) = %v, want INVALID_ARGUMENT", resource, err)
		}
		if _, err := admin.SetIamPolicy(ctx, &iampb.SetIamPolicyRequest{Resource: resource, Policy: &iampb.Policy{Version: 1}}); status.Code(err) != codes.InvalidArgument {
			t.Errorf("SetIamPolicy (%q) = %v, want INVALID_ARGUMENT", resource, err)
		}
		if _, err := admin.TestIamPermissions(ctx, &iampb.TestIamPermissionsRequest{Resource: resource}); status.Code(err) != codes.InvalidArgument {
			t.Errorf("TestIamPermissions (%q) = %v, want INVALID_ARGUMENT", resource, err)
		}
	}
}
