package gcplocaltest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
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

var durationPattern = regexp.MustCompile(`^\d+(\.\d{3})?s$`)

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

// ---- Executions surface ----
//
// The executions REST client is not available in the pinned workflows
// module (executions/apiv1 ships gRPC only; executions/apiv1beta ships
// REST but under /v1beta paths the emulator does not serve), so these
// tests drive the executions surface over raw HTTP the same way
// TestWorkflowsListPaginationWire does, and keep the executionspb shapes
// as JSON maps. The workflow creation itself stays on the real workflows
// REST client.

func executionsBaseURL(em *testutil.Emulator, wfID string) string {
	return "http://" + em.Host + "/v1/" + workflowsParent + "/workflows/" + wfID + "/executions"
}

func executionIDFromName(name string) string {
	segs := strings.Split(name, "/")
	return segs[len(segs)-1]
}

// executionGet performs one GET on the executions surface and returns the
// status and the decoded record without failing the test on non-200.
func executionGet(t *testing.T, em *testutil.Emulator, wfID, exeID string) (int, map[string]any) {
	t.Helper()
	resp, body := doJSON(t, http.MethodGet, executionsBaseURL(em, wfID)+"/"+exeID, nil)
	out := map[string]any{}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode execution response: %v (%s)", err, body)
		}
	}
	return resp.StatusCode, out
}

func waitForExecution(t *testing.T, em *testutil.Emulator, wfID, exeID string, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		code, rec := executionGet(t, em, wfID, exeID)
		if code == http.StatusOK {
			if state, _ := rec["state"].(string); state != "ACTIVE" {
				return rec
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution %s did not reach a terminal state in %s (last status %d: %v)", exeID, timeout, code, rec)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// createExecution POSTs the executions surface and returns the decoded
// record, which is ACTIVE at the moment of the response.
func createExecution(t *testing.T, em *testutil.Emulator, wfID, argument string) map[string]any {
	t.Helper()
	resp, body := doJSON(t, http.MethodPost, executionsBaseURL(em, wfID), map[string]any{"argument": argument})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create execution: %d %s", resp.StatusCode, body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode create response: %v (%s)", err, body)
	}
	return out
}

// executionPayload extracts the decoded JSON payload of a terminal record.
func executionPayload(t *testing.T, rec map[string]any) map[string]any {
	t.Helper()
	errObj, _ := rec["error"].(map[string]any)
	if errObj == nil {
		t.Fatalf("record has no error object: %v", rec)
	}
	payload, _ := errObj["payload"].(string)
	if payload == "" {
		t.Fatalf("error object has no payload: %v", errObj)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(payload), &out); err != nil {
		t.Fatalf("payload is not JSON: %v (%s)", err, payload)
	}
	return out
}

func hasTag(payload map[string]any, want string) bool {
	list, _ := payload["tags"].([]any)
	for _, tag := range list {
		if s, _ := tag.(string); s == want {
			return true
		}
	}
	return false
}

func TestWorkflowsExecutionsRunToSucceeded(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	backendBody := map[string]any{"message": "hello from backend", "n": 42}
	var mu sync.Mutex
	hits := 0
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(backendBody)
	}))
	t.Cleanup(backend.Close)

	source := "main:\n  steps:\n    - fetch:\n        call: http.get\n        args:\n          url: '${main.params.url}'\n        result: resp\n    - done:\n        return: '${resp.body}'\n"
	mustCreateWorkflow(t, client, "exec-ok", source)

	created := createExecution(t, em, "exec-ok", `{"url":"`+backend.URL+`/data"}`)
	if created["state"] != "ACTIVE" {
		t.Fatalf("create state = %v, want ACTIVE", created["state"])
	}
	name, _ := created["name"].(string)
	if name == "" {
		t.Fatal("create response has no name")
	}

	rec := waitForExecution(t, em, "exec-ok", executionIDFromName(name), 10*time.Second)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("final state = %v, want SUCCEEDED (%v)", rec["state"], rec)
	}
	if rec["endTime"] == nil || rec["duration"] == "" {
		t.Errorf("missing endTime/duration: %v", rec)
	}
	dur, _ := rec["duration"].(string)
	if !durationPattern.MatchString(dur) {
		t.Errorf("duration %q not in protojson google-duration form", dur)
	}
	if strings.Contains(dur, "ms") || strings.Contains(dur, "m0s") {
		t.Errorf("duration %q uses Go duration form", dur)
	}
	if rec["workflowRevisionId"] == "" {
		t.Errorf("missing workflowRevisionId: %v", rec)
	}
	rawResult, _ := rec["result"].(string)
	if rawResult == "" {
		t.Fatalf("missing result: %v", rec)
	}
	var gotBody map[string]any
	if err := json.Unmarshal([]byte(rawResult), &gotBody); err != nil {
		t.Fatalf("result is not JSON: %v (%s)", err, rawResult)
	}
	if gotBody["message"] != "hello from backend" {
		t.Errorf("result.message = %v, want %q", gotBody["message"], "hello from backend")
	}
	if gotBody["n"] != float64(42) {
		t.Errorf("result.n = %v, want 42", gotBody["n"])
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 1 {
		t.Errorf("backend hits = %d, want 1", hits)
	}
}

