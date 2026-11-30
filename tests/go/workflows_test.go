package gcplocaltest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	longrunningpb "cloud.google.com/go/longrunning/autogen/longrunningpb"
	workflows "cloud.google.com/go/workflows/apiv1"
	"cloud.google.com/go/workflows/apiv1/workflowspb"
	"github.com/GuitarWag/gcp-local/tests/go/testutil"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

const workflowsParent = "projects/" + project + "/locations/us-central1"

var revisionIDPattern = regexp.MustCompile(`^[0-9]{6}-[0-9a-z]{3}$`)

func newWorkflowsClient(t *testing.T, em *testutil.Emulator) *workflows.Client {
	t.Helper()
	ctx := context.Background()
	client, err := workflows.NewRESTClient(ctx,
		option.WithEndpoint("http://"+em.Host),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("workflows REST client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func workflowsSource(x string) string {
	return "main:\n  steps:\n    - init:\n        assign:\n          - " + x + ": 1\n"
}

func mustCreateWorkflow(t *testing.T, client *workflows.Client, id, source string) *workflowspb.Workflow {
	t.Helper()
	op, err := client.CreateWorkflow(context.Background(), &workflowspb.CreateWorkflowRequest{
		Parent:     workflowsParent,
		WorkflowId: id,
		Workflow: &workflowspb.Workflow{
			SourceCode: &workflowspb.Workflow_SourceContents{SourceContents: source},
		},
	})
	if err != nil {
		t.Fatalf("create workflow %s: %v", id, err)
	}
	wf, err := op.Wait(context.Background())
	if err != nil {
		t.Fatalf("create workflow %s wait: %v", id, err)
	}
	return wf
}

func TestWorkflowsCRUDLifecycle(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)
	ctx := context.Background()

	wf := mustCreateWorkflow(t, client, "life-a", workflowsSource("x"))
	wantName := workflowsParent + "/workflows/life-a"
	if wf.Name != wantName {
		t.Errorf("create name = %q, want %q", wf.Name, wantName)
	}
	if wf.State != workflowspb.Workflow_ACTIVE {
		t.Errorf("create state = %v, want ACTIVE", wf.State)
	}
	if !revisionIDPattern.MatchString(wf.RevisionId) {
		t.Errorf("revisionId %q does not match NNNNNN-xxx", wf.RevisionId)
	}
	if wf.CreateTime == nil || wf.UpdateTime == nil {
		t.Errorf("create timestamps missing: create=%v update=%v", wf.CreateTime, wf.UpdateTime)
	}

	got, err := client.GetWorkflow(ctx, &workflowspb.GetWorkflowRequest{Name: wantName})
	if err != nil {
		t.Fatalf("get workflow: %v", err)
	}
	if got.GetSourceContents() != workflowsSource("x") {
		t.Errorf("get sourceContents = %q, want the created source", got.GetSourceContents())
	}

	newRev := got.RevisionId
	upd, err := client.UpdateWorkflow(ctx, &workflowspb.UpdateWorkflowRequest{
		Workflow: &workflowspb.Workflow{
			Name:       wantName,
			SourceCode: &workflowspb.Workflow_SourceContents{SourceContents: workflowsSource("y")},
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"source_contents"}},
	})
	if err != nil {
		t.Fatalf("patch workflow: %v", err)
	}
	patched, err := upd.Wait(ctx)
	if err != nil {
		t.Fatalf("patch wait: %v", err)
	}
	if patched.RevisionId == newRev {
		t.Errorf("patch kept revisionId %q, want a new revision", patched.RevisionId)
	}
	if !revisionIDPattern.MatchString(patched.RevisionId) {
		t.Errorf("patched revisionId %q does not match NNNNNN-xxx", patched.RevisionId)
	}

	// life-b is created after the patch, so a newest-first list starts with it.
	mustCreateWorkflow(t, client, "life-b", workflowsSource("z"))
	it := client.ListWorkflows(ctx, &workflowspb.ListWorkflowsRequest{
		Parent:   workflowsParent,
		PageSize: 1,
	})
	var order []string
	for {
		item, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			t.Fatalf("list workflows: %v", err)
		}
		order = append(order, item.Name)
	}
	if len(order) != 2 {
		t.Fatalf("list returned %d workflows, want 2 (%v)", len(order), order)
	}
	if order[0] != workflowsParent+"/workflows/life-b" || order[1] != wantName {
		t.Errorf("list order = %v, want newest first [life-b life-a]", order)
	}

	// Duplicate create: HTTP 200 with a done Operation whose error is
	// ALREADY_EXISTS. Never a direct HTTP 409 on create.
	dup, err := client.CreateWorkflow(ctx, &workflowspb.CreateWorkflowRequest{
		Parent:     workflowsParent,
		WorkflowId: "life-a",
		Workflow: &workflowspb.Workflow{
			SourceCode: &workflowspb.Workflow_SourceContents{SourceContents: workflowsSource("x")},
		},
	})
	if err != nil {
		t.Fatalf("duplicate create returned a transport error, want 200 + operation: %v", err)
	}
	if _, err := dup.Wait(ctx); status.Code(err) != codes.AlreadyExists {
		t.Errorf("duplicate create wait = %v, want code AlreadyExists", err)
	}

	del, err := client.DeleteWorkflow(ctx, &workflowspb.DeleteWorkflowRequest{Name: wantName})
	if err != nil {
		t.Fatalf("delete workflow: %v", err)
	}
	if err := del.Wait(ctx); err != nil {
		t.Fatalf("delete wait: %v", err)
	}
	if _, err := client.GetWorkflow(ctx, &workflowspb.GetWorkflowRequest{Name: wantName}); apiCode(err) != http.StatusNotFound {
		t.Errorf("get deleted workflow = %v, want 404", err)
	}

	cleanup, err := client.DeleteWorkflow(ctx, &workflowspb.DeleteWorkflowRequest{Name: workflowsParent + "/workflows/life-b"})
	if err != nil {
		t.Fatalf("delete life-b: %v", err)
	}
	if err := cleanup.Wait(ctx); err != nil {
		t.Fatalf("delete life-b wait: %v", err)
	}
}

func TestWorkflowsOperationsGetShape(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	op, err := client.CreateWorkflow(context.Background(), &workflowspb.CreateWorkflowRequest{
		Parent:     workflowsParent,
		WorkflowId: "op-shape",
		Workflow: &workflowspb.Workflow{
			SourceCode: &workflowspb.Workflow_SourceContents{SourceContents: workflowsSource("x")},
		},
	})
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	raw, err := client.GetOperation(context.Background(), &longrunningpb.GetOperationRequest{Name: op.Name()})
	if err != nil {
		t.Fatalf("operations.get: %v", err)
	}
	if !raw.Done {
		t.Errorf("operation %s not done", raw.Name)
	}
	resp := raw.GetResponse()
	if resp == nil {
		t.Fatalf("operation %s has no response", raw.Name)
	}
	if got := resp.GetTypeUrl(); got != "type.googleapis.com/google.cloud.workflows.v1.Workflow" {
		t.Errorf("response @type = %q, want the Workflow Any type", got)
	}
}

