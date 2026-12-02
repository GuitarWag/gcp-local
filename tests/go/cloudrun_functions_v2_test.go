package gcplocaltest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	functions "cloud.google.com/go/functions/apiv2"
	functionspb "cloud.google.com/go/functions/apiv2/functionspb"
	longrunningpb "cloud.google.com/go/longrunning/autogen/longrunningpb"
	locationpb "google.golang.org/genproto/googleapis/cloud/location"

	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
	"github.com/googleapis/gax-go/v2/apierror"
)

const functionsLocation = "us-central1"

// newFunctionsClient opens the Functions v2 REST client against the emulator.
func newFunctionsClient(t *testing.T, em *testutil.Emulator) *functions.FunctionClient {
	t.Helper()
	client, err := functions.NewFunctionRESTClient(context.Background(),
		option.WithoutAuthentication(),
		option.WithEndpoint("http://"+em.Host),
	)
	if err != nil {
		t.Fatalf("functions client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func functionsParent() string {
	return fmt.Sprintf("projects/%s/locations/%s", project, functionsLocation)
}

func functionsName(id string) string {
	return functionsParent() + "/functions/" + id
}

// assertOpError checks that op.Wait returned an API error with the wanted gRPC code.
func assertOpError(t *testing.T, err error, wantCode codes.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("operation wait: nil error, want code %s", wantCode)
	}
	apiErr, ok := apierror.FromError(err)
	if !ok {
		t.Fatalf("operation wait error: %T %v, want apierror.APIError", err, err)
	}
	if code := apiErr.GRPCStatus().Code(); code != wantCode {
		t.Fatalf("operation error code: %s, want %s", code, wantCode)
	}
}

func TestFunctionsV2(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	client := newFunctionsClient(t, em)
	parent := functionsParent()
	id := "sdk-fn"
	name := functionsName(id)

	// create a function and poll the returned operation to done.
	op, err := client.CreateFunction(ctx, &functionspb.CreateFunctionRequest{
		Parent: parent,
		Function: &functionspb.Function{
			Name: name,
		},
	})
	if err != nil {
		t.Fatalf("CreateFunction: %v", err)
	}
	if !op.Done() {
		t.Fatalf("create operation not done: %s", op.Name())
	}
	created, err := op.Wait(ctx)
	if err != nil {
		t.Fatalf("create operation wait: %v", err)
	}
	if got := created.GetName(); got != name {
		t.Errorf("created function name: %s, want %s", got, name)
	}
	if got := created.GetState(); got != functionspb.Function_ACTIVE {
		t.Errorf("created function state: %v, want ACTIVE", got)
	}

	// get the function.
	got, err := client.GetFunction(ctx, &functionspb.GetFunctionRequest{Name: name})
	if err != nil {
		t.Fatalf("GetFunction: %v", err)
	}
	if got.GetName() != name {
		t.Errorf("get function name: %s, want %s", got.GetName(), name)
	}
	if got := got.GetState(); got != functionspb.Function_ACTIVE {
		t.Errorf("get function state: %v, want ACTIVE", got)
	}

	// patch the function and poll the operation.
	updateOp, err := client.UpdateFunction(ctx, &functionspb.UpdateFunctionRequest{
		Function: &functionspb.Function{
			Name:        name,
			Description: "patched description",
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"description"}},
	})
	if err != nil {
		t.Fatalf("UpdateFunction: %v", err)
	}
	if !updateOp.Done() {
		t.Fatalf("update operation not done: %s", updateOp.Name())
	}
	updated, err := updateOp.Wait(ctx)
	if err != nil {
		t.Fatalf("update operation wait: %v", err)
	}
	if updated.GetName() != name {
		t.Errorf("updated function name: %s, want %s", updated.GetName(), name)
	}
	if updated.GetDescription() != "patched description" {
		t.Errorf("updated function description: %s, want %s", updated.GetDescription(), "patched description")
	}
	if got := updated.GetState(); got != functionspb.Function_ACTIVE {
		t.Errorf("updated function state: %v, want ACTIVE", got)
	}

	// the patched contents must be visible on a later get.
	got, err = client.GetFunction(ctx, &functionspb.GetFunctionRequest{Name: name})
	if err != nil {
		t.Fatalf("GetFunction after patch: %v", err)
	}
	if got.GetDescription() != "patched description" {
		t.Errorf("get after patch description: %s, want %s", got.GetDescription(), "patched description")
	}

	// error cases: a second create of the same id fails with code 6.
	errOp, err := client.CreateFunction(ctx, &functionspb.CreateFunctionRequest{
		Parent: parent,
		Function: &functionspb.Function{
			Name: name,
		},
	})
	if err != nil {
		t.Fatalf("CreateFunction (duplicate): %v", err)
	}
	_, waitErr := errOp.Wait(ctx)
	assertOpError(t, waitErr, codes.AlreadyExists)

	// delete the function and poll the operation.
	deleteOp, err := client.DeleteFunction(ctx, &functionspb.DeleteFunctionRequest{Name: name})
	if err != nil {
		t.Fatalf("DeleteFunction: %v", err)
	}
	if err := deleteOp.Wait(ctx); err != nil {
		t.Fatalf("delete operation wait: %v", err)
	}

	// the function must be gone.
	if _, err := client.GetFunction(ctx, &functionspb.GetFunctionRequest{Name: name}); err == nil {
		t.Errorf("GetFunction after delete: nil error, want 404")
	}

	// list operations.
	iter := client.ListOperations(ctx, &longrunningpb.ListOperationsRequest{Name: parent})
	opNames := map[string]bool{}
	for {
		o, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			t.Fatalf("ListOperations: %v", err)
		}
		opNames[o.GetName()] = true
	}
	for _, want := range []string{op.Name(), updateOp.Name(), deleteOp.Name()} {
		if !opNames[want] {
			t.Errorf("ListOperations missing operation %s", want)
		}
	}

	// list locations.
	locationIter := client.ListLocations(ctx, &locationpb.ListLocationsRequest{
		Name: fmt.Sprintf("projects/%s", project),
	})
	locations := []*locationpb.Location{}
	for {
		l, err := locationIter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			t.Fatalf("ListLocations: %v", err)
		}
		locations = append(locations, l)
	}
	if len(locations) != 1 {
		t.Fatalf("ListLocations returned %d locations, want 1", len(locations))
	}
	if got := locations[0].GetLocationId(); got != functionsLocation {
		t.Errorf("location id: %s, want %s", got, functionsLocation)
	}

	// list runtimes.
	runtimes, err := client.ListRuntimes(ctx, &functionspb.ListRuntimesRequest{Parent: parent})
	if err != nil {
		t.Fatalf("ListRuntimes: %v", err)
	}
	sawRuntimes := map[string]bool{}
	for _, rt := range runtimes.GetRuntimes() {
		if rt.GetName() == "" {
			t.Errorf("runtime with empty name: %+v", rt)
			continue
		}
		sawRuntimes[rt.GetName()] = true
	}
	for _, want := range []string{"nodejs20", "python312", "go1.22", "java21"} {
		if !sawRuntimes[want] {
			t.Errorf("ListRuntimes missing %s", want)
		}
	}

	// generate an upload URL and PUT a zip archive to it.
	uploadResp, err := client.GenerateUploadUrl(ctx, &functionspb.GenerateUploadUrlRequest{
		Parent: parent,
	})
	if err != nil {
		t.Fatalf("GenerateUploadUrl: %v", err)
	}
	uploadURL := uploadResp.GetUploadUrl()
	if uploadURL == "" {
		t.Fatalf("GenerateUploadUrl: empty upload URL")
	}
	if !strings.Contains(uploadURL, "functions:upload") {
		t.Errorf("upload URL %s does not contain functions:upload", uploadURL)
	}
	archive := bytes.Repeat([]byte{0x50, 0x4b}, 64) // stand-in for a zip archive
	req, err := http.NewRequest(http.MethodPut, uploadURL, bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("upload request: %v", err)
	}
	req.Header.Set("Content-Type", "application/zip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("upload status: %d, want 200", resp.StatusCode)
	}

	// error cases: a delete of a missing function fails with code 5.
	missingName := functionsName("missing-fn")
	missingOp, err := client.DeleteFunction(ctx, &functionspb.DeleteFunctionRequest{Name: missingName})
	if err != nil {
		t.Fatalf("DeleteFunction (missing): %v", err)
	}
	missingErr := missingOp.Wait(ctx)
	assertOpError(t, missingErr, codes.NotFound)
}