func TestWorkflowsExecutionsFailedAndHttpPayloads(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  steps:\n    - fetch:\n        call: http.get\n        args:\n          url: '${main.params.url}'\n"
	mustCreateWorkflow(t, client, "exec-fail", source)

	created := createExecution(t, em, "exec-fail", `{"url":"http://127.0.0.1:1/"}`)
	rec := waitForExecution(t, em, "exec-fail", executionIDFromName(created["name"].(string)), 10*time.Second)
	if rec["state"] != "FAILED" {
		t.Fatalf("closed-port run state = %v, want FAILED (%v)", rec["state"], rec)
	}
	payload := executionPayload(t, rec)
	if !hasTag(payload, "ExecutionError") {
		t.Errorf("closed-port payload missing ExecutionError tag: %v", payload)
	}
	if msg, _ := payload["message"].(string); msg == "" {
		t.Errorf("closed-port payload missing message: %v", payload)
	}

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"nope"}`))
	}))
	t.Cleanup(backend.Close)
	mustCreateWorkflow(t, client, "exec-404", source)

	created = createExecution(t, em, "exec-404", `{"url":"`+backend.URL+`/data"}`)
	rec = waitForExecution(t, em, "exec-404", executionIDFromName(created["name"].(string)), 10*time.Second)
	if rec["state"] != "FAILED" {
		t.Fatalf("non-2xx run state = %v, want FAILED (%v)", rec["state"], rec)
	}
	payload = executionPayload(t, rec)
	if !hasTag(payload, "HttpError") {
		t.Errorf("non-2xx payload missing HttpError tag: %v", payload)
	}
	if code, _ := payload["code"].(float64); code != 404 {
		t.Errorf("non-2xx payload code = %v, want 404", payload["code"])
	}
	if msg, _ := payload["message"].(string); !strings.Contains(msg, "non-2xx") {
		t.Errorf("non-2xx message = %q, want it to mention non-2xx", msg)
	}
}

func TestWorkflowsExecutionsCancel(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  steps:\n    - fetch:\n        call: http.get\n        args:\n          url: '${main.params.url}'\n"
	mustCreateWorkflow(t, client, "exec-cancel", source)

	// The handler blocks until the test releases it, so the runner stays
	// blocked in the http.get while the cancel lands.
	release := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	// Release the handler in cleanup so a failed assertion still lets the
	// backend close without hanging on a blocked handler.
	t.Cleanup(func() {
		close(release)
		backend.Close()
	})

	created := createExecution(t, em, "exec-cancel", `{"url":"`+backend.URL+`/slow"}`)
	exeID := executionIDFromName(created["name"].(string))

	resp, body := doJSON(t, http.MethodPost, executionsBaseURL(em, "exec-cancel")+"/"+exeID+":cancel", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel = %d %s", resp.StatusCode, body)
	}
	var rec map[string]any
	if err := json.Unmarshal(body, &rec); err != nil {
		t.Fatalf("decode cancel response: %v (%s)", err, body)
	}
	if rec["state"] != "CANCELLED" {
		t.Fatalf("cancelled record state = %v, want CANCELLED", rec["state"])
	}
	payload := executionPayload(t, rec)
	if !hasTag(payload, "Cancelled") {
		t.Errorf("cancelled payload missing Cancelled tag: %v", payload)
	}
	// The runner's later terminal write must no-op; the record stays CANCELLED.
	rec2 := waitForExecution(t, em, "exec-cancel", exeID, 10*time.Second)
	if rec2["state"] != "CANCELLED" {
		t.Errorf("polled state = %v, want CANCELLED", rec2["state"])
	}
}

func TestWorkflowsExecutionsTerminalCancel(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	mustCreateWorkflow(t, client, "exec-done", "main:\n  steps:\n    - done:\n        return: \"'ok'\"\n")
	created := createExecution(t, em, "exec-done", `{}`)
	exeID := executionIDFromName(created["name"].(string))

	rec := waitForExecution(t, em, "exec-done", exeID, 10*time.Second)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v, want SUCCEEDED (%v)", rec["state"], rec)
	}
	resultBefore, _ := rec["result"].(string)

	resp, body := doJSON(t, http.MethodPost, executionsBaseURL(em, "exec-done")+"/"+exeID+":cancel", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel terminal = %d %s", resp.StatusCode, body)
	}
	var rec2 map[string]any
	if err := json.Unmarshal(body, &rec2); err != nil {
		t.Fatalf("decode cancel response: %v (%s)", err, body)
	}
	if rec2["state"] != "SUCCEEDED" {
		t.Errorf("terminal cancel changed state to %v, want SUCCEEDED", rec2["state"])
	}
	if rec2["result"] != resultBefore {
		t.Errorf("terminal cancel changed result to %v, want %v", rec2["result"], resultBefore)
	}
}

func TestWorkflowsExecutionsUnsupportedConstruct(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  steps:\n    - step:\n        parallel:\n          steps: []\n"
	mustCreateWorkflow(t, client, "exec-parallel", source)
	created := createExecution(t, em, "exec-parallel", `{}`)
	rec := waitForExecution(t, em, "exec-parallel", executionIDFromName(created["name"].(string)), 10*time.Second)
	if rec["state"] != "FAILED" {
		t.Fatalf("parallel run state = %v, want FAILED (%v)", rec["state"], rec)
	}
	payload := executionPayload(t, rec)
	if !hasTag(payload, "ExecutionError") {
		t.Errorf("parallel payload missing ExecutionError tag: %v", payload)
	}
	if msg, _ := payload["message"].(string); !strings.Contains(msg, "parallel") {
		t.Errorf("parallel message = %q, want it to name the construct", msg)
	}
}

func TestWorkflowsExecutionsArgumentValidation(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)
	mustCreateWorkflow(t, client, "exec-args", "main:\n  steps:\n    - done:\n        return: \"'ok'\"\n")

	cases := []struct {
		name string
		arg  string
	}{
		{"invalid JSON", "not json"},
		{"empty", ""},
		{"over 32KB", strings.Repeat("a", 33000)},
		{"over 32KB valid JSON", `{"big":"` + strings.Repeat("a", 33000) + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := doJSON(t, http.MethodPost, executionsBaseURL(em, "exec-args"), map[string]any{"argument": tc.arg})
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("create = %d %s, want 400", resp.StatusCode, body)
			}
		})
	}
}