func TestWorkflowsListPaginationWire(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	for _, id := range []string{"page-1", "page-2", "page-3"} {
		mustCreateWorkflow(t, client, id, workflowsSource("x"))
	}

	base := "http://" + em.Host + "/v1/" + workflowsParent + "/workflows"
	resp, body := doJSON(t, http.MethodGet, base+"?pageSize=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list page 1: %d %s", resp.StatusCode, body)
	}
	page1 := decodeList(t, body, "workflows")
	if len(page1) != 2 {
		t.Fatalf("page 1 returned %d items, want 2: %s", len(page1), body)
	}
	token := decodeString(t, body, "nextPageToken")
	if token == "" {
		t.Fatalf("page 1 has no nextPageToken: %s", body)
	}
	resp, body = doJSON(t, http.MethodGet, base+"?pageSize=2&pageToken="+token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list page 2: %d %s", resp.StatusCode, body)
	}
	page2 := decodeList(t, body, "workflows")
	if len(page2) != 1 {
		t.Fatalf("page 2 returned %d items, want 1: %s", len(page2), body)
	}
	if decodeString(t, body, "nextPageToken") != "" {
		t.Errorf("page 2 has a nextPageToken, want none: %s", body)
	}

	for _, id := range []string{"page-1", "page-2", "page-3"} {
		name := workflowsParent + "/workflows/" + id
		del, err := client.DeleteWorkflow(context.Background(), &workflowspb.DeleteWorkflowRequest{Name: name})
		if err != nil {
			t.Fatalf("delete %s: %v", id, err)
		}
		if err := del.Wait(context.Background()); err != nil {
			t.Fatalf("delete %s wait: %v", id, err)
		}
	}
}

func TestWorkflowsValidationAnd404(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)
	ctx := context.Background()

	cases := []struct {
		name string
		id   string
		src  string
	}{
		{"bad id first char", "9bad", workflowsSource("x")},
		{"bad id illegal char", "bad_id!", workflowsSource("x")},
		{"bad id trailing hyphen", "bad-", workflowsSource("x")},
		{"unparseable yaml", "ok-id", "::: not yaml ::"},
		{"missing main", "ok-id", "steps:\n  - init: {}\n"},
		{"main without steps", "ok-id", "main: {}\n"},
		{"empty steps", "ok-id", "main:\n  steps: []\n"},
		{"source over 128KB", "ok-id", "main:\n  steps:\n    - init: '" + strings.Repeat("a", 140*1024) + "'\n"},
	}
	for _, tc := range cases {
		_, err := client.CreateWorkflow(ctx, &workflowspb.CreateWorkflowRequest{
			Parent:     workflowsParent,
			WorkflowId: tc.id,
			Workflow: &workflowspb.Workflow{
				SourceCode: &workflowspb.Workflow_SourceContents{SourceContents: tc.src},
			},
		})
		if apiCode(err) != http.StatusBadRequest {
			t.Errorf("%s: create = %v, want 400", tc.name, err)
		}
	}

	name := workflowsParent + "/workflows/nope"
	if _, err := client.GetWorkflow(ctx, &workflowspb.GetWorkflowRequest{Name: name}); apiCode(err) != http.StatusNotFound {
		t.Errorf("get unknown = %v, want 404", err)
	}
	if _, err := client.UpdateWorkflow(ctx, &workflowspb.UpdateWorkflowRequest{
		Workflow: &workflowspb.Workflow{
			Name:       name,
			SourceCode: &workflowspb.Workflow_SourceContents{SourceContents: workflowsSource("x")},
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"source_contents"}},
	}); apiCode(err) != http.StatusNotFound {
		t.Errorf("patch unknown = %v, want 404", err)
	}
	if _, err := client.DeleteWorkflow(ctx, &workflowspb.DeleteWorkflowRequest{Name: name}); apiCode(err) != http.StatusNotFound {
		t.Errorf("delete unknown = %v, want 404", err)
	}
}

// apiCode extracts the HTTP status code that the REST client parsed from
// an error response. 0 means the error is not a wire error.
func apiCode(err error) int {
	var apiErr *googleapi.Error
	if errors.As(err, &apiErr) {
		return apiErr.Code
	}
	return 0
}

// decodeList extracts a JSON array field from a wire response body.
func decodeList(t *testing.T, body []byte, field string) []map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode response: %v (%s)", err, body)
	}
	items, ok := out[field].([]any)
	if !ok {
		t.Fatalf("response has no %q list: %s", field, body)
	}
	list := make([]map[string]any, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("%q item is not an object: %s", field, body)
		}
		list = append(list, m)
	}
	return list
}

// decodeString extracts a JSON string field from a wire response body.
func decodeString(t *testing.T, body []byte, field string) string {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode response: %v (%s)", err, body)
	}
	s, _ := out[field].(string)
	return s
}

// --- Execution helpers --------------------------------------------------
// The emulator serves the workflowexecutions REST surface at /v1/...; the
// pinned executions/apiv1 package (cloud.google.com/go/workflows v1.20.0)
// exposes only a gRPC client, so the executions scenarios drive the wire
// surface directly below — the same style the list-pagination test uses.

func execBase(em *testutil.Emulator, wfID string) string {
	return "http://" + em.Host + "/v1/projects/" + project + "/locations/us-central1/workflows/" + wfID + "/executions"
}

// createExecution POSTs an execution and returns its wire record.
func createExecution(t *testing.T, em *testutil.Emulator, wfID, argument string) map[string]any {
	t.Helper()
	body := map[string]any{}
	if argument != "" {
		body["argument"] = argument
	}
	resp, raw := doJSON(t, http.MethodPost, execBase(em, wfID), body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create execution: %d %s", resp.StatusCode, raw)
	}
	var rec map[string]any
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("decode create response: %v (%s)", err, raw)
	}
	return rec
}

func execIDFrom(t *testing.T, rec map[string]any) string {
	t.Helper()
	name, _ := rec["name"].(string)
	if i := strings.LastIndex(name, "/"); i >= 0 {
		return name[i+1:]
	}
	t.Fatalf("execution name %q has no id", name)
	return ""
}

// getExecution GETs one execution with a view and returns its wire record.
func getExecution(t *testing.T, em *testutil.Emulator, wfID, execID, view string) map[string]any {
	t.Helper()
	resp, raw := doJSON(t, http.MethodGet, execBase(em, wfID)+"/"+execID+"?view="+view, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get execution: %d %s", resp.StatusCode, raw)
	}
	var rec map[string]any
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("decode get response: %v (%s)", err, raw)
	}
	return rec
}

