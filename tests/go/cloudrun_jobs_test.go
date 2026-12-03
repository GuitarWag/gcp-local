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