func TestWorkflowsExecutions404AndCascade(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)
	ctx := context.Background()

	mustCreateWorkflow(t, client, "exec-404", "main:\n  steps:\n    - done:\n        return: \"'ok'\"\n")

	resp, body := doJSON(t, http.MethodPost, executionsBaseURL(em, "exec-ghost"), map[string]any{"argument": `{}`})
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("create on unknown workflow = %d %s, want 404", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-ghost"), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("list on unknown workflow = %d %s, want 404", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-404")+"/no-such-execution", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("get unknown execution = %d %s, want 404", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodPost, executionsBaseURL(em, "exec-404")+"/no-such-execution:cancel", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("cancel unknown execution = %d %s, want 404", resp.StatusCode, body)
	}

	created := createExecution(t, em, "exec-404", `{}`)
	exeID := executionIDFromName(created["name"].(string))
	waitForExecution(t, em, "exec-404", exeID, 10*time.Second)
	del, err := client.DeleteWorkflow(ctx, &workflowspb.DeleteWorkflowRequest{Name: workflowsParent + "/workflows/exec-404"})
	if err != nil {
		t.Fatalf("delete workflow: %v", err)
	}
	if err := del.Wait(ctx); err != nil {
		t.Fatalf("delete wait: %v", err)
	}

	resp, body = doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-404")+"/"+exeID, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("get execution after workflow delete = %d %s, want 404", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-404"), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("list executions after workflow delete = %d %s, want 404", resp.StatusCode, body)
	}
}