// waitTerminal polls until the execution leaves ACTIVE and returns the record.
func waitTerminal(t *testing.T, em *testutil.Emulator, wfID, execID string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		rec := getExecution(t, em, wfID, execID, "FULL")
		state, _ := rec["state"].(string)
		if state != "" && state != "ACTIVE" {
			return rec
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution %s did not reach a terminal state in 30s: %v", execID, rec)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// decodeErrorPayload decodes the error object's payload JSON.
func decodeErrorPayload(t *testing.T, rec map[string]any) map[string]any {
	t.Helper()
	errObj, ok := rec["error"].(map[string]any)
	if !ok {
		t.Fatalf("record has no error object: %v", rec)
	}
	payload, ok := errObj["payload"].(string)
	if !ok {
		t.Fatalf("error object has no string payload: %v", errObj)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(payload), &m); err != nil {
		t.Fatalf("decode error payload %q: %v", payload, err)
	}
	return m
}

func payloadTags(t *testing.T, payload map[string]any) []string {
	t.Helper()
	tags, ok := payload["tags"].([]any)
	if !ok {
		t.Fatalf("payload has no tags list: %v", payload)
	}
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		s, ok := tag.(string)
		if !ok {
			t.Fatalf("tag %v is not a string", tag)
		}
		out = append(out, s)
	}
	return out
}

// === Execution scenarios (#129) ===========================================

func TestWorkflowsExecutionSucceeded(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("backend saw %q, want %q", r.Method, http.MethodGet)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"word":"hello","count":7}`)
	}))
	defer backend.Close()

	source := "main:\n" +
		"  params:\n" +
		"    - args\n" +
		"  steps:\n" +
		"    - init:\n" +
		"        assign:\n" +
		"          - greeting: \"hi ${args.name}\"\n" +
		"    - fetch:\n" +
		"        call: http.get\n" +
		"        result: resp\n" +
		"        args:\n" +
		"          url: \"${args.base}/hello\"\n" +
		"    - return: \"${greeting} (${resp.body.word})\"\n"

	wf := mustCreateWorkflow(t, client, "exec-ok", source)

	argument := fmt.Sprintf(`{"base":"%s","name":"world"}`, backend.URL)
	created := createExecution(t, em, "exec-ok", argument)
	if created["argument"] != argument {
		t.Errorf("created argument = %v, want %q", created["argument"], argument)
	}
	if created["workflowRevisionId"] != wf.RevisionId {
		t.Errorf("created revisionId = %v, want %q", created["workflowRevisionId"], wf.RevisionId)
	}
	execID := execIDFrom(t, created)

	rec := waitTerminal(t, em, "exec-ok", execID)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
	}
	if rec["workflowRevisionId"] != wf.RevisionId {
		t.Errorf("revisionId = %v, want %q", rec["workflowRevisionId"], wf.RevisionId)
	}
	result, _ := rec["result"].(string)
	var decoded any
	if err := json.Unmarshal([]byte(result), &decoded); err != nil {
		t.Fatalf("result %q is not valid JSON: %v", result, err)
	}
	if decoded != "hi world (hello)" {
		t.Errorf("result = %v, want %q", decoded, "hi world (hello)")
	}
	if rec["endTime"] == nil || rec["duration"] == nil {
		t.Errorf("terminal record missing endTime/duration: %v", rec)
	}
}

func TestWorkflowsExecutionHttpFailure(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("backend saw %q, want %q", r.Method, http.MethodGet)
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer backend.Close()

	source := fmt.Sprintf("main:\n  steps:\n    - fetch:\n        call: http.get\n        args:\n          url: \"%s/missing\"\n", backend.URL)
	mustCreateWorkflow(t, client, "exec-http-fail", source)

	created := createExecution(t, em, "exec-http-fail", "")
	execID := execIDFrom(t, created)
	// Absent argument: the body is empty — creation must succeed.
	if created["argument"] != nil && created["argument"] != "" {
		t.Errorf("absent argument echoed as %v", created["argument"])
	}

	rec := waitTerminal(t, em, "exec-http-fail", execID)
	if rec["state"] != "FAILED" {
		t.Fatalf("state = %v, want FAILED: %v", rec["state"], rec)
	}
	payload := decodeErrorPayload(t, rec)
	tags := payloadTags(t, payload)
	if len(tags) != 1 || tags[0] != "HttpError" {
		t.Errorf("tags = %v, want [HttpError]", tags)
	}
	code, ok := payload["code"].(float64)
	if !ok || int(code) != 404 {
		t.Errorf("code = %v, want 404", payload["code"])
	}
	wantMsg := "call http.get " + backend.URL + "/missing returned status 404"
	if payload["message"] != wantMsg {
		t.Errorf("message = %v, want %q", payload["message"], wantMsg)
	}
}

func TestWorkflowsExecutionCancel(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	unblock := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-unblock
	}))
	defer func() { backend.Close() }()
	defer close(unblock)

	source := fmt.Sprintf("main:\n  steps:\n    - fetch:\n        call: http.get\n        args:\n          url: \"%s/block\"\n", backend.URL)
	mustCreateWorkflow(t, client, "exec-cancel", source)

	created := createExecution(t, em, "exec-cancel", "")
	execID := execIDFrom(t, created)
	// The backend blocks, so the execution stays ACTIVE: let the runner start.
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec := getExecution(t, em, "exec-cancel", execID, "FULL")
		if rec["state"] == "ACTIVE" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution never became ACTIVE: %v", rec)
		}
		time.Sleep(50 * time.Millisecond)
	}

	resp, raw := doJSON(t, http.MethodPost, execBase(em, "exec-cancel")+"/"+execID+":cancel", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel: %d %s", resp.StatusCode, raw)
	}
	rec := map[string]any{}
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("decode cancel response: %v (%s)", err, raw)
	}
	if rec["state"] != "CANCELLED" {
		t.Errorf("cancel state = %v, want CANCELLED: %v", rec["state"], rec)
	}
	payload := decodeErrorPayload(t, rec)
	tags := payloadTags(t, payload)
	if len(tags) != 1 || tags[0] != "Cancelled" {
		t.Errorf("tags = %v, want [Cancelled]", tags)
	}
	if payload["message"] != "execution cancelled" {
		t.Errorf("message = %v, want %q", payload["message"], "execution cancelled")
	}

	// The stored record stays terminal.
	got := waitTerminal(t, em, "exec-cancel", execID)
	if got["state"] != "CANCELLED" {
		t.Errorf("stored state = %v, want CANCELLED", got["state"])
	}
}

func TestWorkflowsExecutionCancelOnTerminal(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  steps:\n    - return: \"done\"\n"
	mustCreateWorkflow(t, client, "exec-term", source)

	created := createExecution(t, em, "exec-term", "")
	execID := execIDFrom(t, created)
	waitTerminal(t, em, "exec-term", execID)

	before := getExecution(t, em, "exec-term", execID, "FULL")
	if before["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v, want SUCCEEDED: %v", before["state"], before)
	}

	resp, raw := doJSON(t, http.MethodPost, execBase(em, "exec-term")+"/"+execID+":cancel", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel on terminal execution: %d %s", resp.StatusCode, raw)
	}
	after := map[string]any{}
	if err := json.Unmarshal(raw, &after); err != nil {
		t.Fatalf("decode cancel response: %v (%s)", err, raw)
	}
	if after["state"] != "SUCCEEDED" {
		t.Errorf("state = %v, want SUCCEEDED (cancel on terminal is not an error)", after["state"])
	}
	if after["endTime"] != before["endTime"] {
		t.Errorf("endTime = %v, want unchanged %v", after["endTime"], before["endTime"])
	}
	if after["duration"] != before["duration"] {
		t.Errorf("duration = %v, want unchanged %v", after["duration"], before["duration"])
	}
	if after["result"] != before["result"] {
		t.Errorf("result = %v, want unchanged %v", after["result"], before["result"])
	}
	if after["argument"] != before["argument"] {
		t.Errorf("argument = %v, want unchanged %v", after["argument"], before["argument"])
	}
}

func TestWorkflowsExecutionUnsupportedConstruct(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n" +
		"  steps:\n" +
		"    - fan:\n" +
		"        parallel:\n" +
		"          branches:\n" +
		"            - a:\n" +
		"                foo: 1\n"
	mustCreateWorkflow(t, client, "exec-parallel", source)

	created := createExecution(t, em, "exec-parallel", "")
	execID := execIDFrom(t, created)
	rec := waitTerminal(t, em, "exec-parallel", execID)
	if rec["state"] != "FAILED" {
		t.Fatalf("state = %v, want FAILED: %v", rec["state"], rec)
	}
	payload := decodeErrorPayload(t, rec)
	if payload["message"] != "unsupported construct: parallel" {
		t.Errorf("message = %v, want %q", payload["message"], "unsupported construct: parallel")
	}
}

func TestWorkflowsExecutionNotFound(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)
	mustCreateWorkflow(t, client, "exec-404", "main:\n  steps:\n    - return: \"ok\"\n")

	// 404 body: {"error":{"code":404,...}}
	resp, body := doJSON(t, http.MethodPost, execBase(em, "no-such-workflow"), map[string]any{"argument": "{}"})
	assertNotFound(t, resp, body)
	resp, body = doJSON(t, http.MethodGet, execBase(em, "no-such-workflow"), nil)
	assertNotFound(t, resp, body)
	resp, body = doJSON(t, http.MethodGet, execBase(em, "exec-404")+"/000000000001", nil)
	assertNotFound(t, resp, body)
	resp, body = doJSON(t, http.MethodPost, execBase(em, "exec-404")+"/000000000001:cancel", nil)
	assertNotFound(t, resp, body)
}

func assertNotFound(t *testing.T, resp *http.Response, body []byte) {
	t.Helper()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404: %s", resp.StatusCode, body)
		return
	}
	var errBody map[string]any
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Errorf("decode error body: %v (%s)", err, body)
		return
	}
	errObj, ok := errBody["error"].(map[string]any)
	if !ok {
		t.Errorf("error body has no error object: %s", body)
		return
	}
	if code, _ := errObj["code"].(float64); int(code) != 404 {
		t.Errorf("error code = %v, want 404", errObj["code"])
	}
}

func TestWorkflowsExecutionBadArgument(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)
	mustCreateWorkflow(t, client, "exec-bad-arg", "main:\n  steps:\n    - return: \"ok\"\n")

	// Invalid JSON argument.
	resp, body := doJSON(t, http.MethodPost, execBase(em, "exec-bad-arg"), map[string]any{"argument": "not json"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("invalid JSON argument: status = %d, want 400: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "argument must be valid JSON") {
		t.Errorf("invalid JSON argument body = %s, want the JSON error", body)
	}

	// Argument over the 32KB limit.
	big := `{"pad":"` + strings.Repeat("a", 33000) + `"}`
	resp, body = doJSON(t, http.MethodPost, execBase(em, "exec-bad-arg"), map[string]any{"argument": big})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("oversize argument: status = %d, want 400: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "32KB") {
		t.Errorf("oversize argument body = %s, want the 32KB error", body)
	}

	// Non-string argument.
	resp, body = doJSON(t, http.MethodPost, execBase(em, "exec-bad-arg"), map[string]any{"argument": map[string]any{"x": 1}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("non-string argument: status = %d, want 400: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "must be a JSON string") {
		t.Errorf("non-string argument body = %s, want the JSON-string error", body)
	}
}

func TestWorkflowsExecutionListViewsAndOrdering(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  steps:\n    - return: \"ok\"\n"
	mustCreateWorkflow(t, client, "exec-list-views", source)

	var created []map[string]any
	for i := 0; i < 3; i++ {
		created = append(created, createExecution(t, em, "exec-list-views", fmt.Sprintf(`{"n":%d}`, i)))
		waitTerminal(t, em, "exec-list-views", execIDFrom(t, created[len(created)-1]))
	}

	// Default view is BASIC; the documented field set is
	// name/startTime/endTime/duration/state/workflowRevisionId.
	resp, body := doJSON(t, http.MethodGet, execBase(em, "exec-list-views"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list BASIC: %d %s", resp.StatusCode, body)
	}
	basicItems := decodeList(t, body, "executions")
	if len(basicItems) != 3 {
		t.Fatalf("BASIC list returned %d items, want 3: %s", len(basicItems), body)
	}
	for _, item := range basicItems {
		for _, key := range []string{"name", "state", "startTime", "endTime", "duration", "workflowRevisionId"} {
			if _, ok := item[key]; !ok {
				t.Errorf("BASIC item %v missing %q: %v", item["name"], key, item)
			}
		}
		for _, key := range []string{"argument", "result", "error", "createTime", "labels", "callLogLevel", "sourceContents"} {
			if _, ok := item[key]; ok {
				t.Errorf("BASIC item %v unexpectedly carries %q: %v", item["name"], key, item)
			}
		}
	}
	// Newest first.
	names := make([]string, 0, len(basicItems))
	for _, item := range basicItems {
		name, _ := item["name"].(string)
		names = append(names, name)
	}
	for i, idx := range []int{2, 1, 0} {
		want, _ := created[idx]["name"].(string)
		if names[i] != want {
			t.Errorf("item %d = %s, want %s (newest first)", i, names[i], want)
		}
	}

	// FULL view carries the full record.
	resp, body = doJSON(t, http.MethodGet, execBase(em, "exec-list-views")+"?view=FULL", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list FULL: %d %s", resp.StatusCode, body)
	}
	fullItems := decodeList(t, body, "executions")
	if len(fullItems) != 3 {
		t.Fatalf("FULL list returned %d items, want 3: %s", len(fullItems), body)
	}
	for _, item := range fullItems {
		for _, key := range []string{"name", "state", "argument", "result", "createTime", "startTime", "workflowRevisionId", "callLogLevel"} {
			if _, ok := item[key]; !ok {
				t.Errorf("FULL item %v missing %q: %v", item["name"], key, item)
			}
		}
		if _, ok := item["sourceContents"]; ok {
			t.Errorf("FULL item %v carries internal sourceContents: %v", item["name"], item)
		}
	}
}

func TestWorkflowsExecutionListPagination(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  steps:\n    - return: \"ok\"\n"
	mustCreateWorkflow(t, client, "exec-list-pages", source)

	// 101 executions so the 100-item BASIC cap and the 100-item FULL cap are
	// observable.
	const total = 101
	for i := 0; i < total; i++ {
		createExecution(t, em, "exec-list-pages", fmt.Sprintf(`{"i":%d}`, i))
	}

	// Walk pages of 10: every execution exactly once, no duplicates.
	seen := map[string]int{}
	token := ""
	pages := 0
	for {
		q := "?pageSize=10"
		if token != "" {
			q += "&pageToken=" + token
		}
		resp, body := doJSON(t, http.MethodGet, execBase(em, "exec-list-pages")+q, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("page %d: %d %s", pages+1, resp.StatusCode, body)
		}
		items := decodeList(t, body, "executions")
		for _, item := range items {
			name, _ := item["name"].(string)
			if name == "" {
				t.Fatalf("page %d has an item with no name: %v", pages+1, item)
			}
			seen[name]++
			if _, ok := item["argument"]; ok {
				t.Errorf("BASIC page item %v carries argument: %v", name, item)
			}
		}
		pages++
		if pages > 30 {
			t.Fatalf("pagination did not terminate after %d pages", pages)
		}
		token = decodeString(t, body, "nextPageToken")
		if token == "" {
			break
		}
	}
	if pages != 11 {
		t.Errorf("walked %d pages, want 11", pages)
	}
	if len(seen) != total {
		t.Errorf("seen %d unique executions, want %d", len(seen), total)
	}
	for name, count := range seen {
		if count > 1 {
			t.Errorf("execution %s seen %d times", name, count)
		}
	}

	// BASIC view coerces an oversize pageSize down to 1000: all 101 items
	// fit in one page.
	resp, body := doJSON(t, http.MethodGet, execBase(em, "exec-list-pages")+"?pageSize=2000", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("BASIC oversize pageSize: %d %s", resp.StatusCode, body)
	}
	if items := decodeList(t, body, "executions"); len(items) != total {
		t.Errorf("BASIC pageSize=2000 returned %d items, want %d (coerced to 1000, fit in one page)", len(items), total)
	}
	if token := decodeString(t, body, "nextPageToken"); token != "" {
		t.Errorf("BASIC pageSize=2000 has nextPageToken %q, want none (single page): %s", token, body)
	}

	// FULL view coerces an oversize pageSize down to 100: one page does not
	// hold all 101 items.
	resp, body = doJSON(t, http.MethodGet, execBase(em, "exec-list-pages")+"?view=FULL&pageSize=200", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("FULL oversize pageSize: %d %s", resp.StatusCode, body)
	}
	if items := decodeList(t, body, "executions"); len(items) != 100 {
		t.Errorf("FULL pageSize=200 returned %d items, want 100", len(items))
	}
	if token := decodeString(t, body, "nextPageToken"); token == "" {
		t.Errorf("FULL pageSize=200 has no nextPageToken, want one for the 101st item: %s", body)
	}

	// The walk above already asserts the final page carries no nextPageToken.
}

// === Execution constructs coverage (coverage ratchet) ==================

// runAndPoll creates the given execution and polls it to a terminal state.
func runAndPoll(t *testing.T, em *testutil.Emulator, wfID, argument string) map[string]any {
	t.Helper()
	created := createExecution(t, em, wfID, argument)
	execID := execIDFrom(t, created)
	return waitTerminal(t, em, wfID, execID)
}

// assertFailedContains requires the record to be FAILED and the error
// payload message to contain the want substring.
func assertFailedContains(t *testing.T, rec map[string]any, want string) {
	t.Helper()
	if rec["state"] != "FAILED" {
		t.Fatalf("state = %v, want FAILED: %v", rec["state"], rec)
	}
	payload := decodeErrorPayload(t, rec)
	msg, _ := payload["message"].(string)
	if !strings.Contains(msg, want) {
		t.Errorf("payload message = %q, want substring %q", msg, want)
	}
}

// resultJSON returns the raw JSON result carried by the record.
func resultJSON(t *testing.T, rec map[string]any) string {
	t.Helper()
	result, _ := rec["result"].(string)
	if result == "" {
		t.Fatalf("record has no result: %v", rec)
	}
	return result
}

// resultString requires the result to be a JSON string and returns contents.
func resultString(t *testing.T, rec map[string]any) string {
	t.Helper()
	result := resultJSON(t, rec)
	var decoded any
	if err := json.Unmarshal([]byte(result), &decoded); err != nil {
		t.Fatalf("result %q is not valid JSON: %v", result, err)
	}
	s, ok := decoded.(string)
	if !ok {
		t.Fatalf("result = %v, want a string", decoded)
	}
	return s
}

func TestWorkflowsExecutionSwitch(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	t.Run("matched case with steps", func(t *testing.T) {
		source := "main:\n" +
			"  steps:\n" +
			"    - init:\n" +
			"        assign:\n" +
			"          - n: 3\n" +
			"    - pick:\n" +
			"        switch:\n" +
			"          - condition: \"${n} >= 3\"\n" +
			"            steps:\n" +
			"              - return: \"${n} is big\"\n" +
			"          - condition: \"${n} < 3\"\n" +
			"            return: \"${n} is small\"\n"
		mustCreateWorkflow(t, client, "exec-sw-steps", source)
		rec := runAndPoll(t, em, "exec-sw-steps", "")
		if rec["state"] != "SUCCEEDED" {
			t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
		}
		if s := resultString(t, rec); s != "3 is big" {
			t.Errorf("result = %q, want %q", s, "3 is big")
		}
	})

	t.Run("matched case with return", func(t *testing.T) {
		source := "main:\n" +
			"  steps:\n" +
			"    - init:\n" +
			"        assign:\n" +
			"          - flag: true\n" +
			"    - pick:\n" +
			"        switch:\n" +
			"          - condition: \"${flag}\"\n" +
			"            return: \"flag matched\"\n" +
			"          - condition: \"${never}\"\n" +
			"            return: \"never\"\n"
		mustCreateWorkflow(t, client, "exec-sw-return", source)
		rec := runAndPoll(t, em, "exec-sw-return", "")
		if rec["state"] != "SUCCEEDED" {
			t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
		}
		if s := resultString(t, rec); s != "flag matched" {
			t.Errorf("result = %q, want %q", s, "flag matched")
		}
	})

	t.Run("no-match falls through", func(t *testing.T) {
		source := "main:\n" +
			"  steps:\n" +
			"    - init:\n" +
			"        assign:\n" +
			"          - flag: false\n" +
			"    - pick:\n" +
			"        switch:\n" +
			"          - condition: \"${flag}\"\n" +
			"            return: \"never\"\n"
		mustCreateWorkflow(t, client, "exec-sw-none", source)
		rec := runAndPoll(t, em, "exec-sw-none", "")
		if rec["state"] != "SUCCEEDED" {
			t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
		}
		if _, ok := rec["result"]; ok {
			t.Errorf("no-match execution carries a result: %v", rec["result"])
		}
	})

	t.Run("condition errors", func(t *testing.T) {
		source := "main:\n" +
			"  steps:\n" +
			"    - pick:\n" +
			"        switch:\n" +
			"          - condition: \"${nope}\"\n" +
			"            return: \"x\"\n"
		mustCreateWorkflow(t, client, "exec-sw-err", source)
		rec := runAndPoll(t, em, "exec-sw-err", "")
		assertFailedContains(t, rec, "undefined variable: nope")
	})
}

func TestWorkflowsExecutionFor(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	tilLiteral := "main:\n" +
		"  steps:\n" +
		"    - init:\n" +
		"        assign:\n" +
		"          - total: 0\n" +
		"    - loop:\n" +
		"        for:\n" +
		"          value: i\n" +
		"          in: [1, 2, 3]\n" +
		"          steps:\n" +
		"            - step:\n" +
		"                assign:\n" +
		"                  - total: \"${total + i}\"\n" +
		"    - return: \"${total}\"\n"
	mustCreateWorkflow(t, client, "exec-for-list", tilLiteral)
	rec := runAndPoll(t, em, "exec-for-list", "")
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
	}
	if r := resultJSON(t, rec); r != "6" {
		t.Errorf("result = %q, want %q", r, "6")
	}

	trange := "main:\n" +
		"  steps:\n" +
		"    - init:\n" +
		"        assign:\n" +
		"          - total: 0\n" +
		"    - loop:\n" +
		"        for:\n" +
		"          value: i\n" +
		"          in: ${range(1, 5)}\n" +
		"          steps:\n" +
		"            - step:\n" +
		"                assign:\n" +
		"                  - total: \"${total + i}\"\n" +
		"    - return: \"${total}\"\n"
	mustCreateWorkflow(t, client, "exec-for-range", trange)
	rec = runAndPoll(t, em, "exec-for-range", "")
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
	}
	if r := resultJSON(t, rec); r != "10" {
		t.Errorf("result = %q, want %q", r, "10")
	}
}

func TestWorkflowsExecutionReturn(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)
	mustCreateWorkflow(t, client, "exec-return", "main:\n  steps:\n    - return: \"hello world\"\n")
	rec := runAndPoll(t, em, "exec-return", "")
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
	}
	if s := resultString(t, rec); s != "hello world" {
		t.Errorf("result = %q, want %q", s, "hello world")
	}
}

func TestWorkflowsExecutionHttpPostAndCall(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	type observed struct {
		method, body, header, query string
	}
	seen := make(chan observed, 1)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen <- observed{r.Method, string(b), r.Header.Get("X-Test"), r.URL.Query().Get("q")}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"word":"hello"}`)
	}))
	defer backend.Close()

	source := "main:\n" +
		"  params: [base, who]\n" +
		"  steps:\n" +
		"    - fetch:\n" +
		"        call: http.post\n" +
		"        result: resp\n" +
		"        args:\n" +
		"          url: \"${base}/submit\"\n" +
		"          headers:\n" +
		"            X-Test: from-header\n" +
		"          query:\n" +
		"            q: one\n" +
		"          body:\n" +
		"            greeting: \"hi ${who}\"\n" +
		"    - return: \"${resp.code} ${resp.body.word}\"\n"
	mustCreateWorkflow(t, client, "exec-post", source)
	argument := fmt.Sprintf(`{"base":"%s","who":"world"}`, backend.URL)
	rec := runAndPoll(t, em, "exec-post", argument)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
	}
	if s := resultString(t, rec); s != "200 hello" {
		t.Errorf("result = %q, want %q", s, "200 hello")
	}
	obs := <-seen
	if obs.method != http.MethodPost {
		t.Errorf("backend saw method %q, want POST", obs.method)
	}
	if obs.body != `{"greeting":"hi world"}` {
		t.Errorf("backend body = %q, want %q", obs.body, `{"greeting":"hi world"}`)
	}
	if obs.header != "from-header" {
		t.Errorf("backend header = %q, want %q", obs.header, "from-header")
	}
	if obs.query != "one" {
		t.Errorf("backend query = %q, want %q", obs.query, "one")
	}

	t.Run("string body", func(t *testing.T) {
		type observed2 struct{ body string }
		seen2 := make(chan observed2, 1)
		strBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			seen2 <- observed2{string(b)}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"word":"hello"}`)
		}))
		defer strBackend.Close()
		strSource := "main:\n" +
			"  params: [base]\n" +
			"  steps:\n" +
			"    - fetch:\n" +
			"        call: http.post\n" +
			"        result: resp\n" +
			"        args:\n" +
			"          url: \"${base}/submit\"\n" +
			"          body: \"raw-wire\"\n" +
			"    - return: \"${resp.body.word}\"\n"
		mustCreateWorkflow(t, client, "exec-post-str", strSource)
		rec := runAndPoll(t, em, "exec-post-str", fmt.Sprintf(`"%s"`, strBackend.URL))
		if rec["state"] != "SUCCEEDED" {
			t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
		}
		if s := resultString(t, rec); s != "hello" {
			t.Errorf("result = %q, want %q", s, "hello")
		}
		if obs2 := <-seen2; obs2.body != "raw-wire" {
			t.Errorf("backend body = %q, want %q", obs2.body, "raw-wire")
		}
	})

	callBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("backend saw %q, want PUT", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"word":"hello"}`)
	}))
	defer callBackend.Close()
	callSource := "main:\n" +
		"  params: [base]\n" +
		"  steps:\n" +
		"    - fetch:\n" +
		"        call: http.call\n" +
		"        result: resp\n" +
		"        args:\n" +
		"          url: \"${base}/put\"\n" +
		"          method: \"PUT\"\n" +
		"    - return: \"${resp.body.word}\"\n"
	mustCreateWorkflow(t, client, "exec-call", callSource)
	rec = runAndPoll(t, em, "exec-call", fmt.Sprintf(`"%s"`, callBackend.URL))
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("http.call state = %v, want SUCCEEDED: %v", rec["state"], rec)
	}
	if s := resultString(t, rec); s != "hello" {
		t.Errorf("http.call result = %q, want %q", s, "hello")
	}
}

