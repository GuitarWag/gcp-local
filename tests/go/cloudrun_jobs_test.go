package gcplocaltest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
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

// buildJobsFixture compiles tests/go/fixtures/jobsfixture into a temp binary
// and returns the path. Each test builds its own fixture and removes it with
// t.Cleanup, so no shared state crosses tests.
func buildJobsFixture(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	tmp, err := os.MkdirTemp("", "gcp-local-jobsfixture-")
	if err != nil {
		t.Fatalf("mkdir temp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	out := filepath.Join(tmp, "jobsfixture")
	cmd := exec.Command("go", "build", "-o", out, "./fixtures/jobsfixture")
	cmd.Dir = wd
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build jobsfixture: %v: %s", err, msg)
	}
	return out
}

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

func newExecutionsClient(t *testing.T, em *testutil.Emulator) *run.ExecutionsClient {
	t.Helper()
	client, err := run.NewExecutionsRESTClient(context.Background(),
		option.WithoutAuthentication(),
		option.WithEndpoint("http://"+em.Host),
	)
	if err != nil {
		t.Fatalf("executions client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func newTasksClient(t *testing.T, em *testutil.Emulator) *run.TasksClient {
	t.Helper()
	client, err := run.NewTasksRESTClient(context.Background(),
		option.WithoutAuthentication(),
		option.WithEndpoint("http://"+em.Host),
	)
	if err != nil {
		t.Fatalf("tasks client: %v", err)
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

func executionName(jobID, execID string) string {
	return jobsName(jobID) + "/executions/" + execID
}

func tasksName(jobID, execID, taskID string) string {
	return executionName(jobID, execID) + "/tasks/" + taskID
}

// jobTemplateFor builds the fixture-carrying container template the SDK
// serializes into the job body without any fixture-specific extensions.
func jobTemplateFor(fixture, mode string, maxRetries int32) *runpb.ExecutionTemplate {
	return &runpb.ExecutionTemplate{
		TaskCount:   1,
		Parallelism: 1,
		Template: &runpb.TaskTemplate{
			Containers: []*runpb.Container{{
				Command: []string{fixture},
				Args:    []string{mode},
				Env: []*runpb.EnvVar{{
					Name:   "ECHO_TOKEN",
					Values: &runpb.EnvVar_Value{Value: "abc123"},
				}},
			}},
			Timeout: durationpb.New(30 * time.Second),
			Retries: &runpb.TaskTemplate_MaxRetries{MaxRetries: maxRetries},
		},
	}
}

// createJobsJob creates a job through the real SDK and polls the operation.
func createJobsJob(t *testing.T, client *run.JobsClient, id, fixture, mode string, maxRetries int32) *runpb.Job {
	t.Helper()
	op, err := client.CreateJob(context.Background(), &runpb.CreateJobRequest{
		Parent: jobsParent(),
		JobId:  id,
		Job: &runpb.Job{
			Name:     jobsName(id),
			Template: jobTemplateFor(fixture, mode, maxRetries),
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

func TestCloudRunJobsExecutionHappyPath(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	fixture := buildJobsFixture(t)
	jobsClient := newJobsClient(t, em)
	executionsClient := newExecutionsClient(t, em)
	tasksClient := newTasksClient(t, em)

	// 1. Create the job, then run it and poll operations.get until done.
	jobID := "jobs-happy"
	createJobsJob(t, jobsClient, jobID, fixture, "success", 0)

	op, err := jobsClient.RunJob(ctx, &runpb.RunJobRequest{Name: jobsName(jobID)})
	if err != nil {
		t.Fatalf("RunJob: %v", err)
	}
	exec, err := op.Wait(ctx)
	if err != nil {
		t.Fatalf("run operation wait: %v", err)
	}
	execName := exec.GetName()
	if execName == "" {
		t.Fatalf("run operation returned empty execution name")
	}
	if !strings.Contains(execName, "/jobs/"+jobID+"/executions/") {
		t.Errorf("execution name %s does not contain /jobs/%s/executions/", execName, jobID)
	}

	// The raw operation row must report done and carry the Execution payload.
	rawOp := readJobOperation(t, em, op.Name())
	if rawOp["done"] != true {
		t.Errorf("raw operation done: %v, want true", rawOp["done"])
	}
	resp, _ := rawOp["response"].(map[string]any)
	if resp == nil {
		t.Fatalf("raw operation response missing: %s", fmt.Sprint(rawOp))
	}
	if rtype, _ := resp["@type"].(string); !strings.HasSuffix(rtype, ".Execution") {
		t.Errorf("raw operation response @type %q, want Execution", rtype)
	}

	// 2. List + get the execution.
	it := executionsClient.ListExecutions(ctx, &runpb.ListExecutionsRequest{Parent: jobsName(jobID)})
	var listed *runpb.Execution
	for {
		e, err := it.Next()
		if err != nil {
			if err == iterator.Done {
				break
			}
			t.Fatalf("ListExecutions: %v", err)
		}
		listed = e
	}
	if listed == nil {
		t.Fatalf("ListExecutions returned no executions")
	}
	if got := listed.GetName(); got != execName {
		t.Errorf("listed execution name: %s, want %s", got, execName)
	}

	got, err := executionsClient.GetExecution(ctx, &runpb.GetExecutionRequest{Name: execName})
	if err != nil {
		t.Fatalf("GetExecution: %v", err)
	}
	if got.GetTaskCount() != 1 {
		t.Errorf("execution taskCount: %d, want 1", got.GetTaskCount())
	}
	if got.GetSucceededCount() != 1 {
		t.Errorf("execution succeededCount: %d, want 1", got.GetSucceededCount())
	}
	if got.GetFailedCount() != 0 {
		t.Errorf("execution failedCount: %d, want 0", got.GetFailedCount())
	}
	if got.GetCancelledCount() != 0 {
		t.Errorf("execution cancelledCount: %d, want 0", got.GetCancelledCount())
	}
	if got.GetRunningCount() != 0 {
		t.Errorf("execution runningCount: %d, want 0", got.GetRunningCount())
	}
	if got.GetRetriedCount() != 0 {
		t.Errorf("execution retriedCount: %d, want 0", got.GetRetriedCount())
	}
	if got.GetCompletionTime() == nil {
		t.Errorf("execution completionTime unset, want set")
	}
	readyState := ""
	for _, c := range got.GetConditions() {
		if c.GetType() == "Ready" {
			readyState = c.GetState().String()
		}
	}
	if readyState != "CONDITION_SUCCEEDED" {
		t.Errorf("Ready condition state: %s, want CONDITION_SUCCEEDED", readyState)
	}

	// 3. List + get tasks; assert index and success.
	itTasks := tasksClient.ListTasks(ctx, &runpb.ListTasksRequest{Parent: execName})
	var tasks []*runpb.Task
	for {
		task, err := itTasks.Next()
		if err != nil {
			if err == iterator.Done {
				break
			}
			t.Fatalf("ListTasks: %v", err)
		}
		tasks = append(tasks, task)
	}
	if len(tasks) != 1 {
		t.Fatalf("ListTasks returned %d tasks, want 1", len(tasks))
	}
	if tasks[0].GetIndex() != 0 {
		t.Errorf("task index: %d, want 0", tasks[0].GetIndex())
	}
	taskName := tasks[0].GetName()
	gotTask, err := tasksClient.GetTask(ctx, &runpb.GetTaskRequest{Name: taskName})
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if gotTask.GetIndex() != 0 {
		t.Errorf("get task index: %d, want 0", gotTask.GetIndex())
	}

	// 5. Delete the job; assert it is gone.
	deleteOp, err := jobsClient.DeleteJob(ctx, &runpb.DeleteJobRequest{Name: jobsName(jobID)})
	if err != nil {
		t.Fatalf("DeleteJob: %v", err)
	}
	if _, err := deleteOp.Wait(ctx); err != nil {
		t.Fatalf("delete operation wait: %v", err)
	}
	if _, err := jobsClient.GetJob(ctx, &runpb.GetJobRequest{Name: jobsName(jobID)}); err == nil {
		t.Errorf("GetJob after delete: nil error, want 404")
	}
}

func TestCloudRunJobsFailedTask(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	fixture := buildJobsFixture(t)
	jobsClient := newJobsClient(t, em)
	executionsClient := newExecutionsClient(t, em)
	tasksClient := newTasksClient(t, em)

	jobID := "jobs-fail"
	createJobsJob(t, jobsClient, jobID, fixture, "failure", 0)

	op, err := jobsClient.RunJob(ctx, &runpb.RunJobRequest{Name: jobsName(jobID)})
	if err != nil {
		t.Fatalf("RunJob: %v", err)
	}
	exec, err := op.Wait(ctx)
	if err != nil {
		t.Fatalf("run operation wait: %v", err)
	}

	got, err := executionsClient.GetExecution(ctx, &runpb.GetExecutionRequest{Name: exec.GetName()})
	if err != nil {
		t.Fatalf("GetExecution: %v", err)
	}
	if got.GetFailedCount() != 1 {
		t.Errorf("execution failedCount: %d, want 1", got.GetFailedCount())
	}
	if got.GetSucceededCount() != 0 {
		t.Errorf("execution succeededCount: %d, want 0", got.GetSucceededCount())
	}
	failedState := ""
	for _, c := range got.GetConditions() {
		if c.GetType() == "Ready" {
			failedState = c.GetState().String()
		}
	}
	if failedState != "CONDITION_FAILED" {
		t.Errorf("Ready condition state: %s, want CONDITION_FAILED", failedState)
	}

	// Tasks: index 0, and lastAttemptResult with the exit code.
	itTasks := tasksClient.ListTasks(ctx, &runpb.ListTasksRequest{Parent: exec.GetName()})
	var tasks []*runpb.Task
	for {
		task, err := itTasks.Next()
		if err != nil {
			if err == iterator.Done {
				break
			}
			t.Fatalf("ListTasks: %v", err)
		}
		tasks = append(tasks, task)
	}
	if len(tasks) != 1 {
		t.Fatalf("ListTasks returned %d tasks, want 1", len(tasks))
	}
	if tasks[0].GetIndex() != 0 {
		t.Errorf("task index: %d, want 0", tasks[0].GetIndex())
	}
	gotTask, err := tasksClient.GetTask(ctx, &runpb.GetTaskRequest{Name: tasks[0].GetName()})
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	attempt := gotTask.GetLastAttemptResult()
	if attempt == nil {
		t.Fatalf("task lastAttemptResult missing")
	}
	if attempt.GetExitCode() != 1 {
		t.Errorf("task exit code: %d, want 1", attempt.GetExitCode())
	}
}

func TestCloudRunJobsCancel(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	fixture := buildJobsFixture(t)
	jobsClient := newJobsClient(t, em)
	executionsClient := newExecutionsClient(t, em)

	jobID := "jobs-cancel"
	createJobsJob(t, jobsClient, jobID, fixture, "long-running", 0)

	runOp, err := jobsClient.RunJob(ctx, &runpb.RunJobRequest{Name: jobsName(jobID)})
	if err != nil {
		t.Fatalf("RunJob: %v", err)
	}

	// The job's latestCreatedExecution is set synchronously by the run
	// handler, so the execution name is resolvable before the terminal state.
	job, err := jobsClient.GetJob(ctx, &runpb.GetJobRequest{Name: jobsName(jobID)})
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	latest := job.GetLatestCreatedExecution()
	if latest == nil || latest.GetName() == "" {
		t.Fatalf("job latestCreatedExecution missing: %+v", job)
	}
	execName := latest.GetName()

	cancelOp, err := executionsClient.CancelExecution(ctx, &runpb.CancelExecutionRequest{Name: execName})
	if err != nil {
		t.Fatalf("CancelExecution: %v", err)
	}
	cancelled, err := cancelOp.Wait(ctx)
	if err != nil {
		t.Fatalf("cancel operation wait: %v", err)
	}
	if cancelled == nil || cancelled.GetName() == "" {
		t.Fatalf("cancel operation returned empty execution")
	}
	if cancelled.GetName() != execName {
		t.Errorf("cancelled execution name: %s, want %s", cancelled.GetName(), execName)
	}
	if got := cancelled.GetCancelledCount(); got != 1 {
		t.Errorf("execution cancelledCount: %d, want 1", got)
	}
	if cancelled.GetCompletionTime() == nil {
		t.Errorf("execution completionTime unset, want set")
	}
	if len(cancelled.GetConditions()) > 0 {
		t.Errorf("execution conditions after cancel: %+v, want none", cancelled.GetConditions())
	}
	// The run operation completes at the same terminal state.
	if _, err := runOp.Wait(ctx); err != nil {
		t.Fatalf("run operation wait: %v", err)
	}

	// A second cancel of the same terminal execution must fail with 400.
	_, err = executionsClient.CancelExecution(ctx, &runpb.CancelExecutionRequest{Name: execName})
	if err == nil {
		t.Fatalf("cancel of terminal execution: nil error, want 400")
	}
	if !strings.Contains(fmt.Sprint(err), "400") {
		t.Errorf("cancel of terminal execution error mentions wrong code: %v", err)
	}
}

func TestCloudRunJobsRaw(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v2/projects/" + project + "/locations/" + jobsLocation + "/jobs"

	validTemplate := map[string]any{
		"taskCount":   1,
		"parallelism": 1,
		"template": map[string]any{
			"timeout":    "30s",
			"maxRetries": 0,
			"containers": []any{map[string]any{
				"command": []string{"/bin/true"},
			}},
		},
	}

	// Duplicate jobs:create -> 409.
	first := map[string]any{
		"name":     jobsName("raw-dup"),
		"template": validTemplate,
	}
	resp, body := doJSON(t, http.MethodPost, base+"?jobId=raw-dup", first)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first create: %d %s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodPost, base+"?jobId=raw-dup", first)
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("duplicate create: %d, want 409: %s", resp.StatusCode, body)
	}

	// Missing job -> 404.
	resp, _ = doJSON(t, http.MethodGet, base+"/missing-job", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("get missing job: %d, want 404", resp.StatusCode)
	}

	// Create with no template -> 400.
	resp, body = doJSON(t, http.MethodPost, base+"?jobId=no-template", map[string]any{
		"name": jobsName("no-template"),
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("create with no template: %d, want 400: %s", resp.StatusCode, body)
	}

	// List on a missing location -> 200 with empty jobs.
	resp, body = doJSON(t, http.MethodGet,
		"http://"+em.Host+"/v2/projects/"+project+"/locations/no-such-location/jobs", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list on missing location: %d, want 200: %s", resp.StatusCode, body)
	}
	decoded := map[string]any{}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("list body: %v: %s", err, body)
	}
	jobs, _ := decoded["jobs"].([]any)
	if len(jobs) != 0 {
		t.Errorf("jobs on missing location: %v, want empty", jobs)
	}
}

// --- Coverage tests for the part-1 jobs surface (CRUD, operations, fallbacks).

// simpleTemplate builds a job template carrying a fixed command. Distinct
// from the fixture-carrying jobTemplateFor used by the full-flow tests.
func simpleTemplate(command ...string) *runpb.ExecutionTemplate {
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

// createSimpleJob creates a job through the real SDK and polls the operation.
func createSimpleJob(t *testing.T, client *run.JobsClient, id string, template *runpb.ExecutionTemplate) *runpb.Job {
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

// pollJob fetches the job until pred holds or the deadline lapses.
func pollJob(t *testing.T, client *run.JobsClient, name string, pred func(*runpb.Job) bool, label string) *runpb.Job {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(10 * time.Second)
	for {
		job, err := client.GetJob(ctx, &runpb.GetJobRequest{Name: name})
		if err == nil && pred(job) {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("poll %s: deadline exceeded", label)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func listJobNames(t *testing.T, client *run.JobsClient) []string {
	t.Helper()
	ctx := context.Background()
	it := client.ListJobs(ctx, &runpb.ListJobsRequest{Parent: jobsParent()})
	var names []string
	for {
		job, err := it.Next()
		if err != nil {
			if err == iterator.Done {
				return names
			}
			t.Fatalf("ListJobs: %v", err)
		}
		names = append(names, job.GetName())
	}
}

// pollJobList polls the list until it holds both expected jobs and the first
// one is the newer-created job (createTime descending).
func pollJobList(t *testing.T, client *run.JobsClient, wantFirst, wantSecond string) []string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		names := listJobNames(t, client)
		if len(names) >= 2 && names[0] == wantFirst && names[1] == wantSecond {
			return names
		}
		if time.Now().After(deadline) {
			t.Fatalf("poll jobs list: deadline exceeded, got %v", names)
		}
		time.Sleep(10 * time.Millisecond)
	}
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
			Template: simpleTemplate("/bin/true"),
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
	assertJobOperation(t, em, op.Name(), jobsName(id))

	// operations:wait on the stored operation reports done.
	opID := op.Name()[strings.LastIndex(op.Name(), "/")+1:]
	resp, body := doJSON(t, http.MethodPost,
		em.URL("/v2/projects/"+project+"/locations/"+jobsLocation+"/operations/"+opID+":wait"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("operations:wait: %d %s", resp.StatusCode, body)
	} else {
		waited := map[string]any{}
		if err := json.Unmarshal(body, &waited); err != nil {
			t.Errorf("operations:wait body: %v: %s", err, body)
		} else if waited["done"] != true {
			t.Errorf("operations:wait done: %v, want true", waited["done"])
		}
	}
}

func TestCloudRunJobsGetListPatchDelete(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	jobsClient := newJobsClient(t, em)

	idA := "jobs-crud-a"
	idB := "jobs-crud-b"
	createSimpleJob(t, jobsClient, idA, simpleTemplate("/bin/true"))
	createSimpleJob(t, jobsClient, idB, simpleTemplate("/bin/true"))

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
	pollJobList(t, jobsClient, jobsName(idB), jobsName(idA))

	// patch: generation +1, updateTime changes, template survives
	patchOp, err := jobsClient.UpdateJob(ctx, &runpb.UpdateJobRequest{
		Job: &runpb.Job{
			Name:     jobsName(idA),
			Template: simpleTemplate("/bin/echo", "updated"),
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
	pollJob(t, jobsClient, jobsName(idA), func(job *runpb.Job) bool {
		ut := job.GetUpdateTime()
		return ut != nil && ut.AsTime().After(beforeUpdate.AsTime())
	}, "updated job")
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
	if !strings.Contains(string(body), "ALREADY_EXISTS") {
		t.Errorf("duplicate create body: %s, want ALREADY_EXISTS", body)
	}
}

func TestCloudRunJobsValidation(t *testing.T) {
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

	// No template -> 400
	resp, body := doJSON(t, http.MethodPost, base+"?jobId=no-template", map[string]any{
		"name": jobsName("no-template"),
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("create with no template: %d, want 400: %s", resp.StatusCode, body)
	}

	// taskCount below 1 -> 400
	resp, body = doJSON(t, http.MethodPost, base+"?jobId=bad-task-count", map[string]any{
		"name":     jobsName("bad-task-count"),
		"template": map[string]any{"taskCount": 0, "template": map[string]any{
			"containers": []any{map[string]any{"command": []string{"/bin/true"}}},
		}},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("create with taskCount=0: %d, want 400: %s", resp.StatusCode, body)
	}

	// Missing jobId and missing name -> 400
	resp, body = doJSON(t, http.MethodPost, base, map[string]any{
		"template": validTemplate,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("create without id: %d, want 400: %s", resp.StatusCode, body)
	}

	// Invalid jobId -> 400
	resp, body = doJSON(t, http.MethodPost, base+"?jobId=Bad_Job", map[string]any{
		"name":     jobsName("bad_job"),
		"template": validTemplate,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("create with invalid jobId: %d, want 400: %s", resp.StatusCode, body)
	}

	// Invalid JSON body -> 400
	req, err := http.NewRequest(http.MethodPost, base+"?jobId=bad-json", strings.NewReader("{not json"))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	if resp2.StatusCode != http.StatusBadRequest {
		t.Errorf("create with invalid json: %d, want 400", resp2.StatusCode)
	}

	// body.Name is used when no jobId query param is provided -> 200
	resp, body = doJSON(t, http.MethodPost, base, map[string]any{
		"name":     "projects/" + project + "/locations/" + jobsLocation + "/jobs/body-name",
		"template": validTemplate,
	})
	if resp.StatusCode != http.StatusOK {
		t.Errorf("create with body name: %d, want 200: %s", resp.StatusCode, body)
	}
	op := map[string]any{}
	if err := json.Unmarshal(body, &op); err != nil {
		t.Fatalf("body name create body: %v: %s", err, body)
	}
	if metadata, _ := op["metadata"].(map[string]any); metadata == nil {
		t.Errorf("body name create op missing metadata: %s", body)
	} else if name, _ := metadata["name"].(string); name != jobsName("body-name") {
		t.Errorf("body name create op name: %s, want %s", name, jobsName("body-name"))
	}
}

func TestCloudRunJobsRawStubs(t *testing.T) {
	em := testutil.Start(t)
	jobsClient := newJobsClient(t, em)
	base := "http://" + em.Host + "/v2/projects/" + project + "/locations/" + jobsLocation + "/jobs"

	// Missing job -> 404
	resp, _ := doJSON(t, http.MethodGet, base+"/missing-job", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("get missing job: %d, want 404", resp.StatusCode)
	}
	// Missing job patch/delete -> 404
	resp, _ = doJSON(t, http.MethodPatch, base+"/missing-job", map[string]any{
		"name":     jobsName("missing-job"),
		"template": map[string]any{"taskCount": 1, "template": map[string]any{"containers": []any{map[string]any{"command": []string{"/bin/true"}}}}},
	})
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("patch missing job: %d, want 404", resp.StatusCode)
	}
	resp, _ = doJSON(t, http.MethodDelete, base+"/missing-job", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("delete missing job: %d, want 404", resp.StatusCode)
	}

	// List on a missing location -> 200 empty
	resp, body := doJSON(t, http.MethodGet,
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
	createSimpleJob(t, jobsClient, "raw-exec", simpleTemplate("/bin/true"))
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

	// Tasks list on a missing execution -> 404
	resp, _ = doJSON(t, http.MethodGet, jobBase+"/executions/exec-1/tasks", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("tasks list: %d, want 404", resp.StatusCode)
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

	// Executions on a missing job -> 404
	resp, _ = doJSON(t, http.MethodGet, base+"/missing-exec-job/executions", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("executions on missing job: %d, want 404", resp.StatusCode)
	}
	resp, _ = doJSON(t, http.MethodGet, base+"/missing-exec-job/executions/exec-1/tasks", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("tasks on missing job: %d, want 404", resp.StatusCode)
	}

	// jobs:run on a missing job -> 404; on a real job with no body -> 400
	resp, _ = doJSON(t, http.MethodPost, base+"/missing-job:run", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("jobs:run on missing job: %d, want 404", resp.StatusCode)
	}
	resp, _ = doJSON(t, http.MethodPost, jobBase+":run", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("jobs:run with empty body: %d, want 400", resp.StatusCode)
	}

	// Method not allowed: PUT on the collection and on an item
	resp, _ = doJSON(t, http.MethodPut, base, nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("put on jobs collection: %d, want 405", resp.StatusCode)
	}
	resp, _ = doJSON(t, http.MethodPut, base+"/raw-exec", nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("put on job item: %d, want 405", resp.StatusCode)
	}
}

func TestCloudRunJobsPagination(t *testing.T) {
	em := testutil.Start(t)
	jobsClient := newJobsClient(t, em)
	base := "http://" + em.Host + "/v2/projects/" + project + "/locations/" + jobsLocation + "/jobs"

	ids := []string{"jobs-page-1", "jobs-page-2", "jobs-page-3"}
	for _, id := range ids {
		createSimpleJob(t, jobsClient, id, simpleTemplate("/bin/true"))
	}

	firstPage, nextToken := listPage(t, base+"?pageSize=2")
	if len(firstPage) != 2 {
		t.Fatalf("first page returned %d jobs, want 2: %v", len(firstPage), firstPage)
	}
	if firstPage[0] != ids[2] || firstPage[1] != ids[1] {
		t.Errorf("first page order: %v, want [%s %s]", firstPage, ids[2], ids[1])
	}
	if nextToken == "" {
		t.Fatalf("first page nextPageToken empty, want a token")
	}

	secondPage, secondNext := listPage(t, base+"?pageSize=2&pageToken="+nextToken)
	if len(secondPage) != 1 || secondPage[0] != ids[0] {
		t.Errorf("second page: %v, want [%s]", secondPage, ids[0])
	}
	if secondNext != "" {
		t.Errorf("second page nextPageToken: %q, want empty", secondNext)
	}
}

func listPage(t *testing.T, url string) (names []string, nextToken string) {
	t.Helper()
	resp, body := doJSON(t, http.MethodGet, url, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list page: %d %s", resp.StatusCode, body)
	}
	decoded := map[string]any{}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("list page body: %v: %s", err, body)
	}
	for _, item := range decoded["jobs"].([]any) {
		job := item.(map[string]any)
		name, _ := job["name"].(string)
		names = append(names, name[strings.LastIndex(name, "/")+1:])
	}
	next, _ := decoded["nextPageToken"].(string)
	return names, next
}

func TestCloudRunJobsOperations(t *testing.T) {
	em := testutil.Start(t)
	jobsClient := newJobsClient(t, em)
	opBase := "http://" + em.Host + "/v2/projects/" + project + "/locations/" + jobsLocation + "/operations"

	// wait on a stored job op, then delete it and confirm the get 404s via the functions fallback.
	op, err := jobsClient.CreateJob(context.Background(), &runpb.CreateJobRequest{
		Parent: jobsParent(),
		JobId:  "jobs-ops",
		Job: &runpb.Job{
			Name:     jobsName("jobs-ops"),
			Template: simpleTemplate("/bin/true"),
		},
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	if _, err := op.Wait(context.Background()); err != nil {
		t.Fatalf("create operation wait: %v", err)
	}
	opID := op.Name()[strings.LastIndex(op.Name(), "/")+1:]

	resp, body := doJSON(t, http.MethodPost, opBase+"/"+opID+":wait", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("operations:wait: %d %s", resp.StatusCode, body)
	}

	resp, body = doJSON(t, http.MethodDelete, opBase+"/"+opID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("operations.delete: %d %s", resp.StatusCode, body)
	}

	resp, _ = doJSON(t, http.MethodGet, opBase+"/"+opID, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("operations.get after delete: %d, want 404", resp.StatusCode)
	}

	// The operations list is served by the functions fallback.
	resp, body = doJSON(t, http.MethodGet, opBase, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("operations list: %d %s", resp.StatusCode, body)
	}
	listDecoded := map[string]any{}
	if err := json.Unmarshal(body, &listDecoded); err != nil {
		t.Fatalf("operations list body: %v: %s", err, body)
	}
	if ops, _ := listDecoded["operations"].([]any); len(ops) != 0 {
		t.Errorf("operations list: %v, want empty", ops)
	}

	// Create a function via raw REST to record a functions operation.
	resp, body = doJSON(t, http.MethodPost,
		"http://"+em.Host+"/v2/projects/"+project+"/locations/"+jobsLocation+"/functions",
		map[string]any{"name": "projects/" + project + "/locations/" + jobsLocation + "/functions/fn-fallback"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create function: %d %s", resp.StatusCode, body)
	}
	funcOp := map[string]any{}
	if err := json.Unmarshal(body, &funcOp); err != nil {
		t.Fatalf("create function body: %v: %s", err, body)
	}
	funcOpID := strings.TrimPrefix(fmt.Sprintf("%v", funcOp["name"]), "projects/"+project+"/locations/"+jobsLocation+"/operations/")
	if funcOpID == "" {
		t.Fatalf("create function op name missing: %s", body)
	}

	resp, body = doJSON(t, http.MethodGet, opBase+"/"+funcOpID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("function operation get: %d %s", resp.StatusCode, body)
	}
	funcDecoded := map[string]any{}
	if err := json.Unmarshal(body, &funcDecoded); err != nil {
		t.Fatalf("function operation body: %v: %s", err, body)
	}
	if funcDecoded["done"] != true {
		t.Errorf("function operation done: %v, want true", funcDecoded["done"])
	}
	metadata, _ := funcDecoded["metadata"].(map[string]any)
	if metadata == nil {
		t.Fatalf("function operation metadata missing: %s", body)
	}
	if rtype, _ := metadata["@type"].(string); !strings.Contains(rtype, "OperationMetadata") {
		t.Errorf("function operation metadata @type %q, want OperationMetadata", rtype)
	}

	// The function op now appears in the operations list served through the
	// functions fallback.
	resp, body = doJSON(t, http.MethodGet, opBase, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("operations list: %d %s", resp.StatusCode, body)
	}
	if _, contains := decodeOperationsContaining(body, funcOpID); !contains {
		t.Errorf("function operation missing from the operations list: %s", body)
	}
}

// decodeOperationsContaining reports whether the decoded operations list body
// contains an operation with the given id (empty id matches any).
func decodeOperationsContaining(body []byte, id string) (map[string]any, bool) {
	decoded := map[string]any{}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, false
	}
	ops, _ := decoded["operations"].([]any)
	for _, item := range ops {
		op, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := op["name"].(string)
		if id == "" || strings.HasSuffix(name, "/operations/"+id) {
			return op, true
		}
	}
	return nil, false
}
