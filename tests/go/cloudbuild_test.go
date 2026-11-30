package gcplocaltest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"google.golang.org/api/googleapi"

	cloudbuild "cloud.google.com/go/cloudbuild/apiv1/v2"
	"cloud.google.com/go/cloudbuild/apiv1/v2/cloudbuildpb"
	"github.com/GuitarWag/gcp-local/tests/go/testutil"
	"google.golang.org/api/option"
	longrunningpb "google.golang.org/genproto/googleapis/longrunning"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

// newCBClient opens a REST Cloud Build client against the emulator.
func newCBClient(t *testing.T, em *testutil.Emulator) *cloudbuild.Client {
	t.Helper()
	client, err := cloudbuild.NewRESTClient(context.Background(),
		option.WithEndpoint("http://"+em.Host),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("cloudbuild client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// cbPoll waits until the operation is done and returns the final Build.
func cbPoll(t *testing.T, build *cloudbuildpb.Build, err error) *cloudbuildpb.Build {
	t.Helper()
	if err != nil {
		t.Fatalf("operation wait: %v", err)
	}
	return build
}

func cbWaitCreate(t *testing.T, client *cloudbuild.Client, op *cloudbuild.CreateBuildOperation) *cloudbuildpb.Build {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	build, err := op.Wait(ctx)
	return cbPoll(t, build, err)
}

func cbWaitRun(t *testing.T, client *cloudbuild.Client, op *cloudbuild.RunBuildTriggerOperation) *cloudbuildpb.Build {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	build, err := op.Wait(ctx)
	return cbPoll(t, build, err)
}

func cbCreate(t *testing.T, client *cloudbuild.Client, steps ...*cloudbuildpb.BuildStep) *cloudbuild.CreateBuildOperation {
	t.Helper()
	op, err := client.CreateBuild(context.Background(), &cloudbuildpb.CreateBuildRequest{
		ProjectId: project,
		Build:     &cloudbuildpb.Build{Steps: steps},
	})
	if err != nil {
		t.Fatalf("create build: %v", err)
	}
	return op
}

var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

func TestCloudbuildLifecycleToSuccess(t *testing.T) {
	em := testutil.Start(t)
	client := newCBClient(t, em)

	op := cbCreate(t, client, &cloudbuildpb.BuildStep{Name: "golang:1.22", Args: []string{"go", "test"}})

	// The create response is the running operation: done false, metadata
	// carries the current Build.
	raw := cbRawOperation(t, em, op.Name())
	if raw.GetDone() {
		t.Fatalf("fresh operation %s: done true", op.Name())
	}
	var meta cloudbuildpb.BuildOperationMetadata
	if err := raw.GetMetadata().UnmarshalTo(&meta); err != nil {
		t.Fatalf("metadata unmarshal: %v", err)
	}
	if meta.GetBuild() == nil || meta.GetBuild().GetStatus() != cloudbuildpb.Build_QUEUED {
		t.Errorf("metadata build: %+v, want status QUEUED", meta.GetBuild())
	}
	if got, want := raw.GetMetadata().GetTypeUrl(),
		"type.googleapis.com/google.devtools.cloudbuild.v1.BuildOperationMetadata"; got != want {
		t.Errorf("metadata @type: %s, want %s", got, want)
	}

	build := cbWaitCreate(t, client, op)
	if build.GetStatus() != cloudbuildpb.Build_SUCCESS {
		t.Errorf("final status: %v, want SUCCESS", build.GetStatus())
	}
	if got, want := build.GetName(),
		"projects/"+project+"/locations/global/builds/"+build.GetId(); got != want {
		t.Errorf("name: %s, want %s", got, want)
	}
	if !hex64.MatchString(build.GetId()) {
		t.Errorf("id %q: want 64 lowercase hex chars", build.GetId())
	}
	if build.GetProjectId() != project {
		t.Errorf("projectId: %s, want %s", build.GetProjectId(), project)
	}
	if build.GetCreateTime() == nil || build.GetStartTime() == nil || build.GetFinishTime() == nil {
		t.Errorf("timestamps: create=%v start=%v finish=%v, want all set",
			build.GetCreateTime(), build.GetStartTime(), build.GetFinishTime())
	}
	if build.GetTimeout() == nil || build.GetTimeout().AsDuration() != 3600*time.Second {
		t.Errorf("timeout: %v, want default 3600s", build.GetTimeout())
	}
	if len(build.GetSteps()) != 1 || build.GetSteps()[0].GetName() != "golang:1.22" {
		t.Errorf("steps: %+v, want the requested step", build.GetSteps())
	}

	// A finished build still serves its operation with done true and the
	// final Build as response.
	raw = cbRawOperation(t, em, op.Name())
	if !raw.GetDone() {
		t.Errorf("operation after completion: done false")
	}
	if got, want := raw.GetResponse().GetTypeUrl(),
		"type.googleapis.com/google.devtools.cloudbuild.v1.Build"; got != want {
		t.Errorf("response @type: %s, want %s", got, want)
	}
	var resp cloudbuildpb.Build
	if err := raw.GetResponse().UnmarshalTo(&resp); err != nil {
		t.Fatalf("response unmarshal: %v", err)
	}
	if resp.GetStatus() != cloudbuildpb.Build_SUCCESS {
		t.Errorf("response build status: %v, want SUCCESS", resp.GetStatus())
	}

	// GetBuild returns the same build.
	got, err := client.GetBuild(context.Background(), &cloudbuildpb.GetBuildRequest{
		ProjectId: project, Id: build.GetId(),
	})
	if err != nil {
		t.Fatalf("get build: %v", err)
	}
	if got.GetStatus() != cloudbuildpb.Build_SUCCESS {
		t.Errorf("get build status: %v, want SUCCESS", got.GetStatus())
	}
}

func TestCloudbuildSDKParentRegionalRouting(t *testing.T) {
	em := testutil.Start(t)
	client := newCBClient(t, em)

	// The S5 accept shape: the SDK posts to the legacy URL and routes
	// through Parent. The build must land under us-central1.
	op, err := client.CreateBuild(context.Background(), &cloudbuildpb.CreateBuildRequest{
		ProjectId: project,
		Parent:    "projects/" + project + "/locations/us-central1",
		Build:     &cloudbuildpb.Build{Steps: []*cloudbuildpb.BuildStep{{Name: "alpine"}}},
	})
	if err != nil {
		t.Fatalf("create build: %v", err)
	}
	wantOp := "projects/" + project + "/locations/us-central1/operations/"
	if !strings.HasPrefix(op.Name(), wantOp) {
		t.Fatalf("operation name: %s, want prefix %s", op.Name(), wantOp)
	}
	build := cbWaitCreate(t, client, op)
	if build.GetStatus() != cloudbuildpb.Build_SUCCESS {
		t.Fatalf("final status: %v, want SUCCESS", build.GetStatus())
	}
	wantName := "projects/" + project + "/locations/us-central1/builds/" + build.GetId()
	if build.GetName() != wantName {
		t.Errorf("build name: %s, want %s", build.GetName(), wantName)
	}

	// GetBuild by the regional Name finds the build. The SDK sends this
	// as GET /v1/projects//builds/?name=<name> (empty path segments).
	byName, err := client.GetBuild(context.Background(), &cloudbuildpb.GetBuildRequest{
		Name: wantName,
	})
	if err != nil {
		t.Fatalf("get build by name: %v", err)
	}
	if byName.GetId() != build.GetId() || byName.GetStatus() != cloudbuildpb.Build_SUCCESS {
		t.Errorf("get by name: id=%s status=%v, want %s SUCCESS",
			byName.GetId(), byName.GetStatus(), build.GetId())
	}

	// GetBuild by ProjectId+Id does not see a regional build.
	_, err = client.GetBuild(context.Background(), &cloudbuildpb.GetBuildRequest{
		ProjectId: project, Id: build.GetId(),
	})
	var apiErr *googleapi.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("legacy get: want googleapi.Error, got %v", err)
	}
	if apiErr.Code != http.StatusNotFound {
		t.Errorf("legacy get: code %d, want 404", apiErr.Code)
	}

	// Legacy trigger create with a regional parent routes the same way:
	// the trigger lands under us-central1.
	_, body := doJSON(t, http.MethodPost,
		em.URL("/v1/projects/"+project+"/triggers")+"?parent=projects/"+project+"/locations/us-central1",
		map[string]any{"name": "parented-trig"})
	if want := `"resourceName":"projects/` + project + `/locations/us-central1/triggers/`; !strings.Contains(string(body), want) {
		t.Errorf("trigger create with parent: %s, want regional resourceName", body)
	}
}

func TestCloudbuildTriggersLifecycle(t *testing.T) {
	em := testutil.Start(t)
	client := newCBClient(t, em)

	// Create: server sets id, resourceName, createTime; other fields echo.
	trig, err := client.CreateBuildTrigger(context.Background(), &cloudbuildpb.CreateBuildTriggerRequest{
		ProjectId: project,
		Trigger: &cloudbuildpb.BuildTrigger{
			Name:        "trig-a",
			Description: "test trigger",
			BuildTemplate: &cloudbuildpb.BuildTrigger_Build{
				Build: &cloudbuildpb.Build{
					Steps:         []*cloudbuildpb.BuildStep{{Name: "alpine", Args: []string{"echo", "hi"}}},
					Substitutions: map[string]string{"_KEY": "value"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	if trig.GetId() == "" || trig.GetResourceName() == "" || trig.GetCreateTime() == nil {
		t.Errorf("server-set fields: id=%q resourceName=%q createTime=%v",
			trig.GetId(), trig.GetResourceName(), trig.GetCreateTime())
	}
	if got, want := trig.GetResourceName(),
		"projects/"+project+"/locations/global/triggers/"+trig.GetId(); got != want {
		t.Errorf("resourceName: %s, want %s", got, want)
	}
	if trig.GetDescription() != "test trigger" || trig.GetName() != "trig-a" {
		t.Errorf("echoed fields: %+v", trig)
	}

	// Get by id and by user-assigned name (the discovery doc lets the
	// get path identifier be an id or a name).
	byID, err := client.GetBuildTrigger(context.Background(), &cloudbuildpb.GetBuildTriggerRequest{
		ProjectId: project, TriggerId: trig.GetId(),
	})
	if err != nil {
		t.Fatalf("get trigger by id: %v", err)
	}
	if byID.GetId() != trig.GetId() {
		t.Errorf("get by id: %s, want %s", byID.GetId(), trig.GetId())
	}
	byName, err := client.GetBuildTrigger(context.Background(), &cloudbuildpb.GetBuildTriggerRequest{
		ProjectId: project, TriggerId: "trig-a",
	})
	if err != nil {
		t.Fatalf("get trigger by name: %v", err)
	}
	if byName.GetId() != trig.GetId() {
		t.Errorf("get by name: %s, want %s", byName.GetId(), trig.GetId())
	}

	// List shape.
	resp, body := doJSON(t, http.MethodGet, em.URL("/v1/projects/"+project+"/triggers"), nil)
	var list struct {
		Triggers      []map[string]any `json:"triggers"`
		NextPageToken string           `json:"nextPageToken"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("trigger list body: %v", err)
	}
	if resp.StatusCode != http.StatusOK || len(list.Triggers) != 1 {
		t.Errorf("trigger list: %d %s, want 200 with one trigger", resp.StatusCode, body)
	}

	// Patch with updateMask: only masked top-level fields change.
	patched, err := client.UpdateBuildTrigger(context.Background(), &cloudbuildpb.UpdateBuildTriggerRequest{
		ProjectId:  project,
		TriggerId:  trig.GetId(),
		UpdateMask: fieldMask("description"),
		Trigger:    &cloudbuildpb.BuildTrigger{Description: "patched", Name: "should-not-apply"},
	})
	if err != nil {
		t.Fatalf("patch trigger: %v", err)
	}
	if patched.GetDescription() != "patched" {
		t.Errorf("patched description: %q, want patched", patched.GetDescription())
	}
	if patched.GetName() != "trig-a" {
		t.Errorf("masked patch changed name to %q", patched.GetName())
	}
	if len(patched.GetBuild().GetSteps()) != 1 {
		t.Errorf("masked patch changed build: %+v", patched.GetBuild())
	}

	// Patch without mask: the body replaces all mutable fields.
	replaced, err := client.UpdateBuildTrigger(context.Background(), &cloudbuildpb.UpdateBuildTriggerRequest{
		ProjectId: project,
		TriggerId: trig.GetId(),
		Trigger: &cloudbuildpb.BuildTrigger{
			Name:          "trig-a",
			Description:   "replaced",
			Substitutions: map[string]string{"_KEY": "replaced-value"},
			BuildTemplate: &cloudbuildpb.BuildTrigger_Build{Build: &cloudbuildpb.Build{Steps: []*cloudbuildpb.BuildStep{{Name: "node:20"}}}},
		},
	})
	if err != nil {
		t.Fatalf("replace trigger: %v", err)
	}
	if replaced.GetDescription() != "replaced" {
		t.Errorf("replaced description: %q, want replaced", replaced.GetDescription())
	}
	if len(replaced.GetBuild().GetSteps()) != 1 || replaced.GetBuild().GetSteps()[0].GetName() != "node:20" {
		t.Errorf("replaced build: %+v, want node:20 step", replaced.GetBuild())
	}
	if replaced.GetId() != trig.GetId() || replaced.GetResourceName() != trig.GetResourceName() ||
		replaced.GetCreateTime() == nil {
		t.Errorf("replace lost server-set fields: %+v", replaced)
	}

	// Run: the resulting build carries the trigger id, the request source
	// and the trigger's inline steps and substitutions.
	op, err := client.RunBuildTrigger(context.Background(), &cloudbuildpb.RunBuildTriggerRequest{
		ProjectId: project,
		TriggerId: trig.GetId(),
		Source: &cloudbuildpb.RepoSource{
			ProjectId: project,
			RepoName:  "my-repo",
			Revision:  &cloudbuildpb.RepoSource_BranchName{BranchName: "main"},
		},
	})
	if err != nil {
		t.Fatalf("run trigger: %v", err)
	}
	runBuild := cbWaitRun(t, client, op)
	if runBuild.GetBuildTriggerId() != trig.GetId() {
		t.Errorf("run build buildTriggerId: %q, want %q", runBuild.GetBuildTriggerId(), trig.GetId())
	}
	src := runBuild.GetSource().GetRepoSource()
	if src == nil || src.GetRepoName() != "my-repo" || src.GetBranchName() != "main" {
		t.Errorf("run build source: %+v, want repoSource my-repo main", runBuild.GetSource())
	}
	if len(runBuild.GetSteps()) != 1 || runBuild.GetSteps()[0].GetName() != "node:20" {
		t.Errorf("run build steps: %+v, want trigger's inline steps", runBuild.GetSteps())
	}
	if runBuild.GetSubstitutions()["_KEY"] != "replaced-value" {
		t.Errorf("run build substitutions: %+v, want trigger's _KEY", runBuild.GetSubstitutions())
	}
	// The run-created build skips the empty-steps rejection and completes.
	if runBuild.GetStatus() != cloudbuildpb.Build_SUCCESS {
		t.Errorf("run build status: %v, want SUCCESS", runBuild.GetStatus())
	}

	// Delete: 200, empty body; the trigger is gone.
	req, err := http.NewRequest(http.MethodDelete,
		em.URL("/v1/projects/"+project+"/triggers/"+trig.GetId()), nil)
	if err != nil {
		t.Fatalf("delete request: %v", err)
	}
	httpResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	delBody, _ := io.ReadAll(httpResp.Body)
	httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusOK {
		t.Errorf("delete trigger: %d %s, want 200", httpResp.StatusCode, delBody)
	}
	if len(delBody) != 0 {
		t.Errorf("delete trigger body: %q, want empty", delBody)
	}
	resp, _ = doJSON(t, http.MethodGet, em.URL("/v1/projects/"+project+"/triggers/"+trig.GetId()), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("get deleted trigger: %d, want 404", resp.StatusCode)
	}
}

// fieldMask builds a FieldMask from top-level paths.
func fieldMask(paths ...string) *fieldmaskpb.FieldMask {
	fm := &fieldmaskpb.FieldMask{}
	fm.Paths = paths
	return fm
}

// cbRawOperation fetches an operation through the raw global route, which
// returns the wire JSON the SDK's typed view hides. The body is protojson:
// the metadata and response fields are Any messages.
func cbRawOperation(t *testing.T, em *testutil.Emulator, opName string) *longrunningpb.Operation {
	t.Helper()
	resp, body := doJSON(t, http.MethodGet, em.URL("/v1/"+opName), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get operation %s: %d %s", opName, resp.StatusCode, body)
	}
	var raw longrunningpb.Operation
	opts := protojson.UnmarshalOptions{DiscardUnknown: true}
	if err := opts.Unmarshal(body, &raw); err != nil {
		t.Fatalf("operation %s body: %v (%s)", opName, err, body)
	}
	return &raw
}
func TestCloudbuildCancelQueuedBuild(t *testing.T) {
	// A config with long durations keeps the build QUEUED for the test.
	em, cfgPath := startCloudbuildSlow(t)
	client := newCBClient(t, em.Emulator)

	op := cbCreate(t, client, &cloudbuildpb.BuildStep{Name: "alpine"})
	build, err := client.CancelBuild(context.Background(), &cloudbuildpb.CancelBuildRequest{
		ProjectId: project, Id: op.Name()[len("operations/"):],
	})
	if err != nil {
		t.Fatalf("cancel build: %v", err)
	}
	if build.GetStatus() != cloudbuildpb.Build_CANCELLED {
		t.Errorf("cancel response status: %v, want CANCELLED", build.GetStatus())
	}
	if build.GetFinishTime() == nil {
		t.Errorf("cancel response finishTime: nil, want set")
	}

	// GetBuild agrees.
	got, err := client.GetBuild(context.Background(), &cloudbuildpb.GetBuildRequest{
		ProjectId: project, Id: build.GetId(),
	})
	if err != nil {
		t.Fatalf("get build: %v", err)
	}
	if got.GetStatus() != cloudbuildpb.Build_CANCELLED {
		t.Errorf("status after cancel: %v, want CANCELLED", got.GetStatus())
	}

	// The operation of a cancelled build completes with a response, not an
	// error: per the real API a cancelled build is a completed build.
	raw := cbRawOperation(t, em.Emulator, op.Name())
	if !raw.GetDone() {
		t.Errorf("cancelled build operation: done false")
	}
	if raw.GetError() != nil {
		t.Errorf("cancelled build operation: error %v, want a response", raw.GetError())
	}
	var resp cloudbuildpb.Build
	if err := raw.GetResponse().UnmarshalTo(&resp); err != nil {
		t.Fatalf("cancelled build operation response: %v", err)
	}
	if resp.GetStatus() != cloudbuildpb.Build_CANCELLED {
		t.Errorf("cancelled build response status: %v, want CANCELLED", resp.GetStatus())
	}
	_ = cfgPath
}

func TestCloudbuildCancelWorkingBuild(t *testing.T) {
	em, _ := startCloudbuildSlow(t)
	client := newCBClient(t, em.Emulator)

	op := cbCreate(t, client, &cloudbuildpb.BuildStep{Name: "alpine"})
	// Wait until the build reaches WORKING (queued_seconds is short in this
	// config, working_seconds is long).
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var build *cloudbuildpb.Build
	for {
		b, err := client.GetBuild(ctx, &cloudbuildpb.GetBuildRequest{
			ProjectId: project, Id: op.Name()[len("operations/"):],
		})
		if err != nil {
			t.Fatalf("get build: %v", err)
		}
		if b.GetStatus() == cloudbuildpb.Build_WORKING {
			build = b
			break
		}
		if b.GetStatus() != cloudbuildpb.Build_QUEUED {
			t.Fatalf("build reached %v before cancel, want WORKING", b.GetStatus())
		}
		select {
		case <-ctx.Done():
			t.Fatal("build never reached WORKING")
		case <-time.After(100 * time.Millisecond):
		}
	}
	cancelled, err := client.CancelBuild(context.Background(), &cloudbuildpb.CancelBuildRequest{
		ProjectId: project, Id: build.GetId(),
	})
	if err != nil {
		t.Fatalf("cancel working build: %v", err)
	}
	if cancelled.GetStatus() != cloudbuildpb.Build_CANCELLED {
		t.Errorf("cancel response status: %v, want CANCELLED", cancelled.GetStatus())
	}
}

func TestCloudbuildCancelTerminalBuild(t *testing.T) {
	em := testutil.Start(t)
	client := newCBClient(t, em)

	build := cbWaitCreate(t, client, cbCreate(t, client, &cloudbuildpb.BuildStep{Name: "alpine"}))
	_, err := client.CancelBuild(context.Background(), &cloudbuildpb.CancelBuildRequest{
		ProjectId: project, Id: build.GetId(),
	})
	var apiErr *googleapi.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("cancel SUCCESS build: want googleapi.Error, got %v", err)
	}
	if apiErr.Code != http.StatusBadRequest {
		t.Errorf("cancel SUCCESS build: code %d, want 400", apiErr.Code)
	}
	if !strings.Contains(apiErr.Message, "already finished") {
		t.Errorf("cancel SUCCESS build: message %q, want FAILED_PRECONDITION wording", apiErr.Message)
	}

	// A cancelled build is terminal too.
	em2, _ := startCloudbuildSlow(t)
	client2 := newCBClient(t, em2.Emulator)
	op := cbCreate(t, client2, &cloudbuildpb.BuildStep{Name: "alpine"})
	if _, err := client2.CancelBuild(context.Background(), &cloudbuildpb.CancelBuildRequest{
		ProjectId: project, Id: op.Name()[len("operations/"):],
	}); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	id := op.Name()[len("operations/"):]
	if _, err := client2.CancelBuild(context.Background(), &cloudbuildpb.CancelBuildRequest{
		ProjectId: project, Id: id,
	}); err == nil {
		t.Errorf("second cancel: want error, got nil")
	} else if apiErr, ok := err.(*googleapi.Error); ok && apiErr.Code != http.StatusBadRequest {
		t.Errorf("second cancel: code %d, want 400", apiErr.Code)
	}
}

func TestCloudbuildCancelUnknownBuild(t *testing.T) {
	em := testutil.Start(t)
	client := newCBClient(t, em)

	_, err := client.CancelBuild(context.Background(), &cloudbuildpb.CancelBuildRequest{
		ProjectId: project, Id: strings.Repeat("a", 64),
	})
	var apiErr *googleapi.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("cancel unknown: want googleapi.Error, got %v", err)
	}
	if apiErr.Code != http.StatusNotFound {
		t.Errorf("cancel unknown: code %d, want 404", apiErr.Code)
	}
}

func TestCloudbuildCreateValidation(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/v1/projects/" + project)

	// Empty steps is an invalid build.
	resp, body := doJSON(t, http.MethodPost, base+"/builds", map[string]any{"steps": []any{}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("empty steps: %d, want 400 (%s)", resp.StatusCode, body)
	}

	// Malformed JSON is rejected with a GCP error shape.
	req, err := http.NewRequest(http.MethodPost, base+"/builds", strings.NewReader("{bad"))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	httpResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer httpResp.Body.Close()
	raw, _ := io.ReadAll(httpResp.Body)
	if httpResp.StatusCode != http.StatusBadRequest {
		t.Errorf("malformed body: %d, want 400 (%s)", httpResp.StatusCode, raw)
	}
	var errBody struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &errBody); err != nil {
		t.Fatalf("error body not JSON: %v (%s)", err, raw)
	}
	if errBody.Error.Code != http.StatusBadRequest || errBody.Error.Message == "" {
		t.Errorf("error shape: %s, want {error:{code:400,message:...}}", raw)
	}
}

func TestCloudbuildRegionalAndLegacyIsolation(t *testing.T) {
	em := testutil.Start(t)
	client := newCBClient(t, em)
	base := em.URL("/v1/projects/" + project)

	// Create under us-central1 through the real regional path. The SDK
	// only reaches the regional surface through the parent query-param
	// variant, which the spec scopes out, so this test drives raw REST.
	opBody := map[string]any{
		"steps": []any{map[string]any{"name": "alpine"}},
	}
	resp, body := doJSON(t, http.MethodPost, base+"/locations/us-central1/builds", opBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("regional create: %d %s", resp.StatusCode, body)
	}
	var rawOp struct {
		Name     string `json:"name"`
		Metadata struct {
			Build struct {
				Name string `json:"name"`
				ID   string `json:"id"`
			} `json:"build"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(body, &rawOp); err != nil {
		t.Fatalf("regional create body: %v (%s)", err, body)
	}
	if want := "projects/" + project + "/locations/us-central1/operations/"; !strings.HasPrefix(rawOp.Name, want) {
		t.Errorf("regional operation name: %s, want prefix %s", rawOp.Name, want)
	}
	id := rawOp.Metadata.Build.ID
	if id == "" {
		t.Fatalf("regional create: metadata build id missing: %s", body)
	}
	wantName := "projects/" + project + "/locations/us-central1/builds/" + id
	if rawOp.Metadata.Build.Name != wantName {
		t.Errorf("regional build name: %s, want %s", rawOp.Metadata.Build.Name, wantName)
	}

	// Raw regional path. (The SDK's `name` query-param addressing is an
	// alternate variant the spec scopes out.)
	resp, body = doJSON(t, http.MethodGet, base+"/locations/us-central1/builds/"+id, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("raw regional get: %d %s", resp.StatusCode, body)
	}
	var got struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("regional get body: %v (%s)", err, body)
	}
	if got.Name != wantName {
		t.Errorf("regional build name: %s, want %s", got.Name, wantName)
	}

	// Legacy isolation: the regional build is invisible to the legacy path
	// and vice versa.
	resp, _ = doJSON(t, http.MethodGet, base+"/builds/"+id, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("legacy get of regional build: %d, want 404", resp.StatusCode)
	}
	legacyOp := cbCreate(t, client, &cloudbuildpb.BuildStep{Name: "alpine"})
	legacyID := legacyOp.Name()[len("operations/"):]
	resp, _ = doJSON(t, http.MethodGet, base+"/locations/us-central1/builds/"+legacyID, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("regional get of legacy build: %d, want 404", resp.StatusCode)
	}

	// Regional operations resolve; unknown ids 404.
	resp, body = doJSON(t, http.MethodGet, base+"/locations/us-central1/operations/"+id, nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("regional operation: %d %s", resp.StatusCode, body)
	}
	resp, _ = doJSON(t, http.MethodGet, base+"/locations/us-central1/operations/nope", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown regional operation: %d, want 404", resp.StatusCode)
	}
	resp, _ = doJSON(t, http.MethodGet, em.URL("/v1/operations/nope"), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown global operation: %d, want 404", resp.StatusCode)
	}
}

func TestCloudbuildListSortedAndPaged(t *testing.T) {
	em := testutil.Start(t)
	client := newCBClient(t, em)
	base := em.URL("/v1/projects/" + project)

	// Three builds with distinct create times (creation is fast, but the
	// RFC3339Nano timestamps still order strictly; force spacing).
	var ids []string
	for i := 0; i < 3; i++ {
		op := cbCreate(t, client, &cloudbuildpb.BuildStep{Name: fmt.Sprintf("img-%d", i)})
		ids = append(ids, op.Name()[len("operations/"):])
		time.Sleep(50 * time.Millisecond)
	}

	// No pageSize: every build of the project, no nextPageToken.
	resp, body := doJSON(t, http.MethodGet, base+"/builds", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	var full struct {
		Builds        []map[string]any `json:"builds"`
		NextPageToken string           `json:"nextPageToken"`
	}
	if err := json.Unmarshal(body, &full); err != nil {
		t.Fatalf("list body: %v", err)
	}
	if full.NextPageToken != "" {
		t.Errorf("unpaged list: nextPageToken %q, want none", full.NextPageToken)
	}
	if len(full.Builds) < 3 {
		t.Fatalf("unpaged list: %d builds, want at least 3", len(full.Builds))
	}
	// Sorted createTime descending.
	for i := 1; i < len(full.Builds); i++ {
		prev, _ := full.Builds[i-1]["createTime"].(string)
		cur, _ := full.Builds[i]["createTime"].(string)
		if prev < cur {
			t.Errorf("list not sorted: %q before %q", prev, cur)
		}
	}

	// pageSize 2: two pages, token then final.
	resp, body = doJSON(t, http.MethodGet, base+"/builds?pageSize=2", nil)
	var page1 struct {
		Builds        []map[string]any `json:"builds"`
		NextPageToken string           `json:"nextPageToken"`
	}
	if err := json.Unmarshal(body, &page1); err != nil {
		t.Fatalf("page1 body: %v", err)
	}
	if len(page1.Builds) != 2 || page1.NextPageToken == "" {
		t.Fatalf("page1: %d builds token %q, want 2 builds and a token", len(page1.Builds), page1.NextPageToken)
	}
	resp, body = doJSON(t, http.MethodGet, base+"/builds?pageSize=2&pageToken="+page1.NextPageToken, nil)
	var page2 struct {
		Builds        []map[string]any `json:"builds"`
		NextPageToken string           `json:"nextPageToken"`
	}
	if err := json.Unmarshal(body, &page2); err != nil {
		t.Fatalf("page2 body: %v", err)
	}
	if page2.NextPageToken != "" {
		t.Errorf("page2: nextPageToken %q, want none", page2.NextPageToken)
	}
	if len(page1.Builds)+len(page2.Builds) != len(full.Builds) {
		t.Errorf("pages cover %d builds, unpaged list has %d",
			len(page1.Builds)+len(page2.Builds), len(full.Builds))
	}

	// Malformed pageToken.
	resp, body = doJSON(t, http.MethodGet, base+"/builds?pageToken=%40%40%40", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("malformed pageToken: %d, want 400 (%s)", resp.StatusCode, body)
	}

	// Filters: status and id equality work; anything else is 400.
	resp, body = doJSON(t, http.MethodGet, base+`/builds?filter=status%3D%22SUCCESS%22`, nil)
	var filtered struct {
		Builds []map[string]any `json:"builds"`
	}
	if err := json.Unmarshal(body, &filtered); err != nil {
		t.Fatalf("filtered body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status filter: %d %s", resp.StatusCode, body)
	}
	for _, b := range filtered.Builds {
		if b["status"] != "SUCCESS" {
			t.Errorf("status filter returned %v", b["status"])
		}
	}
	resp, body = doJSON(t, http.MethodGet, base+`/builds?filter=id%3D%22`+ids[0]+`%22`, nil)
	if err := json.Unmarshal(body, &filtered); err != nil {
		t.Fatalf("id filter body: %v", err)
	}
	if resp.StatusCode != http.StatusOK || len(filtered.Builds) != 1 || filtered.Builds[0]["id"] != ids[0] {
		t.Errorf("id filter: %d %s, want exactly %s", resp.StatusCode, body, ids[0])
	}
	resp, _ = doJSON(t, http.MethodGet, base+`/builds?filter=bogus`, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bogus filter: %d, want 400", resp.StatusCode)
	}
}

func TestCloudbuildTriggerDuplicateName(t *testing.T) {
	em := testutil.Start(t)
	client := newCBClient(t, em)

	_, err := client.CreateBuildTrigger(context.Background(), &cloudbuildpb.CreateBuildTriggerRequest{
		ProjectId: project,
		Trigger: &cloudbuildpb.BuildTrigger{
			Name:          "dup",
			BuildTemplate: &cloudbuildpb.BuildTrigger_Build{Build: &cloudbuildpb.Build{Steps: []*cloudbuildpb.BuildStep{{Name: "alpine"}}}},
		},
	})
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	_, err = client.CreateBuildTrigger(context.Background(), &cloudbuildpb.CreateBuildTriggerRequest{
		ProjectId: project,
		Trigger: &cloudbuildpb.BuildTrigger{
			Name:          "dup",
			BuildTemplate: &cloudbuildpb.BuildTrigger_Build{Build: &cloudbuildpb.Build{Steps: []*cloudbuildpb.BuildStep{{Name: "alpine"}}}},
		},
	})
	var apiErr *googleapi.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("duplicate name: want googleapi.Error, got %v", err)
	}
	if apiErr.Code != http.StatusConflict {
		t.Errorf("duplicate name: code %d, want 409", apiErr.Code)
	}
}

func TestCloudbuildTriggerErrors(t *testing.T) {
	em := testutil.Start(t)
	client := newCBClient(t, em)

	// Unknown trigger: get, patch, delete, run all 404.
	_, err := client.GetBuildTrigger(context.Background(), &cloudbuildpb.GetBuildTriggerRequest{
		ProjectId: project, TriggerId: "nope",
	})
	var apiErr *googleapi.Error
	if !errors.As(err, &apiErr) || apiErr.Code != http.StatusNotFound {
		t.Errorf("get unknown trigger: %v, want 404", err)
	}
	_, err = client.UpdateBuildTrigger(context.Background(), &cloudbuildpb.UpdateBuildTriggerRequest{
		ProjectId: project, TriggerId: "nope",
		Trigger: &cloudbuildpb.BuildTrigger{Name: "n"},
	})
	if !errors.As(err, &apiErr) || apiErr.Code != http.StatusNotFound {
		t.Errorf("patch unknown trigger: %v, want 404", err)
	}
	err = client.DeleteBuildTrigger(context.Background(), &cloudbuildpb.DeleteBuildTriggerRequest{
		ProjectId: project, TriggerId: "nope",
	})
	if !errors.As(err, &apiErr) || apiErr.Code != http.StatusNotFound {
		t.Errorf("delete unknown trigger: %v, want 404", err)
	}
	_, err = client.RunBuildTrigger(context.Background(), &cloudbuildpb.RunBuildTriggerRequest{
		ProjectId: project, TriggerId: "nope",
		Source: &cloudbuildpb.RepoSource{ProjectId: project, RepoName: "r"},
	})
	if !errors.As(err, &apiErr) || apiErr.Code != http.StatusNotFound {
		t.Errorf("run unknown trigger: %v, want 404", err)
	}

	// Run without a RepoSource body.
	resp, body := doJSON(t, http.MethodPost,
		em.URL("/v1/projects/"+project+"/triggers/nope:run"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("run empty body: %d, want 400 (%s)", resp.StatusCode, body)
	}
}

func TestCloudbuildRegionalTriggerIsolation(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/v1/projects/" + project)

	// A trigger under us-central1 is invisible to the legacy path.
	resp, body := doJSON(t, http.MethodPost, base+"/locations/us-central1/triggers",
		map[string]any{"name": "reg", "build": map[string]any{"steps": []any{map[string]any{"name": "alpine"}}}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("regional trigger create: %d %s", resp.StatusCode, body)
	}
	resp, _ = doJSON(t, http.MethodGet, base+"/triggers/reg", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("legacy get of regional trigger: %d, want 404", resp.StatusCode)
	}
	resp, body = doJSON(t, http.MethodGet, base+"/locations/us-central1/triggers/reg", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("regional get: %d %s", resp.StatusCode, body)
	}
}

func TestCloudbuildRestartPersistence(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "state.db")
	cfgPath := filepath.Join(tmp, "gcp-local.yaml")
	cfgBody := "project: " + project + "\nstate: boltdb\nstate_dir: " + dbPath + "\n" +
		"services:\n  cloudbuild:\n    enabled: true\n    queued_seconds: 0.5\n    working_seconds: 0.5\n"
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o644); err != nil {
		t.Fatal(err)
	}

	em1 := startEmulator(t, cfgPath)
	client := newCBClient(t, em1.Emulator)
	op := cbCreate(t, client, &cloudbuildpb.BuildStep{Name: "alpine", Args: []string{"echo", "hi"}})
	id := op.Name()[len("operations/"):]
	// Stop mid-flight while the build is still queued or working.
	stopEmulator(em1)

	em2 := startEmulator(t, cfgPath)
	client2 := newCBClient(t, em2.Emulator)
	// The build survives and the lifecycle resumes to SUCCESS.
	var build *cloudbuildpb.Build
	deadline := time.Now().Add(20 * time.Second)
	for {
		b, err := client2.GetBuild(context.Background(), &cloudbuildpb.GetBuildRequest{
			ProjectId: project, Id: id,
		})
		if err != nil {
			t.Fatalf("get after restart: %v", err)
		}
		if b.GetStatus() == cloudbuildpb.Build_SUCCESS {
			build = b
			break
		}
		if b.GetStatus() == cloudbuildpb.Build_CANCELLED {
			t.Fatalf("build after restart: %v, want it to resume", b.GetStatus())
		}
		if time.Now().After(deadline) {
			t.Fatalf("build after restart: status %v, want SUCCESS", b.GetStatus())
		}
		time.Sleep(200 * time.Millisecond)
	}
	if build.GetId() != id {
		t.Errorf("id changed across restart: %s, want %s", build.GetId(), id)
	}
	// The finished operation renders done true with the final Build.
	raw := cbRawOperation(t, em2.Emulator, "operations/"+id)
	if !raw.GetDone() {
		t.Errorf("operation after restart: done false")
	}
	var resp cloudbuildpb.Build
	if err := raw.GetResponse().UnmarshalTo(&resp); err != nil {
		t.Fatalf("operation response after restart: %v", err)
	}
	if resp.GetStatus() != cloudbuildpb.Build_SUCCESS {
		t.Errorf("operation response status: %v, want SUCCESS", resp.GetStatus())
	}
}

func TestCloudbuildRawErrorShapes(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/v1/projects/" + project)

	// 404 body is the GCP error envelope.
	resp, body := doJSON(t, http.MethodGet, base+"/builds/deadbeef", nil)
	var errBody struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatalf("404 body not JSON: %v (%s)", err, body)
	}
	if resp.StatusCode != http.StatusNotFound || errBody.Error.Code != http.StatusNotFound || errBody.Error.Message == "" {
		t.Errorf("404 shape: %d %s", resp.StatusCode, body)
	}

	// Global operation 404 from the gateway.
	resp, body = doJSON(t, http.MethodGet, em.URL("/v1/operations/deadbeef"), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("global op 404: %d %s", resp.StatusCode, body)
	}

	// Trigger delete returns an empty 200 body.
	resp, body = doJSON(t, http.MethodPost, base+"/triggers",
		map[string]any{"name": "del-me", "build": map[string]any{"steps": []any{map[string]any{"name": "a"}}}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create trigger: %d %s", resp.StatusCode, body)
	}
	var trig struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &trig); err != nil {
		t.Fatalf("trigger body: %v", err)
	}
	req, _ := http.NewRequest(http.MethodDelete, base+"/triggers/"+trig.ID, nil)
	httpResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	delBody, _ := io.ReadAll(httpResp.Body)
	httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusOK || len(delBody) != 0 {
		t.Errorf("delete: %d %q, want 200 empty", httpResp.StatusCode, delBody)
	}
}

func TestCloudbuildRawOperationTypeURLs(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/v1/projects/" + project)

	resp, body := doJSON(t, http.MethodPost, base+"/builds",
		map[string]any{"steps": []any{map[string]any{"name": "alpine"}}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var op struct {
		Name     string `json:"name"`
		Done     bool   `json:"done"`
		Metadata struct {
			TypeURL string `json:"@type"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(body, &op); err != nil {
		t.Fatalf("operation body: %v", err)
	}
	if op.Done {
		t.Errorf("fresh operation done=true")
	}
	wantType := "type.googleapis.com/google.devtools.cloudbuild.v1.BuildOperationMetadata"
	if op.Metadata.TypeURL != wantType {
		t.Errorf("metadata @type: %q, want %q", op.Metadata.TypeURL, wantType)
	}

	// Poll the raw global operation to done and check the response @type.
	var raw map[string]any
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, body = doJSON(t, http.MethodGet, em.URL("/v1/"+op.Name), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("poll operation: %d %s", resp.StatusCode, body)
		}
		raw = nil
		if err := json.Unmarshal(body, &raw); err != nil {
			t.Fatalf("operation body: %v", err)
		}
		if raw["done"] == true {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("operation never finished")
		}
		time.Sleep(200 * time.Millisecond)
	}
	respField, ok := raw["response"].(map[string]any)
	if !ok {
		t.Fatalf("operation response missing: %s", body)
	}
	if got, want := respField["@type"], "type.googleapis.com/google.devtools.cloudbuild.v1.Build"; got != want {
		t.Errorf("response @type: %v, want %v", got, want)
	}
}

// startCloudbuildSlow starts the emulator with a long working phase: the
// queued phase stays short so a build reaches WORKING quickly.
func startCloudbuildSlow(t *testing.T) (*managedEmulator, string) {
	t.Helper()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "gcp-local.yaml")
	cfgBody := "project: " + project + "\nservices:\n  cloudbuild:\n    enabled: true\n    queued_seconds: 0.3\n    working_seconds: 30\n"
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o644); err != nil {
		t.Fatal(err)
	}
	return startEmulator(t, cfgPath), cfgPath
}