func TestWorkflowsExecutionsViews(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	mustCreateWorkflow(t, client, "exec-views", "main:\n  steps:\n    - done:\n        return: '${main.params.topic}'\n")
	created := createExecution(t, em, "exec-views", `{"topic":"hello"}`)
	exeID := executionIDFromName(created["name"].(string))

	rec := waitForExecution(t, em, "exec-views", exeID, 10*time.Second)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v, want SUCCEEDED (%v)", rec["state"], rec)
	}

	// FULL view (default): everything present including the input fields.
	_, full := executionGet(t, em, "exec-views", exeID)
	for _, field := range []string{"name", "state", "argument", "result", "createTime", "startTime", "endTime", "duration", "workflowRevisionId"} {
		if full[field] == nil || full[field] == "" {
			t.Errorf("FULL view missing %s: %v", field, full)
		}
	}
	if full["argument"] != `{"topic":"hello"}` {
		t.Errorf("FULL view argument = %v, want %q", full["argument"], `{"topic":"hello"}`)
	}

	// BASIC view: only the status fields, never the argument or result.
	resp, body := doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-views")+"/"+exeID+"?view=BASIC", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("BASIC get = %d %s", resp.StatusCode, body)
	}
	var basic map[string]any
	if err := json.Unmarshal(body, &basic); err != nil {
		t.Fatalf("decode BASIC: %v (%s)", err, body)
	}
	for _, field := range []string{"name", "state", "startTime", "endTime", "duration", "workflowRevisionId"} {
		if basic[field] == nil || basic[field] == "" {
			t.Errorf("BASIC view missing %s: %v", field, basic)
		}
	}
	if _, present := basic["argument"]; present {
		t.Errorf("BASIC view leaked argument: %v", basic)
	}
	if _, present := basic["result"]; present {
		t.Errorf("BASIC view leaked result: %v", basic)
	}
	if basic["state"] != "SUCCEEDED" {
		t.Errorf("BASIC state = %v, want SUCCEEDED", basic["state"])
	}
}

func TestWorkflowsExecutionsListPagination(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	mustCreateWorkflow(t, client, "exec-pages", "main:\n  steps:\n    - done:\n        return: \"'ok'\"\n")

	names := []string{}
	for i := 0; i < 105; i++ {
		created := createExecution(t, em, "exec-pages", `{}`)
		name, _ := created["name"].(string)
		names = append(names, name)
	}

	// BASIC view: no cap at 105 (cap is 1000), newest startTime first.
	resp, body := doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-pages")+"?pageSize=1000", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list BASIC = %d %s", resp.StatusCode, body)
	}
	items := decodeList(t, body, "executions")
	if len(items) != 105 {
		t.Fatalf("BASIC list returned %d items, want 105", len(items))
	}
	if items[0]["name"] != names[len(names)-1] {
		t.Errorf("first item = %v, want the newest execution %v", items[0]["name"], names[len(names)-1])
	}
	if decodeString(t, body, "nextPageToken") != "" {
		t.Errorf("BASIC last page carries nextPageToken: %s", body)
	}

	// FULL view: capped at 100; the remainder rides the nextPageToken.
	resp, body = doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-pages")+"?pageSize=1000&view=FULL", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list FULL = %d %s", resp.StatusCode, body)
	}
	items = decodeList(t, body, "executions")
	if len(items) != 100 {
		t.Fatalf("FULL list returned %d items, want 100 (cap)", len(items))
	}
	tok := decodeString(t, body, "nextPageToken")
	if tok == "" {
		t.Fatalf("FULL page has no nextPageToken: %s", body)
	}
	resp, body = doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-pages")+"?pageSize=1000&view=FULL&pageToken="+tok, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list FULL page 2 = %d %s", resp.StatusCode, body)
	}
	items = decodeList(t, body, "executions")
	if len(items) != 5 {
		t.Fatalf("FULL page 2 returned %d items, want 5", len(items))
	}
	if decodeString(t, body, "nextPageToken") != "" {
		t.Errorf("FULL page 2 carries nextPageToken: %s", body)
	}
}