func TestWorkflowsExecutionInterpolation(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)
	source := "main:\n" +
		"  steps:\n" +
		"    - init:\n" +
		"        assign:\n" +
		"          - m:\n" +
		"              a: b\n" +
		"              list: [10, 20, 30]\n" +
		"              name: x\n" +
		"          - nested:\n" +
		"              deep: inner-value\n" +
		"    - return: \"${m.name}:${m.a}:${m.list[1]}:${nested.deep}\"\n"
	mustCreateWorkflow(t, client, "exec-interp", source)
	rec := runAndPoll(t, em, "exec-interp", "")
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
	}
	if s := resultString(t, rec); s != "x:b:20:inner-value" {
		t.Errorf("result = %q, want %q", s, "x:b:20:inner-value")
	}
}

func TestWorkflowsExecutionOperators(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)
	source := "main:\n" +
		"  steps:\n" +
		"    - init:\n" +
		"        assign:\n" +
		"          - a: 10\n" +
		"          - b: 3\n" +
		"          - flag: true\n" +
		"          - list: [1, 2, 3]\n" +
		"    - return: \"${a + b} ${a * b} ${a / b} ${a % b} ${a > b} ${a <= 10} ${a > 5 and b < 4} ${a <= 5 or b > 2} ${not flag} ${1 in list} ${9 in list} ${'x' in {x: 1}} ${'hello ' + 'world'}\"\n"
	mustCreateWorkflow(t, client, "exec-ops", source)
	rec := runAndPoll(t, em, "exec-ops", "")
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
	}
	want := "13 30 3.3333333333333335 1 true true true true false true false true hello world"
	if s := resultString(t, rec); s != want {
		t.Errorf("result = %q, want %q", s, want)
	}
}

