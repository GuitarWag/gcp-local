package gcplocaltest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"google.golang.org/api/bigquery/v2"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// newBigQuerySDK is the real Go SDK pointed at the emulator with no credentials.
func newBigQuerySDK(t *testing.T, em *testutil.Emulator) *bigquery.Service {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := bigquery.NewService(ctx,
		option.WithoutAuthentication(),
		option.WithEndpoint("http://"+em.Host+"/bigquery/v2/"),
	)
	if err != nil {
		t.Fatalf("bigquery client: %v", err)
	}
	return client
}

func bqTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// rawDatasetCreate makes a raw-REST dataset. The SDK's Datasets.Insert cannot
// be used here: the emulator returns RFC3339 creationTime for datasets, which
// the SDK's int64,string decoder rejects. This mirrors the raw setup style of
// the existing bigquery tests.
func rawDatasetCreate(t *testing.T, em *testutil.Emulator, datasetID string) {
	t.Helper()
	base := "http://" + em.Host + "/bigquery/v2/projects/" + project
	resp, body := doJSON(t, http.MethodPost, base+"/datasets", map[string]any{
		"datasetReference": map[string]any{"datasetId": datasetID},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create dataset %s: %d %s", datasetID, resp.StatusCode, body)
	}
}

// seedModelViaAdminRoute POSTs the admin seed route, which is the only way to
// get a model into the emulator (the real API has no model-creation route).
func seedModelViaAdminRoute(t *testing.T, em *testutil.Emulator, body map[string]any) {
	t.Helper()
	resp, raw := doJSON(t, http.MethodPost, "http://"+em.Host+"/admin/bigquery/models", body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seed model: %d %s", resp.StatusCode, raw)
	}
}

func findModelInList(t *testing.T, list *bigquery.ListModelsResponse, modelID string) *bigquery.Model {
	t.Helper()
	for _, m := range list.Models {
		if m.ModelReference != nil && m.ModelReference.ModelId == modelID {
			return m
		}
	}
	t.Fatalf("model %s not found in list: %#v", modelID, list.Models)
	return nil
}

func findRoutineInList(t *testing.T, list *bigquery.ListRoutinesResponse, routineID string) *bigquery.Routine {
	t.Helper()
	for _, rt := range list.Routines {
		if rt.RoutineReference != nil && rt.RoutineReference.RoutineId == routineID {
			return rt
		}
	}
	t.Fatalf("routine %s not found in list: %#v", routineID, list.Routines)
	return nil
}

func TestBigQueryModelsLifecycle(t *testing.T) {
	em := testutil.Start(t)
	client := newBigQuerySDK(t, em)
	ctx := bqTestContext(t)
	const dsName = "models-lifecycle-ds"
	const modelID = "model-lifecycle"

	rawDatasetCreate(t, em, dsName)
	seedModelViaAdminRoute(t, em, map[string]any{
		"datasetId":    dsName,
		"modelId":      modelID,
		"friendlyName": "Lifecycle Model",
		"description":  "created by seed",
		"labels":       map[string]any{"team": "ml"},
	})

	// list finds the seeded model
	list, err := client.Models.List(project, dsName).Context(ctx).Do()
	if err != nil {
		t.Fatalf("models list: %v", err)
	}
	found := findModelInList(t, list, modelID)
	if found.FriendlyName != "Lifecycle Model" {
		t.Errorf("list model friendlyName = %q, want Lifecycle Model", found.FriendlyName)
	}
	if found.ModelReference == nil || found.ModelReference.ModelId != modelID {
		t.Errorf("list model reference = %#v", found.ModelReference)
	}

	// get returns the shape
	got, err := client.Models.Get(project, dsName, modelID).Context(ctx).Do()
	if err != nil {
		t.Fatalf("models get: %v", err)
	}
	if got.ModelReference == nil || got.ModelReference.ModelId != modelID {
		t.Errorf("get model reference = %#v", got.ModelReference)
	}
	if got.Description != "created by seed" {
		t.Errorf("get model description = %q", got.Description)
	}
	if got.Labels["team"] != "ml" {
		t.Errorf("get model labels = %#v", got.Labels)
	}

	// patch merges mutable fields only
	patched, err := client.Models.Patch(project, dsName, modelID, &bigquery.Model{
		FriendlyName: "Renamed Model",
		Description:  "updated description",
		Labels:       map[string]string{"team": "ml-applied", "experiment": "v2"},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("models patch: %v", err)
	}
	if patched.FriendlyName != "Renamed Model" {
		t.Errorf("patch friendlyName = %q", patched.FriendlyName)
	}
	if patched.Description != "updated description" {
		t.Errorf("patch description = %q", patched.Description)
	}
	if patched.Labels["team"] != "ml-applied" || patched.Labels["experiment"] != "v2" {
		t.Errorf("patch labels = %#v", patched.Labels)
	}
	if patched.CreationTime == 0 {
		t.Errorf("patch kept creationTime = 0")
	}

	// the patched state persists
	regotten, err := client.Models.Get(project, dsName, modelID).Context(ctx).Do()
	if err != nil {
		t.Fatalf("models get after patch: %v", err)
	}
	if regotten.FriendlyName != "Renamed Model" {
		t.Errorf("re-fetched model friendlyName = %q", regotten.FriendlyName)
	}

	// delete removes it
	if err := client.Models.Delete(project, dsName, modelID).Context(ctx).Do(); err != nil {
		t.Fatalf("models delete: %v", err)
	}

	// get after delete -> 404
	_, err = client.Models.Get(project, dsName, modelID).Context(ctx).Do()
	assertNotFound(t, err, "get after delete")
}

func TestBigQueryModelsRawRESTErrors(t *testing.T) {
	em := testutil.Start(t)
	ctx := bqTestContext(t)
	client := newBigQuerySDK(t, em)
	const dsName = "models-raw-ds"
	const modelID = "missing-model"

	rawDatasetCreate(t, em, dsName)
	// PATCH on a missing model -> 404
	resp, body := doJSON(t, http.MethodPatch, fmt.Sprintf("http://%s/bigquery/v2/projects/%s/datasets/%s/models/%s", em.Host, project, dsName, modelID), map[string]any{"friendlyName": "x"})
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("PATCH missing model: status %d body %s", resp.StatusCode, body)
	}

	// get via SDK on a missing model -> 404 googleapi.Error
	_, err := client.Models.Get(project, dsName, modelID).Context(ctx).Do()
	assertNotFound(t, err, "get missing model")
}

func TestBigQueryRoutinesLifecycle(t *testing.T) {
	em := testutil.Start(t)
	client := newBigQuerySDK(t, em)
	ctx := bqTestContext(t)
	const dsName = "routines-lifecycle-ds"
	const routineID = "routine-lifecycle"

	rawDatasetCreate(t, em, dsName)

	// create
	created, err := client.Routines.Insert(project, dsName, &bigquery.Routine{
		RoutineReference: &bigquery.RoutineReference{DatasetId: dsName, RoutineId: routineID, ProjectId: project},
		RoutineType:      "SCALAR_FUNCTION",
		Language:         "SQL",
		DefinitionBody:   "concat(x, y)",
		Description:      "created by test",
		SecurityMode:     "DEFINER",
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("routines insert: %v", err)
	}
	if created.RoutineType != "SCALAR_FUNCTION" {
		t.Errorf("created routineType = %q", created.RoutineType)
	}
	if created.DefinitionBody != "concat(x, y)" {
		t.Errorf("created definitionBody = %q", created.DefinitionBody)
	}
	if created.RoutineReference == nil || created.RoutineReference.RoutineId != routineID {
		t.Errorf("created reference = %#v", created.RoutineReference)
	}
	if created.CreationTime == 0 {
		t.Errorf("created CreationTime = 0")
	}

	// raw check: kind + creationTime are millis strings
	_, raw := doJSON(t, http.MethodGet, fmt.Sprintf("http://%s/bigquery/v2/projects/%s/datasets/%s/routines/%s", em.Host, project, dsName, routineID), nil)
	var rawRoutine struct {
		Kind         string `json:"kind"`
		CreationTime string `json:"creationTime"`
	}
	if err := json.Unmarshal(raw, &rawRoutine); err != nil {
		t.Fatalf("decode raw routine: %v: %s", err, raw)
	}
	if rawRoutine.Kind != "bigquery#routine" {
		t.Errorf("raw kind = %q", rawRoutine.Kind)
	}
	if rawRoutine.CreationTime == "" {
		t.Errorf("raw creationTime empty")
	}

	// list contains it
	list, err := client.Routines.List(project, dsName).Context(ctx).Do()
	if err != nil {
		t.Fatalf("routines list: %v", err)
	}
	findRoutineInList(t, list, routineID)

	// get
	got, err := client.Routines.Get(project, dsName, routineID).Context(ctx).Do()
	if err != nil {
		t.Fatalf("routines get: %v", err)
	}
	if got.DefinitionBody != "concat(x, y)" {
		t.Errorf("get definitionBody = %q", got.DefinitionBody)
	}

	// update via PUT
	updated, err := client.Routines.Update(project, dsName, routineID, &bigquery.Routine{
		RoutineType:    "PROCEDURE",
		DefinitionBody: "DROP TABLE t",
		Description:    "updated",
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("routines update: %v", err)
	}
	if updated.RoutineType != "PROCEDURE" {
		t.Errorf("updated routineType = %q", updated.RoutineType)
	}
	if updated.DefinitionBody != "DROP TABLE t" {
		t.Errorf("updated definitionBody = %q", updated.DefinitionBody)
	}
	if updated.Description != "updated" {
		t.Errorf("updated description = %q", updated.Description)
	}

	// delete
	if err := client.Routines.Delete(project, dsName, routineID).Context(ctx).Do(); err != nil {
		t.Fatalf("routines delete: %v", err)
	}

	// get after delete -> 404
	_, err = client.Routines.Get(project, dsName, routineID).Context(ctx).Do()
	assertNotFound(t, err, "get routine after delete")
}

func TestBigQueryRoutinesIAM(t *testing.T) {
	em := testutil.Start(t)
	client := newBigQuerySDK(t, em)
	ctx := bqTestContext(t)
	const dsName = "routines-iam-ds"
	const routineID = "routine-iam"

	rawDatasetCreate(t, em, dsName)
	if _, err := client.Routines.Insert(project, dsName, &bigquery.Routine{
		RoutineReference: &bigquery.RoutineReference{DatasetId: dsName, RoutineId: routineID, ProjectId: project},
		RoutineType:      "SCALAR_FUNCTION",
		Language:         "SQL",
		DefinitionBody:   "1",
	}).Context(ctx).Do(); err != nil {
		t.Fatalf("insert routine for IAM test: %v", err)
	}
	resource := fmt.Sprintf("projects/%s/datasets/%s/routines/%s", project, dsName, routineID)

	// getIamPolicy on a fresh routine: default empty policy
	empty, err := client.Routines.GetIamPolicy(resource, &bigquery.GetIamPolicyRequest{}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("getIamPolicy: %v", err)
	}
	if empty.Version != 1 {
		t.Errorf("empty policy version = %d, want 1", empty.Version)
	}
	if len(empty.Bindings) != 0 {
		t.Errorf("empty policy bindings = %#v", empty.Bindings)
	}

	// setIamPolicy round-trips bindings
	wantPolicy := &bigquery.Policy{
		Version: 1,
		Bindings: []*bigquery.Binding{
			{Role: "roles/viewer", Members: []string{"user:alice@example.com"}},
			{Role: "roles/owner", Members: []string{"serviceAccount:svc@example.com"}},
		},
	}
	set, err := client.Routines.SetIamPolicy(resource, &bigquery.SetIamPolicyRequest{
		Policy: wantPolicy,
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("setIamPolicy: %v", err)
	}
	if len(set.Bindings) != 2 {
		t.Fatalf("set policy bindings = %#v", set.Bindings)
	}
	if set.Bindings[0].Role != "roles/viewer" || set.Bindings[0].Members[0] != "user:alice@example.com" {
		t.Errorf("set policy bindings[0] = %#v", set.Bindings[0])
	}

	// getIamPolicy after set: round-trip
	after, err := client.Routines.GetIamPolicy(resource, &bigquery.GetIamPolicyRequest{}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("getIamPolicy after set: %v", err)
	}
	if len(after.Bindings) != 2 || after.Bindings[1].Role != "roles/owner" {
		t.Errorf("round-trip bindings = %#v", after.Bindings)
	}

	// testIamPermissions echoes the requested permissions
	perms := []string{"bigquery.routines.get", "bigquery.routines.list"}
	echo, err := client.Routines.TestIamPermissions(resource, &bigquery.TestIamPermissionsRequest{
		Permissions: perms,
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("testIamPermissions: %v", err)
	}
	if fmt.Sprint(echo.Permissions) != fmt.Sprint(perms) {
		t.Errorf("testIamPermissions echo = %#v", echo.Permissions)
	}

	// delete/recreate: the IAM policy must not carry over to the recreated routine
	oneBinding := &bigquery.Policy{
		Version: 1,
		Bindings: []*bigquery.Binding{
			{Role: "roles/viewer", Members: []string{"user:bob@example.com"}},
		},
	}
	if _, err := client.Routines.SetIamPolicy(resource, &bigquery.SetIamPolicyRequest{
		Policy: oneBinding,
	}).Context(ctx).Do(); err != nil {
		t.Fatalf("setIamPolicy before delete: %v", err)
	}
	if err := client.Routines.Delete(project, dsName, routineID).Context(ctx).Do(); err != nil {
		t.Fatalf("routines delete: %v", err)
	}
	if _, err := client.Routines.Insert(project, dsName, &bigquery.Routine{
		RoutineReference: &bigquery.RoutineReference{DatasetId: dsName, RoutineId: routineID, ProjectId: project},
		RoutineType:      "SCALAR_FUNCTION",
		Language:         "SQL",
		DefinitionBody:   "2",
	}).Context(ctx).Do(); err != nil {
		t.Fatalf("reinsert routine: %v", err)
	}
	recreated, err := client.Routines.GetIamPolicy(resource, &bigquery.GetIamPolicyRequest{}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("getIamPolicy after recreate: %v", err)
	}
	if len(recreated.Bindings) != 0 {
		t.Errorf("recreated routine bindings = %#v, want empty", recreated.Bindings)
	}
}

func TestBigQueryRoutinesRawRESTErrors(t *testing.T) {
	em := testutil.Start(t)
	ctx := bqTestContext(t)
	client := newBigQuerySDK(t, em)
	const dsName = "routines-raw-ds"
	const routineID = "raw-routine"

	rawDatasetCreate(t, em, dsName)

	if _, err := client.Routines.Insert(project, dsName, &bigquery.Routine{
		RoutineReference: &bigquery.RoutineReference{DatasetId: dsName, RoutineId: routineID, ProjectId: project},
		RoutineType:      "SCALAR_FUNCTION",
		DefinitionBody:   "select 1",
	}).Context(ctx).Do(); err != nil {
		t.Fatalf("insert routine: %v", err)
	}

	// raw duplicate insert -> 409
	resp, body := doJSON(t, http.MethodPost, fmt.Sprintf("http://%s/bigquery/v2/projects/%s/datasets/%s/routines", em.Host, project, dsName), map[string]any{
		"routineReference": map[string]any{"routineId": routineID},
		"routineType":      "SCALAR_FUNCTION",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("duplicate routine insert: status %d body %s", resp.StatusCode, body)
	}

	// colon action on a missing routine -> 404
	resp, body = doJSON(t, http.MethodPost, fmt.Sprintf("http://%s/bigquery/v2/projects/%s/datasets/%s/routines/%s:getIamPolicy", em.Host, project, dsName, "missing-routine"), map[string]any{})
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("colon action missing routine: status %d body %s", resp.StatusCode, body)
	}
}

func TestBigQueryServiceAccount(t *testing.T) {
	em := testutil.Start(t)
	client := newBigQuerySDK(t, em)
	ctx := bqTestContext(t)

	got, err := client.Projects.GetServiceAccount(project).Context(ctx).Do()
	if err != nil {
		t.Fatalf("getServiceAccount: %v", err)
	}
	want := "gcp-local@" + project + ".iam.gserviceaccount.com"
	if got.Email != want {
		t.Errorf("service account email = %q, want %q", got.Email, want)
	}
	if got.Kind != "" && got.Kind != "bigquery#getServiceAccountResponse" {
		t.Errorf("service account kind = %q", got.Kind)
	}
}

// assertNotFound verifies that err is a *googleapi.Error with code 404.
func assertNotFound(t *testing.T, err error, what string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected error, got nil", what)
	}
	var gerr *googleapi.Error
	if !errors.As(err, &gerr) {
		t.Fatalf("%s: error %T (%v) is not *googleapi.Error", what, err, err)
	}
	if gerr.Code != http.StatusNotFound {
		t.Fatalf("%s: status = %d, want 404 (%s)", what, gerr.Code, gerr.Error())
	}
}