// ---- Interpreter branches ----
//
// These scenarios drive additional interpreter, call and pagination
// branches through the emulator. The existing scenario tests are
// unchanged; these append only.

func TestWorkflowsExecutionsSwitchArms(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  steps:\n    - choose:\n        switch:\n          - condition: '${main.params.flag}'\n            return: '${main.params.name}'\n          - condition: true\n            return: \"'fallback'\"\n"
	mustCreateWorkflow(t, client, "exec-switch", source)

	for _, tc := range []struct {
		name     string
		argument string
		want     string
	}{
		{"true arm", `{"flag":true,"name":"alice"}`, "alice"},
		{"false arm", `{"flag":false,"name":"alice"}`, "fallback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			created := createExecution(t, em, "exec-switch", tc.argument)
			rec := waitForExecution(t, em, "exec-switch", executionIDFromName(created["name"].(string)), 10*time.Second)
			if rec["state"] != "SUCCEEDED" {
				t.Fatalf("state = %v, want SUCCEEDED (%v)", rec["state"], rec)
			}
			raw, _ := rec["result"].(string)
			var got string
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatalf("result is not a string: %v (%s)", err, raw)
			}
			if got != tc.want {
				t.Errorf("result = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWorkflowsExecutionsForLoop(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  steps:\n    - init:\n        assign:\n          - count: 0\n    - loop:\n        for:\n          value: item\n          in: '${main.params.items}'\n          steps:\n            - step:\n                assign:\n                  - count: '${count + 1}'\n    - done:\n        return: '${count}'\n"
	mustCreateWorkflow(t, client, "exec-for", source)

	created := createExecution(t, em, "exec-for", `{"items":["a","b","c"]}`)
	rec := waitForExecution(t, em, "exec-for", executionIDFromName(created["name"].(string)), 10*time.Second)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("list-for state = %v (%v)", rec["state"], rec)
	}
	var got float64
	if err := json.Unmarshal([]byte(rec["result"].(string)), &got); err != nil {
		t.Fatalf("result is not a number: %v", err)
	}
	if got != 3 {
		t.Errorf("list-for result = %v, want 3", got)
	}

	rangeSource := "main:\n  steps:\n    - init:\n        assign:\n          - total: 0\n    - loop:\n        for:\n          value: i\n          in: 'range(0, 10)'\n          steps:\n            - step:\n                assign:\n                  - total: '${total + i}'\n    - done:\n        return: '${total}'\n"
	mustCreateWorkflow(t, client, "exec-range", rangeSource)

	created = createExecution(t, em, "exec-range", `{}`)
	rec = waitForExecution(t, em, "exec-range", executionIDFromName(created["name"].(string)), 10*time.Second)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("range-for state = %v (%v)", rec["state"], rec)
	}
	if err := json.Unmarshal([]byte(rec["result"].(string)), &got); err != nil {
		t.Fatalf("result is not a number: %v", err)
	}
	if got != 45 {
		t.Errorf("range-for result = %v, want 45", got)
	}
}

func TestWorkflowsExecutionsAssignChain(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  steps:\n    - init:\n        assign:\n          - base: '${main.params.base}'\n          - doubled: '${base * 2}'\n          - tripled: '${doubled * 1.5}'\n    - done:\n        return: '${tripled}'\n"
	mustCreateWorkflow(t, client, "exec-assign", source)

	created := createExecution(t, em, "exec-assign", `{"base":21}`)
	rec := waitForExecution(t, em, "exec-assign", executionIDFromName(created["name"].(string)), 10*time.Second)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v (%v)", rec["state"], rec)
	}
	var got float64
	if err := json.Unmarshal([]byte(rec["result"].(string)), &got); err != nil {
		t.Fatalf("result is not a number: %v", err)
	}
	if got != 63 {
		t.Errorf("result = %v, want 63", got)
	}
}

