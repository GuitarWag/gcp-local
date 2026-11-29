package gcplocaltest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
