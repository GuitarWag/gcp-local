package gcplocaltest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/storage"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

func newClient(t *testing.T, em *testutil.Emulator) *storage.Client {
	t.Helper()
	t.Setenv("STORAGE_EMULATOR_HOST", "http://"+em.Host)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, err := storage.NewClient(ctx,
		option.WithoutAuthentication(),
		option.WithEndpoint("http://"+em.Host+"/storage/v1/"),
	)
	if err != nil {
		t.Fatalf("storage client: %v", err)
	}
	return client
}

func TestStorageBucketAndObjectRoundTrip(t *testing.T) {
	em := testutil.Start(t)
	client := newClient(t, em)
	defer client.Close()

	ctx := context.Background()
	const bucket = "test-bucket"
	const project = "local-project"

	if err := client.Bucket(bucket).Create(ctx, project, nil); err != nil {
		t.Fatalf("create bucket: %v", err)
	}

	// upload
	w := client.Bucket(bucket).Object("hello.txt").NewWriter(ctx)
	w.ContentType = "text/plain"
	if _, err := w.Write([]byte("hello, gcp-local")); err != nil {
		t.Fatalf("write object: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	// download
	r, err := client.Bucket(bucket).Object("hello.txt").NewReader(ctx)
	if err != nil {
		t.Fatalf("new reader: %v", err)
	}
	defer r.Close()
	body, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(body) != "hello, gcp-local" {
		t.Errorf("unexpected body: %q", string(body))
	}

	// list
	it := client.Bucket(bucket).Objects(ctx, nil)
	names := []string{}
	for {
		attrs, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			t.Fatalf("iterate: %v", err)
		}
		names = append(names, attrs.Name)
	}
	if len(names) != 1 || names[0] != "hello.txt" {
		t.Errorf("expected [hello.txt], got %v", names)
	}

	// delete
	if err := client.Bucket(bucket).Object("hello.txt").Delete(ctx); err != nil {
		t.Errorf("delete object: %v", err)
	}
	if err := client.Bucket(bucket).Delete(ctx); err != nil {
		t.Errorf("delete bucket: %v", err)
	}
}

func TestStorageMissingObjectIs404(t *testing.T) {
	em := testutil.Start(t)
	client := newClient(t, em)
	defer client.Close()

	ctx := context.Background()
	if err := client.Bucket("b1").Create(ctx, "local-project", nil); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	_, err := client.Bucket("b1").Object("missing").Attrs(ctx)
	if !errors.Is(err, storage.ErrObjectNotExist) {
		t.Errorf("expected ErrObjectNotExist, got %v", err)
	}
	var gerr *googleapi.Error
	if !errors.As(err, &gerr) {
		t.Fatalf("expected *googleapi.Error, got %T: %v", err, err)
	}
	if gerr.Code != 404 {
		t.Errorf("expected code 404, got %d", gerr.Code)
	}
	if len(gerr.Errors) != 1 {
		t.Fatalf("expected 1 error item, got %d", len(gerr.Errors))
	}
	if gerr.Errors[0].Reason != "notFound" {
		t.Errorf("expected reason notFound, got %q", gerr.Errors[0].Reason)
	}
	if gerr.Errors[0].Message != gerr.Message {
		t.Errorf("item message %q != top-level message %q", gerr.Errors[0].Message, gerr.Message)
	}

	_, err = client.Bucket("b1-missing").Attrs(ctx)
	if !errors.Is(err, storage.ErrBucketNotExist) {
		t.Errorf("expected ErrBucketNotExist, got %v", err)
	}
	gerr = nil
	if !errors.As(err, &gerr) {
		t.Fatalf("expected *googleapi.Error for missing bucket, got %T: %v", err, err)
	}
	if gerr.Code != 404 {
		t.Errorf("missing bucket: expected code 404, got %d", gerr.Code)
	}
	if len(gerr.Errors) != 1 || gerr.Errors[0].Reason != "notFound" {
		t.Errorf("missing bucket: expected reason notFound, got %+v", gerr.Errors)
	}

	err = client.Bucket("b1").Create(ctx, "local-project", nil)
	gerr = nil
	if !errors.As(err, &gerr) {
		t.Fatalf("expected *googleapi.Error for duplicate create, got %T: %v", err, err)
	}
	if gerr.Code != 409 {
		t.Errorf("duplicate create: expected code 409, got %d", gerr.Code)
	}
	if len(gerr.Errors) != 1 || gerr.Errors[0].Reason != "duplicate" {
		t.Errorf("duplicate create: expected reason duplicate, got %+v", gerr.Errors)
	}
}

// TestStorageUnimplementedRoutesReturnRouter404 asserts that routes with no
// implementation answer the router's plain-text 404 (the marker the
// apicoverage probe treats as unsupported), while implemented routes keep
// the GCS JSON error shape for missing resources.
func TestStorageUnimplementedRoutesReturnRouter404(t *testing.T) {
	em := testutil.Start(t)
	const bucket = "unimplemented-bucket"

	if resp, body := doJSON(t, http.MethodPost, em.URL("/storage/v1/b"),
		map[string]any{"name": bucket}); resp.StatusCode != http.StatusOK {
		t.Fatalf("create bucket: %d %s", resp.StatusCode, body)
	}

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/storage/v1/b/" + bucket + "/acl"},
		{http.MethodGet, "/storage/v1/b/" + bucket + "/defaultObjectAcl"},
		{http.MethodGet, "/storage/v1/b/" + bucket + "/notificationConfigs"},
		{http.MethodGet, "/storage/v1/b/" + bucket + "/managedFolders"},
		{http.MethodGet, "/storage/v1/b/" + bucket + "/o/hello.txt/acl"},
		{http.MethodPost, "/storage/v1/b/" + bucket + "/o/hello.txt/compose"},
		{http.MethodPost, "/storage/v1/b/" + bucket + "/o/bulkRestore"},
		{http.MethodGet, "/storage/v1/b/" + bucket + "/storageLayout"},
		{http.MethodGet, "/storage/v1/projects/" + project + "/unknown-resource"},
	}
	for _, tc := range cases {
		resp, body := doJSON(t, tc.method, em.URL(tc.path), nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s: status = %d, want 404 (body %s)", tc.method, tc.path, resp.StatusCode, body)
			continue
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Errorf("%s %s: Content-Type = %q, want text/plain", tc.method, tc.path, ct)
		}
		if !strings.HasPrefix(string(body), "404 page not found") {
			t.Errorf("%s %s: body = %q, want 404 page not found prefix", tc.method, tc.path, body)
		}
	}

	// Regression guards: implemented routes keep the JSON error shape.
	resp, body := doJSON(t, http.MethodGet, em.URL("/storage/v1/b/missing-bucket"), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing bucket: status = %d, want 404", resp.StatusCode)
	}
	if !strings.Contains(string(body), "bucket not found") {
		t.Errorf("missing bucket: body = %s, want bucket not found", body)
	}
	resp, body = doJSON(t, http.MethodGet,
		em.URL("/storage/v1/projects/"+project+"/hmacKeys/GOOG00000000000000000000000000000000"), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing hmac key: status = %d, want 404", resp.StatusCode)
	}
	var errResp struct {
		Error struct {
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &errResp); err != nil {
		t.Fatalf("missing hmac key: invalid JSON body %q: %v", body, err)
	}
	if len(errResp.Error.Errors) != 1 || errResp.Error.Errors[0].Reason != "notFound" {
		t.Errorf("missing hmac key: errors = %+v, want one notFound item", errResp.Error.Errors)
	}
}