func TestWorkflowsExecutionErrorPaths(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	t.Run("unparseable source is rejected at deploy", func(t *testing.T) {
		_, err := client.CreateWorkflow(context.Background(), &workflowspb.CreateWorkflowRequest{
			Parent:     workflowsParent,
			WorkflowId: "ok-id",
			Workflow: &workflowspb.Workflow{
				SourceCode: &workflowspb.Workflow_SourceContents{SourceContents: "::: not yaml ::"},
			},
		})
		if apiCode(err) != http.StatusBadRequest {
			t.Errorf("create unparseable source = %v, want 400", err)
		}
	})

	t.Run("run-time structure failure", func(t *testing.T) {
		source := "main:\n" +
			"  steps:\n" +
			"    - init:\n" +
			"        assign:\n" +
			"          - x: 1\n" +
			"  frob: 2\n"
		mustCreateWorkflow(t, client, "exec-err-structure", source)
		rec := runAndPoll(t, em, "exec-err-structure", "")
		assertFailedContains(t, rec, "unsupported routine key: frob")
	})

	t.Run("undefined variable", func(t *testing.T) {
		mustCreateWorkflow(t, client, "exec-err-undef", "main:\n  steps:\n    - return: \"${nope}\"\n")
		rec := runAndPoll(t, em, "exec-err-undef", "")
		assertFailedContains(t, rec, "undefined variable: nope")
	})

	t.Run("type error", func(t *testing.T) {
		source := "main:\n" +
			"  steps:\n" +
			"    - init:\n" +
			"        assign:\n" +
			"          - s: hello\n" +
			"    - return: \"${s + 1}\"\n"
		mustCreateWorkflow(t, client, "exec-err-type", source)
		rec := runAndPoll(t, em, "exec-err-type", "")
		assertFailedContains(t, rec, "invalid operands")
	})

	t.Run("switch case without steps or return", func(t *testing.T) {
		source := "main:\n" +
			"  steps:\n" +
			"    - init:\n" +
			"        assign:\n" +
			"          - flag: true\n" +
			"    - pick:\n" +
			"        switch:\n" +
			"          - condition: \"${flag}\"\n" +
			"            nope: foo\n"
		mustCreateWorkflow(t, client, "exec-err-sw", source)
		rec := runAndPoll(t, em, "exec-err-sw", "")
		assertFailedContains(t, rec, "switch condition body must have steps or return")
	})

	t.Run("for over a non-list", func(t *testing.T) {
		source := "main:\n" +
			"  steps:\n" +
			"    - loop:\n" +
			"        for:\n" +
			"          value: i\n" +
			"          in: 42\n" +
			"          steps:\n" +
			"            - x:\n" +
			"                assign:\n" +
			"                  - total: 1\n"
		mustCreateWorkflow(t, client, "exec-err-for", source)
		rec := runAndPoll(t, em, "exec-err-for", "")
		assertFailedContains(t, rec, "for in must be a list")
	})
}

