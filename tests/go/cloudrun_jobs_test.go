package gcplocaltest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	run "cloud.google.com/go/run/apiv2"
	runpb "cloud.google.com/go/run/apiv2/runpb"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

const jobsLocation = "us-central1"

func newJobsClient(t *testing.T, em *testutil.Emulator) *run.JobsClient {
	t.Helper()
	client, err := run.NewJobsRESTClient(context.Background(),
		option.WithoutAuthentication(),
		option.WithEndpoint("http://"+em.Host),
	)
	if err != nil {
		t.Fatalf("jobs client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func jobsParent() string {
	return fmt.Sprintf("projects/%s/locations/%s", project, jobsLocation)
}

func jobsName(id string) string {
	return jobsParent() + "/jobs/" + id
}

func jobTemplateFor(command ...string) *runpb.ExecutionTemplate {
	return &runpb.ExecutionTemplate{
		TaskCount:   1,
		Parallelism: 1,
		Template: &runpb.TaskTemplate{
			Containers: []*runpb.Container{{
				Command: command,
			}},
			Timeout: durationpb.New(30 * time.Second),
		},
	}
}

func createJobsJob(t *testing.T, client *run.JobsClient, id string, template *runpb.ExecutionTemplate) *runpb.Job {
	t.Helper()
	op, err := client.CreateJob(context.Background(), &runpb.CreateJobRequest{
		Parent: jobsParent(),
		JobId:  id,
		Job: &runpb.Job{
			Name:     jobsName(id),
			Template: template,
		},
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	created, err := op.Wait(context.Background())
	if err != nil {
		t.Fatalf("create operation wait: %v", err)
	}
	if got := created.GetName(); got != jobsName(id) {
		t.Errorf("created job name: %s, want %s", got, jobsName(id))
	}
	return created
}

// readJobOperation fetches the operation by name and returns its decoded body.
func readJobOperation(t *testing.T, em *testutil.Emulator, opName string) map[string]any {
	t.Helper()
	opID := opName[strings.LastIndex(opName, "/")+1:]
	resp, body := doJSON(t, http.MethodGet,
		em.URL("/v2/projects/"+project+"/locations/"+jobsLocation+"/operations/"+opID), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("operations.get: %d %s", resp.StatusCode, body)
	}
	decoded := map[string]any{}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("operations.get body: %v: %s", err, body)
	}
	return decoded
}

// assertJobOperation checks the raw operation row: done, and a Job
// metadata/response with the matching Any type URL.
func assertJobOperation(t *testing.T, em *testutil.Emulator, opName, wantJobName string) {
	t.Helper()
	raw := readJobOperation(t, em, opName)
	if raw["done"] != true {
		t.Errorf("operation %s done: %v, want true", opName, raw["done"])
	}
	for _, field := range []string{"metadata", "response"} {
		rawField, _ := raw[field].(map[string]any)
		if rawField == nil {
			t.Errorf("operation %s %s missing: %s", opName, field, fmt.Sprint(raw))
			continue
		}
		rtype, _ := rawField["@type"].(string)
		if !strings.HasSuffix(rtype, ".Job") {
			t.Errorf("operation %s %s @type %q, want Job", opName, field, rtype)
		}
		if name, _ := rawField["name"].(string); name != wantJobName {
			t.Errorf("operation %s %s name: %s, want %s", opName, field, name, wantJobName)
		}
	}
}

func TestCloudRunJobsCreate(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	jobsClient := newJobsClient(t, em)

	id := "jobs-create"
	op, err := jobsClient.CreateJob(ctx, &runpb.CreateJobRequest{
		Parent: jobsParent(),
		JobId:  id,
		Job: &runpb.Job{
			Name:     jobsName(id),
			Template: jobTemplateFor("/bin/true"),
		},
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	created, err := op.Wait(ctx)
	if err != nil {
		t.Fatalf("create operation wait: %v", err)
	}
	if got := created.GetName(); got != jobsName(id) {
		t.Errorf("created job name: %s, want %s", got, jobsName(id))
	}
	if got := created.GetGeneration(); got != 1 {
		t.Errorf("created job generation: %d, want 1", got)
	}
	// The raw operations row must report done and carry the Job payload.
	assertJobOperation(t, em, op.Name(), jobsName(id))
}

func TestCloudRunJobsGetListPatchDelete(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	jobsClient := newJobsClient(t, em)

	idA := "jobs-crud-a"
	idB := "jobs-crud-b"
	createJobsJob(t, jobsClient, idA, jobTemplateFor("/bin/true"))
	time.Sleep(20 * time.Millisecond)
	createJobsJob(t, jobsClient, idB, jobTemplateFor("/bin/true"))

	// get
	got, err := jobsClient.GetJob(ctx, &runpb.GetJobRequest{Name: jobsName(idA)})
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if got.GetName() != jobsName(idA) {
		t.Errorf("got job name: %s, want %s", got.GetName(), jobsName(idA))
	}
	if got.GetGeneration() != 1 {
		t.Errorf("got job generation: %d, want 1", got.GetGeneration())
	}
	beforeUpdate := got.GetUpdateTime()
	if beforeUpdate == nil {
		t.Fatalf("job updateTime unset, want set")
	}

	// list: createTime descending (jobB created last, so it comes first)
	it := jobsClient.ListJobs(ctx, &runpb.ListJobsRequest{Parent: jobsParent()})
	var listed []*runpb.Job
	for {
		job, err := it.Next()
		if err != nil {
			if err == iterator.Done {
				break
			}
			t.Fatalf("ListJobs: %v", err)
		}
		listed = append(listed, job)
	}
	if len(listed) != 2 {
		t.Fatalf("ListJobs returned %d jobs, want 2", len(listed))
	}
	if listed[0].GetName() != jobsName(idB) {
		t.Errorf("list order: first job %s, want %s (createTime descending)", listed[0].GetName(), jobsName(idB))
	}
	if listed[1].GetName() != jobsName(idA) {
		t.Errorf("list order: second job %s, want %s", listed[1].GetName(), jobsName(idA))
	}

	// patch: generation +1, updateTime changes, template survives
	time.Sleep(20 * time.Millisecond)
	patchOp, err := jobsClient.UpdateJob(ctx, &runpb.UpdateJobRequest{
		Job: &runpb.Job{
			Name:     jobsName(idA),
			Template: jobTemplateFor("/bin/echo", "updated"),
		},
	})
	if err != nil {
		t.Fatalf("UpdateJob: %v", err)
	}
	patched, err := patchOp.Wait(ctx)
	if err != nil {
		t.Fatalf("update operation wait: %v", err)
	}
	if patched.GetName() != jobsName(idA) {
		t.Errorf("patched job name: %s, want %s", patched.GetName(), jobsName(idA))
	}
	if patched.GetGeneration() != 2 {
		t.Errorf("patched job generation: %d, want 2", patched.GetGeneration())
	}
	afterUpdate := patched.GetUpdateTime()
	if afterUpdate == nil {
		t.Fatalf("patched job updateTime unset, want set")
	}
	if !afterUpdate.AsTime().After(beforeUpdate.AsTime()) {
		t.Errorf("patched updateTime %v not after %v", afterUpdate, beforeUpdate)
	}
	patchCmd := patched.GetTemplate().GetTemplate().GetContainers()[0].GetCommand()
	if len(patchCmd) != 2 || patchCmd[0] != "/bin/echo" || patchCmd[1] != "updated" {
		t.Errorf("patched container command: %v, want [/bin/echo updated]", patchCmd)
	}
	assertJobOperation(t, em, patchOp.Name(), jobsName(idA))

	// delete: gone after delete; the delete operation is served too
	deleteOp, err := jobsClient.DeleteJob(ctx, &runpb.DeleteJobRequest{Name: jobsName(idA)})
	if err != nil {
		t.Fatalf("DeleteJob: %v", err)
	}
	if _, err := deleteOp.Wait(ctx); err != nil {
		t.Fatalf("delete operation wait: %v", err)
	}
	assertJobOperation(t, em, deleteOp.Name(), jobsName(idA))
	if _, err := jobsClient.GetJob(ctx, &runpb.GetJobRequest{Name: jobsName(idA)}); err == nil {
		t.Errorf("GetJob after delete: nil error, want 404")
	}
}

func TestCloudRunJobsDuplicateCreate(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v2/projects/" + project + "/locations/" + jobsLocation + "/jobs"
	validTemplate := map[string]any{
		"taskCount":   1,
		"parallelism": 1,
		"template": map[string]any{
			"timeout":    "30s",
			"maxRetries": 3,
			"containers": []any{map[string]any{"command": []string{"/bin/true"}}},
		},
	}
	first := map[string]any{"name": jobsName("raw-dup"), "template": validTemplate}

	resp, body := doJSON(t, http.MethodPost, base+"?jobId=raw-dup", first)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first create: %d %s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodPost, base+"?jobId=raw-dup", first)
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("duplicate create: %d, want 409: %s", resp.StatusCode, body)
	}
	if body == nil {
		t.Fatalf("duplicate create returned no body")
	}
	if !strings.Contains(string(body), "ALREADY_EXISTS") {
		t.Errorf("duplicate create body: %s, want ALREADY_EXISTS", body)
	}
}

func TestCloudRunJobsRaw(t *testing.T) {
	em := testutil.Start(t)
	jobsClient := newJobsClient(t, em)
	base := "http://" + em.Host + "/v2/projects/" + project + "/locations/" + jobsLocation + "/jobs"

	// Missing job -> 404
	resp, _ := doJSON(t, http.MethodGet, base+"/missing-job", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("get missing job: %d, want 404", resp.StatusCode)
	}

	// Create with no template -> 400
	resp, body := doJSON(t, http.MethodPost, base+"?jobId=no-template", map[string]any{
		"name": jobsName("no-template"),
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("create with no template: %d, want 400: %s", resp.StatusCode, body)
	}

	// List on a missing location -> 200 empty
	resp, body = doJSON(t, http.MethodGet,
		"http://"+em.Host+"/v2/projects/"+project+"/locations/no-such-location/jobs", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list on missing location: %d, want 200: %s", resp.StatusCode, body)
	}
	decoded := map[string]any{}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("list body: %v: %s", err, body)
	}
	if jobs, _ := decoded["jobs"].([]any); len(jobs) != 0 {
		t.Errorf("jobs on missing location: %v, want empty", jobs)
	}

	// Executions stubs on a real job
	createJobsJob(t, jobsClient, "raw-exec", jobTemplateFor("/bin/true"))
	jobBase := base + "/raw-exec"

	resp, body = doJSON(t, http.MethodGet, jobBase+"/executions", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("executions list: %d, want 200: %s", resp.StatusCode, body)
	}
	execDecoded := map[string]any{}
	if err := json.Unmarshal(body, &execDecoded); err != nil {
		t.Fatalf("executions list body: %v: %s", err, body)
	}
	if execs, _ := execDecoded["executions"].([]any); len(execs) != 0 {
		t.Errorf("executions list: %v, want empty", execs)
	}

	// Executions get / cancel / delete -> 404
	resp, _ = doJSON(t, http.MethodGet, jobBase+"/executions/exec-1", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("get execution: %d, want 404", resp.StatusCode)
	}
	resp, _ = doJSON(t, http.MethodPost, jobBase+"/executions/exec-1:cancel", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("cancel execution: %d, want 404", resp.StatusCode)
	}
	resp, _ = doJSON(t, http.MethodDelete, jobBase+"/executions/exec-1", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("delete execution: %d, want 404", resp.StatusCode)
	}

	// jobs:run -> 404
	resp, _ = doJSON(t, http.MethodPost, jobBase+":run", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("jobs:run: %d, want 404", resp.StatusCode)
	}
}