func TestWorkflowsExecutionsPostWithHeadersQueryBody(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	type record struct {
		method string
		tag    string
		q      string
		body   string
	}
	var mu sync.Mutex
	seen := record{}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen.method = r.Method
		seen.tag = r.Header.Get("X-Tag")
		seen.q = r.URL.Query().Get("q")
		b, _ := io.ReadAll(r.Body)
		seen.body = string(b)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"echoed":"yes"}`))
	}))
	t.Cleanup(backend.Close)

	source := "main:\n  steps:\n    - send:\n        call: http.post\n        args:\n          url: '${main.params.url}'\n          headers:\n            x-tag: '${main.params.tag}'\n          query:\n            q: '${main.params.q}'\n          body: '${main.params.payload}'\n        result: resp\n    - done:\n        return: '${resp.body}'\n"
	mustCreateWorkflow(t, client, "exec-post", source)

	created := createExecution(t, em, "exec-post", `{"url":"`+backend.URL+`/submit","tag":"t-1","q":"abc","payload":"hello-body"}`)
	rec := waitForExecution(t, em, "exec-post", executionIDFromName(created["name"].(string)), 10*time.Second)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v (%v)", rec["state"], rec)
	}
	mu.Lock()
	defer mu.Unlock()
	if seen.method != http.MethodPost {
		t.Errorf("method = %q, want POST", seen.method)
	}
	if seen.tag != "t-1" {
		t.Errorf("x-tag = %q, want t-1", seen.tag)
	}
	if seen.q != "abc" {
		t.Errorf("query q = %q, want abc", seen.q)
	}
	if seen.body != "hello-body" {
		t.Errorf("body = %q, want hello-body", seen.body)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(rec["result"].(string)), &got); err != nil {
		t.Fatalf("result is not JSON: %v", err)
	}
	if got["echoed"] != "yes" {
		t.Errorf("result = %v, want echoed=yes", got)
	}
}

func TestWorkflowsExecutionsHTTPCallWithMethod(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	var mu sync.Mutex
	seenMethod := ""
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenMethod = r.Method
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(backend.Close)

	source := "main:\n  steps:\n    - callit:\n        call: http.call\n        args:\n          url: '${main.params.url}'\n          method: '${main.params.method}'\n          headers:\n            accept: text/html\n        result: resp\n    - done:\n        return: '${resp.body}'\n"
	mustCreateWorkflow(t, client, "exec-call", source)

	created := createExecution(t, em, "exec-call", `{"url":"`+backend.URL+`/resource","method":"PUT"}`)
	rec := waitForExecution(t, em, "exec-call", executionIDFromName(created["name"].(string)), 10*time.Second)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v (%v)", rec["state"], rec)
	}
	mu.Lock()
	defer mu.Unlock()
	if seenMethod != http.MethodPut {
		t.Errorf("method = %q, want PUT", seenMethod)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(rec["result"].(string)), &got); err != nil {
		t.Fatalf("result is not JSON: %v", err)
	}
	if got["ok"] != true {
		t.Errorf("result = %v, want ok=true", got)
	}
}

func TestWorkflowsExecutionsExpressionError(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  steps:\n    - init:\n        assign:\n          - ok: 42\n    - boom:\n        assign:\n          - broken: '${1 / 0}'\n    - done:\n        return: \"'ok'\"\n"
	mustCreateWorkflow(t, client, "exec-expr", source)
	created := createExecution(t, em, "exec-expr", `{}`)
	rec := waitForExecution(t, em, "exec-expr", executionIDFromName(created["name"].(string)), 10*time.Second)
	if rec["state"] != "FAILED" {
		t.Fatalf("state = %v, want FAILED (%v)", rec["state"], rec)
	}
	payload := executionPayload(t, rec)
	if msg, _ := payload["message"].(string); !strings.Contains(msg, "division by zero") {
		t.Errorf("message = %q, want it to mention division by zero", msg)
	}
}

func TestWorkflowsExecutionsCallTimeout(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	// The handler blocks without returning; the interpreter's per-call
	// timeout aborts it, which is the only deterministic slow path.
	release := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	t.Cleanup(func() {
		close(release)
		backend.Close()
	})

	source := "main:\n  steps:\n    - fetch:\n        call: http.get\n        args:\n          url: '${main.params.url}'\n"
	mustCreateWorkflow(t, client, "exec-timeout", source)

	created := createExecution(t, em, "exec-timeout", `{"url":"`+backend.URL+`/slow"}`)
	rec := waitForExecution(t, em, "exec-timeout", executionIDFromName(created["name"].(string)), 15*time.Second)
	if rec["state"] != "FAILED" {
		t.Fatalf("state = %v, want FAILED (%v)", rec["state"], rec)
	}
	payload := executionPayload(t, rec)
	if msg, _ := payload["message"].(string); !strings.Contains(msg, "timed out") {
		t.Errorf("message = %q, want it to mention the timeout", msg)
	}
}

func TestWorkflowsExecutionsArgEdgeCases(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	mustCreateWorkflow(t, client, "exec-unicode", "main:\n  steps:\n    - done:\n        return: '${main.params.name}'\n")

	// Nested JSON + unicode argument, echoed back through the run.
	created := createExecution(t, em, "exec-unicode", `{"name":"héllo wörld","tags":["a","b"],"score":4.5}`)
	exeID := executionIDFromName(created["name"].(string))
	rec := waitForExecution(t, em, "exec-unicode", exeID, 10*time.Second)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("nested-JSON run state = %v (%v)", rec["state"], rec)
	}
	var got string
	if err := json.Unmarshal([]byte(rec["result"].(string)), &got); err != nil {
		t.Fatalf("result is not a string: %v", err)
	}
	if got != "héllo wörld" {
		t.Errorf("result = %q, want héllo wörld", got)
	}

	// BASIC view of the same record must not leak the argument.
	_, basic := executionGet(t, em, "exec-unicode", exeID)
	_ = basic
	resp, body := doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-unicode")+"/"+exeID+"?view=BASIC", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("BASIC get = %d %s", resp.StatusCode, body)
	}
	var basicRec map[string]any
	if err := json.Unmarshal(body, &basicRec); err != nil {
		t.Fatalf("decode BASIC: %v", err)
	}
	if _, present := basicRec["argument"]; present {
		t.Errorf("BASIC view leaked argument: %v", basicRec)
	}

	// Empty argument: 400 with a JSON error body that names the argument.
	resp, body = doJSON(t, http.MethodPost, executionsBaseURL(em, "exec-unicode"), map[string]any{"argument": ""})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty argument = %d, want 400", resp.StatusCode)
	}
	var errOut map[string]any
	if err := json.Unmarshal(body, &errOut); err != nil {
		t.Fatalf("decode error body: %v (%s)", err, body)
	}
	errObj, _ := errOut["error"].(map[string]any)
	if errObj == nil {
		t.Fatalf("400 body has no error object: %v", errOut)
	}
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "argument") {
		t.Errorf("400 message = %q, want it to name the argument", msg)
	}
}

func TestWorkflowsExecutionsZeroExecutions(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	mustCreateWorkflow(t, client, "exec-empty", "main:\n  steps:\n    - done:\n        return: \"'ok'\"\n")
	resp, body := doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-empty"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list empty = %d %s", resp.StatusCode, body)
	}
	var list map[string]any
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode empty list: %v (%s)", err, body)
	}
	items, _ := list["executions"].([]any)
	if len(items) != 0 {
		t.Errorf("empty workflow list = %v items, want 0", len(items))
	}
}

func TestWorkflowsExecutionsFullViewList(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	mustCreateWorkflow(t, client, "exec-full", "main:\n  steps:\n    - done:\n        return: '${main.params.topic}'\n")
	created := createExecution(t, em, "exec-full", `{"topic":"full-body"}`)
	exeID := executionIDFromName(created["name"].(string))
	waitForExecution(t, em, "exec-full", exeID, 10*time.Second)

	resp, body := doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-full")+"?view=FULL", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("FULL list = %d %s", resp.StatusCode, body)
	}
	items := decodeList(t, body, "executions")
	if len(items) != 1 {
		t.Fatalf("FULL list returned %d items, want 1", len(items))
	}
	item := items[0]
	if item["state"] != "SUCCEEDED" {
		t.Errorf("FULL list state = %v, want SUCCEEDED", item["state"])
	}
	if item["argument"] != `{"topic":"full-body"}` {
		t.Errorf("FULL list argument = %v, want echoed argument", item["argument"])
	}
	if result, _ := item["result"].(string); result == "" {
		t.Errorf("FULL list item has no result: %v", item)
	}
	for _, field := range []string{"name", "createTime", "startTime", "endTime", "duration", "workflowRevisionId"} {
		if item[field] == nil || item[field] == "" {
			t.Errorf("FULL list item missing %s: %v", field, item)
		}
	}
}

func TestWorkflowsExecutionsBASICPagination(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	mustCreateWorkflow(t, client, "exec-bpages", "main:\n  steps:\n    - done:\n        return: \"'ok'\"\n")
	names := []string{}
	for i := 0; i < 3; i++ {
		created := createExecution(t, em, "exec-bpages", `{}`)
		names = append(names, created["name"].(string))
	}

	resp, body := doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-bpages")+"?pageSize=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("BASIC page 1 = %d %s", resp.StatusCode, body)
	}
	items := decodeList(t, body, "executions")
	if len(items) != 2 {
		t.Fatalf("BASIC page 1 returned %d items, want 2", len(items))
	}
	tok := decodeString(t, body, "nextPageToken")
	if tok == "" {
		t.Fatalf("BASIC page 1 has no nextPageToken: %s", body)
	}
	resp, body = doJSON(t, http.MethodGet, executionsBaseURL(em, "exec-bpages")+"?pageSize=2&pageToken="+tok, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("BASIC page 2 = %d %s", resp.StatusCode, body)
	}
	items = decodeList(t, body, "executions")
	if len(items) != 1 {
		t.Fatalf("BASIC page 2 returned %d items, want 1: %s", len(items), body)
	}
	if decodeString(t, body, "nextPageToken") != "" {
		t.Errorf("BASIC page 2 carries nextPageToken: %s", body)
	}
	// Newest first: page 2 carries the oldest execution, which was the
	// first one created.
	if items[0]["name"] != names[0] {
		t.Errorf("newest-first order broken: page 2 first item = %v, want %v", items[0]["name"], names[0])
	}
}

func TestWorkflowsExecutionsParamsBinding(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  params: [args]\n  steps:\n    - done:\n        return: 'Hello, ${args.firstName} ${args.lastName}!'\n"
	mustCreateWorkflow(t, client, "exec-params-args", source)

	created := createExecution(t, em, "exec-params-args", `{"firstName":"Workflows","lastName":"User"}`)
	rec := waitForExecution(t, em, "exec-params-args", executionIDFromName(created["name"].(string)), 10*time.Second)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v, want SUCCEEDED (%v)", rec["state"], rec)
	}
	var got string
	if err := json.Unmarshal([]byte(rec["result"].(string)), &got); err != nil {
		t.Fatalf("result is not a string: %v (%s)", err, rec["result"])
	}
	if got != "Hello, Workflows User!" {
		t.Errorf("result = %q, want %q", got, "Hello, Workflows User!")
	}
}

func TestWorkflowsExecutionsParamsBindingHonoursDeclaredName(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  params: [person]\n  steps:\n    - done:\n        return: '${person.name}'\n"
	mustCreateWorkflow(t, client, "exec-params-person", source)

	created := createExecution(t, em, "exec-params-person", `{"name":"boss"}`)
	rec := waitForExecution(t, em, "exec-params-person", executionIDFromName(created["name"].(string)), 10*time.Second)
	if rec["state"] != "SUCCEEDED" {
		t.Fatalf("state = %v, want SUCCEEDED (%v)", rec["state"], rec)
	}
	var got string
	if err := json.Unmarshal([]byte(rec["result"].(string)), &got); err != nil {
		t.Fatalf("result is not a string: %v (%s)", err, rec["result"])
	}
	if got != "boss" {
		t.Errorf("result = %q, want %q", got, "boss")
	}
}

func TestWorkflowsExecutionsParamsListInvalid(t *testing.T) {
	em := testutil.Start(t)
	client := newWorkflowsClient(t, em)

	source := "main:\n  params: [a, b]\n  steps:\n    - done:\n        return: \"'ok'\"\n"
	mustCreateWorkflow(t, client, "exec-params-invalid", source)

	created := createExecution(t, em, "exec-params-invalid", `{"a":1,"b":2}`)
	rec := waitForExecution(t, em, "exec-params-invalid", executionIDFromName(created["name"].(string)), 10*time.Second)
	if rec["state"] != "FAILED" {
		t.Fatalf("state = %v, want FAILED (%v)", rec["state"], rec)
	}
	payload := executionPayload(t, rec)
	if !hasTag(payload, "ExecutionError") {
		t.Errorf("payload missing ExecutionError tag: %v", payload)
	}
	msg, _ := payload["message"].(string)
	if msg != "invalid workflow source: 'main.params' must name one parameter" {
		t.Errorf("message = %q, want %q", msg, "invalid workflow source: 'main.params' must name one parameter")
	}
}