func TestWorkflowsExecutionDeleteCascade(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)
	ctx := context.Background()

	unblock := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-unblock
	}))
	defer func() { backend.Close() }()
	defer close(unblock)

	quickSource := "main:\n  steps:\n    - return: \"done\"\n"
	mustCreateWorkflow(t, client, "exec-cascade-quick", quickSource)
	quickExec := runAndPoll(t, em, "exec-cascade-quick", "")
	quickID := execIDFrom(t, quickExec)
	if quickExec["state"] != "SUCCEEDED" {
		t.Fatalf("quick state = %v, want SUCCEEDED: %v", quickExec["state"], quickExec)
	}

	blockSource := fmt.Sprintf("main:\n  steps:\n    - fetch:\n        call: http.get\n        args:\n          url: \"%s/slow\"\n", backend.URL)
	mustCreateWorkflow(t, client, "exec-cascade-block", blockSource)
	blockExec := createExecution(t, em, "exec-cascade-block", "")
	blockID := execIDFrom(t, blockExec)
	deadline := time.Now().Add(10 * time.Second)
	for {
		rec := getExecution(t, em, "exec-cascade-block", blockID, "FULL")
		if rec["state"] == "ACTIVE" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("blocking execution never became ACTIVE: %v", rec)
		}
		time.Sleep(25 * time.Millisecond)
	}

	for _, wfID := range []string{"exec-cascade-quick", "exec-cascade-block"} {
		del, err := client.DeleteWorkflow(ctx, &workflowspb.DeleteWorkflowRequest{Name: workflowsParent + "/workflows/" + wfID})
		if err != nil {
			t.Fatalf("delete %s: %v", wfID, err)
		}
		if err := del.Wait(ctx); err != nil {
			t.Fatalf("delete %s wait: %v", wfID, err)
		}
	}

	for _, pair := range []struct {
		wfID, execID string
	}{{"exec-cascade-quick", quickID}, {"exec-cascade-block", blockID}} {
		resp, body := doJSON(t, http.MethodGet, execBase(em, pair.wfID)+"/"+pair.execID, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("get %s/%s after delete: %d %s, want 404", pair.wfID, pair.execID, resp.StatusCode, body)
		}
	}
}

func TestWorkflowsExecutionFormats(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	t.Run("operator formats", func(t *testing.T) {
		source := "main:\n" +
			"  steps:\n" +
			"    - return: \"${2.5} ${-5} ${(1 + 2) * 3} ${10 - 3} ${2e2} ${'a' < 'b'} ${'b' > 'a'} ${'a' == 'a'} ${'a' == 'b'} ${1 in 'hello'} ${[1, 2, 3]}\"\n"
		mustCreateWorkflow(t, client, "exec-fmt-ops", source)
		rec := runAndPoll(t, em, "exec-fmt-ops", "")
		if rec["state"] != "SUCCEEDED" {
			t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
		}
		want := "2.5 -5 9 7 200 true true true false false [1, 2, 3]"
		if s := resultString(t, rec); s != want {
			t.Errorf("result = %q, want %q", s, want)
		}
	})

	t.Run("typed list literal", func(t *testing.T) {
		mustCreateWorkflow(t, client, "exec-fmt-list", "main:\n  steps:\n    - return: \"${[10, 20, 30]}\"\n")
		rec := runAndPoll(t, em, "exec-fmt-list", "")
		if rec["state"] != "SUCCEEDED" {
			t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
		}
		if r := resultJSON(t, rec); r != "[10,20,30]" {
			t.Errorf("result = %q, want %q", r, "[10,20,30]")
		}
	})

	t.Run("sorted map values", func(t *testing.T) {
		source := "main:\n" +
			"  steps:\n" +
			"    - init:\n" +
			"        assign:\n" +
			"          - m:\n" +
			"              name: x\n" +
			"              a: b\n" +
			"              list: [10, 20, 30]\n" +
			"    - return: \"{${m}}\"\n"
		mustCreateWorkflow(t, client, "exec-fmt-map", source)
		rec := runAndPoll(t, em, "exec-fmt-map", "")
		if rec["state"] != "SUCCEEDED" {
			t.Fatalf("state = %v, want SUCCEEDED: %v", rec["state"], rec)
		}
		if s := resultString(t, rec); s != "{{a: b, list: [10, 20, 30], name: x}}" {
			t.Errorf("result = %q, want %q", s, "{{a: b, list: [10, 20, 30], name: x}}")
		}
	})
}

func TestWorkflowsExecutionExprErrors(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	cases := []struct {
		id   string
		src  string
		want string
	}{
		{"divzero", "main:\n  steps:\n    - return: \"${1 / 0}\"\n", "division by zero"},
		{"modzero", "main:\n  steps:\n    - return: \"${1 % 0}\"\n", "modulo by zero"},
		{"modnonwhole", "main:\n  steps:\n    - return: \"${2.5 % 2}\"\n", "modulo operands must be whole numbers"},
		{"compare", "main:\n  steps:\n    - return: \"${5 < 'x'}\"\n", "cannot compare number and string"},
		{"unary-neg", "main:\n  steps:\n    - return: \"${-'x'}\"\n", "invalid operand for unary -: string"},
		{"indexoob", "main:\n  steps:\n    - return: \"${[1, 2, 3][9]}\"\n", "list index out of bounds"},
		{"scalar-access", "main:\n  steps:\n    - return: \"${'hello'.a}\"\n", "cannot access field a on string"},
		{"unknownfn", "main:\n  steps:\n    - return: \"${foo(1)}\"\n", "unknown function: foo"},
		{"rangeargs", "main:\n  steps:\n    - return: \"${range('a', 5)}\"\n", "range() arguments must be numbers"},
		{"badparen", "main:\n  steps:\n    - return: \"${(1 + 2}\"\n", "missing )"},
		{"missingmapfield", "main:\n  steps:\n    - init:\n        assign:\n          - m:\n              a: b\n    - return: \"${m.zzz}\"\n", "no such field: zzz"},
		{"mapbadkey", "main:\n  steps:\n    - return: \"${{a: 1}[1]}\"\n", "map key must be a string"},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			mustCreateWorkflow(t, client, "exec-err-"+tc.id, tc.src)
			rec := runAndPoll(t, em, "exec-err-"+tc.id, "")
			assertFailedContains(t, rec, tc.want)
		})
	}
}

func TestWorkflowsExecutionConstructErrors(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	cases := []struct {
		id   string
		src  string
		want string
	}{
		{"twokeys", "main:\n  steps:\n    - just-a-scalar\n", "step must be a one-key mapping"},
		{"unsupported", "main:\n  steps:\n    - parallel: foo\n", "unsupported construct: parallel"},
		{"forat", "main:\n  steps:\n    - loop:\n        for:\n          value: i\n          at: 1\n", "unsupported construct: for with at"},
		{"forwhile", "main:\n  steps:\n    - loop:\n        for:\n          value: i\n          while: true\n", "unsupported construct: for with while"},
		{"forvaluename", "main:\n  steps:\n    - loop:\n        for:\n          in: [1]\n          steps:\n            - x:\n                assign:\n                  - total: 1\n", "for requires a value name"},
		{"forin", "main:\n  steps:\n    - loop:\n        for:\n          value: i\n          steps:\n            - x:\n                assign:\n                  - total: 1\n", "for requires an in expression"},
		{"forbodynotmap", "main:\n  steps:\n    - loop:\n        for: 42\n", "for must be a mapping"},
		{"forstepsnotlist", "main:\n  steps:\n    - loop:\n        for:\n          value: i\n          in: [1]\n          steps:\n            foo: bar\n", "steps must be a list"},
		{"assignnotlist", "main:\n  steps:\n    - init:\n        assign: not-a-list\n", "assign must be a list"},
		{"assignedupentry", "main:\n  steps:\n    - init:\n        assign:\n          - {x: 1, y: 2}\n", "assign entry must be a one-key mapping"},
		{"assignundef", "main:\n  steps:\n    - init:\n        assign:\n          - x: \"${zzz}\"\n", "assign x: undefined variable: zzz"},
		{"switchnotlist", "main:\n  steps:\n    - pick:\n        switch: {}\n", "switch must be a list"},
		{"switchnonmap", "main:\n  steps:\n    - pick:\n        switch:\n          - not-a-map\n", "switch condition must be a mapping"},
		{"switchnocond", "main:\n  steps:\n    - pick:\n        switch:\n          - return: one\n", "switch condition missing"},
		{"callnotname", "main:\n  steps:\n    - fetch:\n        call: 42\n", "call must name a connector"},
		{"callnoargs", "main:\n  steps:\n    - fetch:\n        call: http.get\n", "call http.get requires args"},
		{"calltooneof", "main:\n  steps:\n    - fetch:\n        call: http.fake\n", "unsupported construct: call to http.fake"},
		{"callargnotmap", "main:\n  steps:\n    - fetch:\n        call: http.get\n        args:\n          - one\n          - two\n", "call http.get args must be a mapping"},
		{"callmissingurl", "main:\n  steps:\n    - fetch:\n        call: http.get\n        args: {}\n", "call http.get: missing url"},
		{"callbadurltype", "main:\n  steps:\n    - fetch:\n        call: http.get\n        args:\n          url: 42\n", "call http.get: url must be a string"},
		{"callmissingmethod", "main:\n  steps:\n    - fetch:\n        call: http.call\n        args:\n          url: \"http://127.0.0.1:1/x\"\n", "call http.call: missing method"},
		{"callheaderinstring", "main:\n  steps:\n    - fetch:\n        call: http.get\n        args:\n          url: \"http://127.0.0.1:1/x\"\n          headers:\n            X-Bad: 42\n", "header X-Bad must be a string"},
		{"callquerystring", "main:\n  steps:\n    - fetch:\n        call: http.get\n        args:\n          url: \"http://127.0.0.1:1/x\"\n          query:\n            q: 42\n", "query q must be a string"},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			mustCreateWorkflow(t, client, "exec-c-"+tc.id, tc.src)
			rec := runAndPoll(t, em, "exec-c-"+tc.id, "")
			assertFailedContains(t, rec, tc.want)
		})
	}
}
