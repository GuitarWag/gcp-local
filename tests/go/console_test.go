package gcplocaltest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cloud.google.com/go/bigtable"
	"cloud.google.com/go/spanner"
	adminpb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	sppb "cloud.google.com/go/spanner/apiv1/spannerpb"
	sqladmin "google.golang.org/api/sqladmin/v1beta4"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// TestConsoleAllPagesRender verifies every sidebar page returns HTTP 200
// with HTML content, even when no resources have been created. The
// console must work on a fresh emulator — that's the smallest useful
// debugging slice.
func TestConsoleAllPagesRender(t *testing.T) {
	em := testutil.Start(t)
	for _, path := range []string{
		"/console",
		"/console/logging",
		"/console/storage",
		"/console/pubsub",
		"/console/firestore",
		"/console/secrets",
		"/console/tasks",
		"/console/scheduler",
		"/console/kms",
		"/console/monitoring",
		"/console/bigquery",
		"/console/cloudsql",
		"/console/serviceusage",
		"/console/cloudbuild",
		"/console/cloudrun",
		"/console/functions",
		"/console/bigtable",
		"/console/spanner",
		"/console/iamadmin",
		"/console/iamcredentials",
		"/console/metadata",
		"/console/workflows",
	} {
		path := path
		t.Run(path, func(t *testing.T) {
			resp, err := http.Get(em.URL(path))
			if err != nil {
				t.Fatalf("get %s: %v", path, err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Errorf("content-type = %q", ct)
			}
		})
	}
}

// TestConsoleStaticAssets verifies the embedded pico.min.css and app.js
// are served with the expected content types and a non-trivial body
// size. Catches accidental embed regressions early.
func TestConsoleStaticAssets(t *testing.T) {
	em := testutil.Start(t)
	for _, c := range []struct {
		path        string
		contentType string
		minBytes    int
	}{
		{"/console/static/app.css", "text/css", 5_000},
		{"/console/static/app.js", "text/javascript", 1_000},
	} {
		resp, err := http.Get(em.URL(c.path))
		if err != nil {
			t.Fatalf("get %s: %v", c.path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d", c.path, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, c.contentType) {
			t.Errorf("%s content-type = %q want prefix %q", c.path, ct, c.contentType)
		}
		if resp.ContentLength < int64(c.minBytes) {
			t.Errorf("%s content-length = %d want >= %d", c.path, resp.ContentLength, c.minBytes)
		}
	}
}

// TestConsoleSafeDeletePattern verifies the shared destructive-button
// pattern across the console pages: the page-level delete buttons carry
// the btn-destructive class and start disabled, the pages whose buttons
// are created by JS (tasks, iamadmin) carry btn-destructive in the
// inline page script, and the shared stylesheet carries the red-outline
// and muted-disabled rules.
func TestConsoleSafeDeletePattern(t *testing.T) {
	em := testutil.Start(t)

	pageButtons := map[string]string{
		"/console/storage":   "delete",
		"/console/firestore": "delete-btn",
		"/console/workflows": "delete-btn",
	}
	for path, id := range pageButtons {
		path, id := path, id
		t.Run("page-level/"+path, func(t *testing.T) {
			resp, err := http.Get(em.URL(path))
			if err != nil {
				t.Fatalf("get %s: %v", path, err)
			}
			pageBody, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Errorf("content-type = %q", ct)
			}
			html := string(pageBody)
			tag := regexp.MustCompile(`<button[^>]*id="` + regexp.QuoteMeta(id) + `"[^>]*>`).FindString(html)
			if tag == "" {
				t.Fatalf("no <button id=%q> in page body: %s", id, html)
			}
			if !strings.Contains(tag, "btn-destructive") {
				t.Errorf("delete button missing btn-destructive class: %s", tag)
			}
			if !strings.Contains(tag, "disabled") {
				t.Errorf("delete button not disabled at no selection: %s", tag)
			}
		})
	}

	// Pages whose delete buttons are created by the inline page script.
	for _, path := range []string{"/console/tasks", "/console/iamadmin"} {
		path := path
		t.Run("script/"+path, func(t *testing.T) {
			resp, err := http.Get(em.URL(path))
			if err != nil {
				t.Fatalf("get %s: %v", path, err)
			}
			pageBody, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Errorf("content-type = %q", ct)
			}
			if !strings.Contains(string(pageBody), "btn-destructive") {
				t.Errorf("page body missing btn-destructive in inline page script: %s", pageBody)
			}
		})
	}

	// Poll guard: document-level check for an open confirm step.
	t.Run("poll-guard", func(t *testing.T) {
		resp, err := http.Get(em.URL("/console/static/app.js"))
		if err != nil {
			t.Fatalf("get app.js: %v", err)
		}
		js, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		if !strings.Contains(string(js), "document.querySelector('.confirm-step')") {
			t.Errorf("app.js missing confirm-step poll guard: %s", js)
		}
	})

	// Shared stylesheet: red-outline destructive class and muted disabled state.
	t.Run("stylesheet", func(t *testing.T) {
		resp, err := http.Get(em.URL("/console/static/app.css"))
		if err != nil {
			t.Fatalf("get app.css: %v", err)
		}
		css, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		for _, s := range []string{
			".btn-destructive",
			"var(--error)",
			".btn-destructive:disabled",
			"var(--text-tertiary)",
			"not-allowed",
		} {
			if !strings.Contains(string(css), s) {
				t.Errorf("app.css missing %q", s)
			}
		}
	})
}

// TestConsoleLoggingAPI seeds entries via the real Cloud Logging REST
// surface and verifies the console API returns them.
func TestConsoleLoggingAPI(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host

	resp, body := doJSON(t, http.MethodPost, base+"/v2/entries:write", map[string]any{
		"logName":  "projects/local-project/logs/console",
		"resource": map[string]any{"type": "global"},
		"entries": []map[string]any{
			{"severity": "INFO", "textPayload": "hello"},
			{"severity": "ERROR", "textPayload": "boom"},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seed entries: %d %s", resp.StatusCode, body)
	}

	resp, err := http.Get(em.URL("/console/api/logging/entries?limit=50"))
	if err != nil {
		t.Fatalf("api: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("api status = %d", resp.StatusCode)
	}
	var out struct {
		Entries []map[string]any `json:"entries"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Entries) < 2 {
		t.Errorf("entries = %d, want >= 2", len(out.Entries))
	}
}

// TestConsoleMetadataPage verifies the metadata page renders with the
// console chrome.
func TestConsoleMetadataPage(t *testing.T) {
	em := testutil.Start(t)
	page, err := http.Get(em.URL("/console/metadata"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	html := string(pageBody)
	if !strings.Contains(html, "<title>Metadata") || !strings.Contains(html, "/console/api/metadata/status") {
		t.Errorf("page body missing Metadata chrome:\n%s", html)
	}
}

// TestConsoleStorageAPI creates a bucket and object through the JSON API
// the SDK uses, then verifies the console buckets / objects / preview
// endpoints reflect them.
func TestConsoleStorageAPI(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host

	resp, body := doJSON(t, http.MethodPost, base+"/storage/v1/b?project=local-project", map[string]any{"name": "ui-bucket"})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("create bucket: %d %s", resp.StatusCode, body)
	}
	// XML PUT — same upload path the SDK uses against the emulator.
	req, _ := http.NewRequest(http.MethodPut, base+"/ui-bucket/hello.txt", strings.NewReader("hello console"))
	req.Header.Set("Content-Type", "text/plain")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("xml put: %v", err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("xml put status = %d", r.StatusCode)
	}

	// Page: renders the console chrome and references the three API endpoints.
	page, err := http.Get(em.URL("/console/storage"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	html := string(pageBody)
	for _, endpoint := range []string{"/console/api/storage/buckets", "/console/api/storage/objects", "/console/api/storage/preview"} {
		if !strings.Contains(html, endpoint) {
			t.Errorf("page body missing %q", endpoint)
		}
	}

	// Buckets: every row carries name, class, location and created; created parses as a time.
	r2, err := http.Get(em.URL("/console/api/storage/buckets"))
	if err != nil {
		t.Fatalf("buckets: %v", err)
	}
	defer r2.Body.Close()
	var bResp struct {
		Buckets []map[string]any `json:"buckets"`
	}
	_ = json.NewDecoder(r2.Body).Decode(&bResp)
	if len(bResp.Buckets) == 0 {
		t.Fatalf("no buckets returned")
	}
	for _, b := range bResp.Buckets {
		name, _ := b["name"].(string)
		for _, field := range []string{"name", "class", "location", "created"} {
			if v, _ := b[field].(string); v == "" {
				t.Errorf("bucket %q missing non-empty %q", name, field)
			}
		}
		if created, _ := b["created"].(string); created != "" {
			if _, err := time.Parse(time.RFC3339, created); err != nil {
				t.Errorf("bucket %q created %q not a time: %v", name, created, err)
			}
		}
	}

	// Objects: every row carries name, size, contentType, updated and md5; updated parses as RFC3339.
	r3, err := http.Get(em.URL("/console/api/storage/objects?bucket=ui-bucket"))
	if err != nil {
		t.Fatalf("objects: %v", err)
	}
	defer r3.Body.Close()
	var oResp struct {
		Objects []map[string]any `json:"objects"`
	}
	_ = json.NewDecoder(r3.Body).Decode(&oResp)
	if len(oResp.Objects) == 0 {
		t.Fatalf("no objects returned")
	}
	for _, o := range oResp.Objects {
		name, _ := o["name"].(string)
		for _, field := range []string{"name", "size", "contentType", "updated", "md5"} {
			if v, _ := o[field].(string); v == "" {
				t.Errorf("object %q missing non-empty %q", name, field)
			}
		}
		if updated, _ := o["updated"].(string); updated != "" {
			if _, err := time.Parse(time.RFC3339, updated); err != nil {
				t.Errorf("object %q updated %q not RFC3339: %v", name, updated, err)
			}
		}
	}

	// Preview: the record carries body, isText, contentType, size, updated and md5.
	r4, err := http.Get(em.URL("/console/api/storage/preview?bucket=ui-bucket&object=hello.txt"))
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	defer r4.Body.Close()
	var pResp struct {
		Body        string `json:"body"`
		IsText      bool   `json:"isText"`
		ContentType string `json:"contentType"`
		Size        string `json:"size"`
		Updated     string `json:"updated"`
		MD5         string `json:"md5"`
	}
	_ = json.NewDecoder(r4.Body).Decode(&pResp)
	if !pResp.IsText || pResp.Body != "hello console" {
		t.Errorf("preview = %+v", pResp)
	}
	for _, field := range []struct {
		name  string
		value string
	}{
		{"contentType", pResp.ContentType},
		{"size", pResp.Size},
		{"updated", pResp.Updated},
		{"md5", pResp.MD5},
	} {
		if field.value == "" {
			t.Errorf("preview missing non-empty %s", field.name)
		}
	}
	if pResp.Updated != "" {
		if _, err := time.Parse(time.RFC3339, pResp.Updated); err != nil {
			t.Errorf("preview updated %q not RFC3339: %v", pResp.Updated, err)
		}
	}
}

// TestConsoleStorageDelete seeds a bucket and object through the wire,
// deletes the object through the console API, and verifies the console
// reflects the deletion.
func TestConsoleStorageDelete(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host

	resp, body := doJSON(t, http.MethodPost, base+"/storage/v1/b?project=local-project", map[string]any{"name": "ui-bucket"})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("create bucket: %d %s", resp.StatusCode, body)
	}
	// XML PUT — same upload path the SDK uses against the emulator.
	req, _ := http.NewRequest(http.MethodPut, base+"/ui-bucket/hello.txt", strings.NewReader("hello console"))
	req.Header.Set("Content-Type", "text/plain")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("xml put: %v", err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("xml put status = %d", r.StatusCode)
	}

	// Page markup carries the delete button and status line.
	page, err := http.Get(em.URL("/console/storage"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	html := string(pageBody)
	for _, id := range []string{`id="delete"`, `id="delete-status"`} {
		if !strings.Contains(html, id) {
			t.Errorf("page body missing %q", id)
		}
	}

	// Delete: 204 with empty body.
	resp, body = doJSON(t, http.MethodDelete, em.URL("/console/api/storage/object?bucket=ui-bucket&object=hello.txt"), nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d %s", resp.StatusCode, body)
	}
	if len(strings.TrimSpace(string(body))) != 0 {
		t.Errorf("delete body = %q, want empty", body)
	}

	// Objects after delete: zero objects.
	r2, err := http.Get(em.URL("/console/api/storage/objects?bucket=ui-bucket"))
	if err != nil {
		t.Fatalf("objects: %v", err)
	}
	defer r2.Body.Close()
	var oResp struct {
		Objects []map[string]any `json:"objects"`
	}
	_ = json.NewDecoder(r2.Body).Decode(&oResp)
	if len(oResp.Objects) != 0 {
		t.Errorf("objects after delete = %d, want 0", len(oResp.Objects))
	}

	// Missing object: 400 with a GCP-style error body.
	resp, body = doJSON(t, http.MethodDelete, em.URL("/console/api/storage/object?bucket=ui-bucket&object=missing.txt"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing object status = %d", resp.StatusCode)
	}
	var eResp struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &eResp); err != nil {
		t.Fatalf("error body not JSON: %v", err)
	}
	if eResp.Error.Code != http.StatusBadRequest {
		t.Errorf("error code = %d, want 400", eResp.Error.Code)
	}
	if eResp.Error.Message == "" {
		t.Errorf("error message empty")
	}

	// No params at all: 400.
	resp, body = doJSON(t, http.MethodDelete, em.URL("/console/api/storage/object"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("no params status = %d %s", resp.StatusCode, body)
	}
}

// TestConsoleStorageDownload seeds a large object through the wire, then
// verifies the download endpoint returns the full body without truncation
// and carries the expected headers and errors.
func TestConsoleStorageDownload(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host

	resp, body := doJSON(t, http.MethodPost, base+"/storage/v1/b?project=local-project", map[string]any{"name": "ui-dl-bucket"})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("create bucket: %d %s", resp.StatusCode, body)
	}

	// XML PUT — same upload path the SDK uses against the emulator. The body
	// is larger than the 8 KiB preview cap so the test proves the download
	// endpoint is not truncated.
	tailMarker := "dl-tail-marker-unique-END"
	objectBody := []byte(strings.Repeat("down-load-line; ", 800) + tailMarker)
	if len(objectBody) <= 8192 {
		t.Fatalf("test body too small: %d bytes", len(objectBody))
	}
	req, _ := http.NewRequest(http.MethodPut, base+"/ui-dl-bucket/dl.txt", bytes.NewReader(objectBody))
	req.Header.Set("Content-Type", "text/plain")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("xml put: %v", err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("xml put status = %d", r.StatusCode)
	}

	// Page: renders with the download control and endpoint reference.
	page, err := http.Get(em.URL("/console/storage"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	html := string(pageBody)
	if !strings.Contains(html, `id="download"`) {
		t.Errorf("page body missing id=\"download\"")
	}
	if !strings.Contains(html, "/console/api/storage/download") {
		t.Errorf("page body missing /console/api/storage/download")
	}

	// Happy path: full body plus content type, disposition and length.
	resp, gotBody := doJSON(t, http.MethodGet, em.URL("/console/api/storage/download?bucket=ui-dl-bucket&object=dl.txt"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download status = %d %s", resp.StatusCode, gotBody)
	}
	if !bytes.Equal(gotBody, objectBody) {
		t.Errorf("download body mismatch: got %d bytes, want %d", len(gotBody), len(objectBody))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/plain" {
		t.Errorf("download content-type = %q, want text/plain", ct)
	}
	wantDisposition := fmt.Sprintf(`attachment; filename=%q`, "dl.txt")
	if cd := resp.Header.Get("Content-Disposition"); cd != wantDisposition {
		t.Errorf("content-disposition = %q, want %q", cd, wantDisposition)
	}
	if cl := resp.Header.Get("Content-Length"); cl != strconv.Itoa(len(objectBody)) {
		t.Errorf("content-length = %q, want %d", cl, len(objectBody))
	}

	// Error: unknown object — 404 with a GCP-style body.
	resp, eBody := doJSON(t, http.MethodGet, em.URL("/console/api/storage/download?bucket=ui-dl-bucket&object=missing.txt"), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing object status = %d", resp.StatusCode)
	}
	var eResp struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(eBody, &eResp); err != nil {
		t.Fatalf("error body not JSON: %v", err)
	}
	if eResp.Error.Code != http.StatusNotFound {
		t.Errorf("error code = %d, want 404", eResp.Error.Code)
	}
	if eResp.Error.Message != "object not found: missing.txt" {
		t.Errorf("error message = %q, want \"object not found: missing.txt\"", eResp.Error.Message)
	}

	// Error: unknown bucket — 400.
	resp, eBody = doJSON(t, http.MethodGet, em.URL("/console/api/storage/download?bucket=unknown-bucket&object=dl.txt"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown bucket status = %d", resp.StatusCode)
	}
	if err := json.Unmarshal(eBody, &eResp); err != nil {
		t.Fatalf("error body not JSON: %v", err)
	}
	if eResp.Error.Code != http.StatusBadRequest {
		t.Errorf("error code = %d, want 400", eResp.Error.Code)
	}
	if eResp.Error.Message != "bucket not found: unknown-bucket" {
		t.Errorf("error message = %q, want \"bucket not found: unknown-bucket\"", eResp.Error.Message)
	}

	// Error: bucket param only — 400 object required.
	resp, eBody = doJSON(t, http.MethodGet, em.URL("/console/api/storage/download?bucket=ui-dl-bucket"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("no object status = %d", resp.StatusCode)
	}
	if err := json.Unmarshal(eBody, &eResp); err != nil {
		t.Fatalf("error body not JSON: %v", err)
	}
	if eResp.Error.Code != http.StatusBadRequest {
		t.Errorf("error code = %d, want 400", eResp.Error.Code)
	}
	if eResp.Error.Message != "object required" {
		t.Errorf("error message = %q, want \"object required\"", eResp.Error.Message)
	}

	// Error: object param only — 400 bucket required.
	resp, eBody = doJSON(t, http.MethodGet, em.URL("/console/api/storage/download?object=dl.txt"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("no bucket status = %d", resp.StatusCode)
	}
	if err := json.Unmarshal(eBody, &eResp); err != nil {
		t.Fatalf("error body not JSON: %v", err)
	}
	if eResp.Error.Code != http.StatusBadRequest {
		t.Errorf("error code = %d, want 400", eResp.Error.Code)
	}
	if eResp.Error.Message != "bucket required" {
		t.Errorf("error message = %q, want \"bucket required\"", eResp.Error.Message)
	}
}

// TestConsolePubSubAPI seeds a topic + subscription via the gRPC-style
// REST surface, publishes a message, and verifies the console peek
// shows it without draining the queue (a second peek returns the same
// message).
func TestConsolePubSubAPI(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v1/projects/local-project"

	if r, b := doJSON(t, http.MethodPut, base+"/topics/console-t", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("topic: %d %s", r.StatusCode, b)
	}
	if r, b := doJSON(t, http.MethodPut, base+"/subscriptions/console-s", map[string]any{
		"topic": "projects/local-project/topics/console-t",
	}); r.StatusCode != http.StatusOK {
		t.Fatalf("sub: %d %s", r.StatusCode, b)
	}
	if r, b := doJSON(t, http.MethodPost, base+"/topics/console-t:publish", map[string]any{
		"messages": []map[string]any{{"data": "aGVsbG8="}}, // "hello"
	}); r.StatusCode != http.StatusOK {
		t.Fatalf("publish: %d %s", r.StatusCode, b)
	}

	resp, err := http.Get(em.URL("/console/api/pubsub/peek?subscription=projects/local-project/subscriptions/console-s&limit=5"))
	if err != nil {
		t.Fatalf("peek: %v", err)
	}
	defer resp.Body.Close()
	var out struct {
		Messages []map[string]any `json:"messages"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if len(out.Messages) == 0 {
		t.Fatalf("peek returned no messages")
	}
	// Second peek should return the same message — peek must not drain.
	resp2, err := http.Get(em.URL("/console/api/pubsub/peek?subscription=projects/local-project/subscriptions/console-s&limit=5"))
	if err != nil {
		t.Fatalf("second peek: %v", err)
	}
	defer resp2.Body.Close()
	var out2 struct {
		Messages []map[string]any `json:"messages"`
	}
	_ = json.NewDecoder(resp2.Body).Decode(&out2)
	if len(out2.Messages) != len(out.Messages) {
		t.Errorf("second peek len = %d, first = %d (peek should not drain)", len(out2.Messages), len(out.Messages))
	}
}

// TestConsolePubSubAttributesAckDeadline seeds a topic + subscription with
// an ack deadline, publishes a message with attributes, and verifies the
// console peek and subscriptions endpoints carry those attributes and the
// ack deadline through the wire.
func TestConsolePubSubAttributesAckDeadline(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v1/projects/local-project"
	topicName := "projects/local-project/topics/console-attr-t"
	subName := "projects/local-project/subscriptions/console-attr-s"

	if r, b := doJSON(t, http.MethodPut, base+"/topics/console-attr-t", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("topic: %d %s", r.StatusCode, b)
	}
	if r, b := doJSON(t, http.MethodPut, base+"/subscriptions/console-attr-s", map[string]any{
		"topic":              topicName,
		"ackDeadlineSeconds": 10,
	}); r.StatusCode != http.StatusOK {
		t.Fatalf("sub: %d %s", r.StatusCode, b)
	}

	msgData := base64.StdEncoding.EncodeToString([]byte("console-attr-seed"))
	if r, b := doJSON(t, http.MethodPost, base+"/topics/console-attr-t:publish", map[string]any{
		"messages": []map[string]any{{
			"data":       msgData,
			"attributes": map[string]string{"source": "console-seed", "attempt": "1"},
		}},
	}); r.StatusCode != http.StatusOK {
		t.Fatalf("publish: %d %s", r.StatusCode, b)
	}

	type peekRow struct {
		MessageID  string            `json:"messageId"`
		Attributes map[string]string `json:"attributes"`
	}
	peekRows := func() []peekRow {
		t.Helper()
		resp, err := http.Get(em.URL("/console/api/pubsub/peek?subscription=" + url.QueryEscape(subName) + "&limit=5"))
		if err != nil {
			t.Fatalf("peek: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("peek status = %d body=%s", resp.StatusCode, body)
		}
		var out struct {
			Messages []peekRow `json:"messages"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode peek: %v body=%s", err, body)
		}
		return out.Messages
	}

	rows := peekRows()
	if len(rows) != 1 {
		t.Fatalf("peek rows = %d, want 1", len(rows))
	}
	if rows[0].Attributes["source"] != "console-seed" || rows[0].Attributes["attempt"] != "1" {
		t.Errorf("peek attributes = %v, want source=console-seed attempt=1", rows[0].Attributes)
	}

	resp, err := http.Get(em.URL("/console/api/pubsub/subscriptions?topic=" + url.QueryEscape(topicName)))
	if err != nil {
		t.Fatalf("subscriptions: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("subscriptions status = %d body=%s", resp.StatusCode, body)
	}
	var subs struct {
		Subscriptions []struct {
			Name               string `json:"name"`
			AckDeadlineSeconds int    `json:"ackDeadlineSeconds"`
		} `json:"subscriptions"`
	}
	if err := json.Unmarshal(body, &subs); err != nil {
		t.Fatalf("decode subscriptions: %v body=%s", err, body)
	}
	var found bool
	for _, s := range subs.Subscriptions {
		if s.Name == subName {
			found = true
			if s.AckDeadlineSeconds != 10 {
				t.Errorf("ackDeadlineSeconds = %d, want 10", s.AckDeadlineSeconds)
			}
		}
	}
	if !found {
		t.Errorf("subscription %s not in list: %+v", subName, subs.Subscriptions)
	}

	pageResp, err := http.Get(em.URL("/console/pubsub"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	defer pageResp.Body.Close()
	html, _ := io.ReadAll(pageResp.Body)
	if pageResp.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", pageResp.StatusCode)
	}
	if ct := pageResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type = %q", ct)
	}
	if !strings.Contains(string(html), `id="peek"`) {
		t.Errorf("page missing id=\"peek\"")
	}
	if !strings.Contains(string(html), `id="subs"`) {
		t.Errorf("page missing id=\"subs\"")
	}
	if !strings.Contains(string(html), `class: 'attrs'`) {
		t.Errorf("page missing attrs span rendering")
	}
	if !strings.Contains(string(html), `'s ack'`) {
		t.Errorf("page missing ack marker rendering")
	}

	r2, publishBody := doJSON(t, http.MethodPost, base+"/topics/console-attr-t:publish", map[string]any{
		"messages": []map[string]any{{
			"data": base64.StdEncoding.EncodeToString([]byte("console-attr-noattrs")),
		}},
	})
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("second publish: %d %s", r2.StatusCode, publishBody)
	}
	var pubResp struct {
		MessageIDs []string `json:"messageIds"`
	}
	if err := json.Unmarshal(publishBody, &pubResp); err != nil {
		t.Fatalf("decode second publish: %v body=%s", err, publishBody)
	}
	if len(pubResp.MessageIDs) != 1 {
		t.Fatalf("second publish returned %d message IDs, want 1", len(pubResp.MessageIDs))
	}

	rows = peekRows()
	if len(rows) != 2 {
		t.Fatalf("peek rows after second publish = %d, want 2", len(rows))
	}
	var second *peekRow
	for i := range rows {
		if rows[i].MessageID == pubResp.MessageIDs[0] {
			second = &rows[i]
			break
		}
	}
	if second == nil {
		t.Fatalf("second message %s not in peek rows: %+v", pubResp.MessageIDs[0], rows)
	}
	if second.Attributes != nil && len(second.Attributes) != 0 {
		t.Errorf("second message attributes = %v, want empty", second.Attributes)
	}
}

// TestConsoleAboutPanel verifies the "About" panel on the /console/pubsub
// page: the panel markup, the export line carrying the request Host, at least
// one supported method name, the localStorage persistence logic, the docs
// link and the defensive caveat/divergences note.
func TestConsoleAboutPanel(t *testing.T) {
	em := testutil.Start(t)
	resp, err := http.Get(em.URL("/console/pubsub"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", resp.StatusCode)
	}
	html := string(pageBody)

	// Panel markup: a data-panel section with the title row and the toggle icon.
	if !strings.Contains(html, "data-panel") {
		t.Errorf("body missing panel section (data-panel):\n%s", html)
	}
	if !strings.Contains(html, "expand_less") && !strings.Contains(html, "expand_more") {
		t.Errorf("body missing expand_less/expand_more icon")
	}

	// Export line carries the request Host, never a hardcoded port.
	if !strings.Contains(html, "PUBSUB_EMULATOR_HOST=") {
		t.Errorf("body missing PUBSUB_EMULATOR_HOST= export line")
	}
	if !strings.Contains(html, "PUBSUB_EMULATOR_HOST="+em.Host) {
		t.Errorf("body missing export line with request Host %q", em.Host)
	}

	// At least one supported method name from the apicoverage data.
	if !strings.Contains(html, "CreateTopic") {
		t.Errorf("body missing supported method name CreateTopic")
	}

	// localStorage persistence: the storage key in the markup and the toggle
	// logic in the shared app.js (or inline in the page).
	if !strings.Contains(html, "gcp-local:panel:pubsub") {
		t.Errorf("body missing storage key gcp-local:panel:pubsub")
	}
	if !strings.Contains(html, "localStorage") {
		jsResp, err := http.Get(em.URL("/console/static/app.js"))
		if err != nil {
			t.Fatalf("app.js: %v", err)
		}
		jsBody, _ := io.ReadAll(jsResp.Body)
		jsResp.Body.Close()
		if !strings.Contains(string(jsBody), "localStorage") {
			t.Errorf("page or app.js missing localStorage toggle logic")
		}
	}

	// Docs link with the open_in_new icon.
	if !strings.Contains(html, "https://cloud.google.com/pubsub/docs/overview") {
		t.Errorf("body missing Pub/Sub docs link")
	}
	if !strings.Contains(html, "open_in_new") {
		t.Errorf("body missing open_in_new icon")
	}

	// Defensive path: caveat + divergences note.
	if !strings.Contains(html, "served does not mean correct") {
		t.Errorf("body missing apicoverage caveat")
	}
	if !strings.Contains(html, "None beyond the unsupported methods listed above") {
		t.Errorf("body missing divergences note")
	}
}

// TestConsoleStorageAboutPanel verifies the "About" panel on the
// /console/storage page: the panel markup, the export line carrying the
// request Host, at least one supported method name from the committed
// apicoverage data, the Not supported empty state, the localStorage
// persistence logic, the docs link and the defensive caveat/divergences
// note. It also verifies the committed generated data file exists and
// parses (served + unsupported == total).
func TestConsoleStorageAboutPanel(t *testing.T) {
	// Data-file invariant, asserted before any page fetch.
	raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "dashboard", "console", "data", "storage.json"))
	if err != nil {
		t.Fatalf("read storage panel data: %v", err)
	}
	var doc struct {
		Service string `json:"service"`
		Caveat  string `json:"caveat"`
		Rest    struct {
			Total       int      `json:"total"`
			Served      []string `json:"served"`
			Unsupported []string `json:"unsupported"`
		} `json:"rest"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse storage panel data: %v", err)
	}
	if doc.Service != "storage" {
		t.Errorf("service = %q, want \"storage\"", doc.Service)
	}
	if got := len(doc.Rest.Served) + len(doc.Rest.Unsupported); got != doc.Rest.Total {
		t.Errorf("served (%d) + unsupported (%d) = %d, want total %d", len(doc.Rest.Served), len(doc.Rest.Unsupported), got, doc.Rest.Total)
	}
	if len(doc.Rest.Served) == 0 {
		t.Fatal("served list is empty — no method names to assert")
	}

	em := testutil.Start(t)
	resp, err := http.Get(em.URL("/console/storage"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", resp.StatusCode)
	}
	html := string(pageBody)
	lower := strings.ToLower(html)

	// Panel markup: a data-panel section with a title row and the toggle icon.
	if !strings.Contains(html, "data-panel") {
		t.Errorf("body missing panel section (data-panel):\n%s", html)
	}
	if !strings.Contains(html, "panel-title") {
		t.Errorf("body missing panel title row")
	}
	if !strings.Contains(html, "expand_less") && !strings.Contains(html, "expand_more") {
		t.Errorf("body missing expand_less/expand_more icon")
	}

	// Export line carries the request Host, never a hardcoded port.
	if !strings.Contains(html, "STORAGE_EMULATOR_HOST=") {
		t.Errorf("body missing STORAGE_EMULATOR_HOST= export line")
	}
	// em.Host is the bare host with no scheme; the export line keeps the
	// http:// scheme prefix its SDK expects.
	if !strings.Contains(html, "STORAGE_EMULATOR_HOST=http://"+em.Host) {
		t.Errorf("body missing export line with request Host %q", em.Host)
	}

	// At least one supported method name from the committed generated data.
	found := false
	for _, m := range doc.Rest.Served {
		if strings.Contains(html, m) {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("body missing supported method names from data; first served = %q", doc.Rest.Served[0])
	}

	// Not supported list: the committed data has zero unsupported methods,
	// so the panel must render the shared empty-state sentence, not a bare
	// empty list.
	if len(doc.Rest.Unsupported) == 0 {
		if !strings.Contains(html, "the probe counted every REST v1 method in the discovery document as served") {
			t.Errorf("body missing Not supported empty state")
		}
	} else {
		found = false
		for _, m := range doc.Rest.Unsupported {
			if strings.Contains(html, m) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("body missing unsupported method names from data; first unsupported = %q", doc.Rest.Unsupported[0])
		}
	}

	// localStorage persistence: the storage key in the markup and the toggle
	// logic in the shared app.js (or inline in the page).
	if !strings.Contains(html, "gcp-local:panel:storage") {
		t.Errorf("body missing storage key gcp-local:panel:storage")
	}
	if !strings.Contains(html, "localStorage") {
		jsResp, err := http.Get(em.URL("/console/static/app.js"))
		if err != nil {
			t.Fatalf("app.js: %v", err)
		}
		jsBody, _ := io.ReadAll(jsResp.Body)
		jsResp.Body.Close()
		if !strings.Contains(string(jsBody), "localStorage") {
			t.Errorf("page or app.js missing localStorage toggle logic")
		}
	}

	// Docs link with the open_in_new icon.
	if !strings.Contains(html, "https://cloud.google.com/storage/docs") {
		t.Errorf("body missing Cloud Storage docs link")
	}
	if !strings.Contains(html, "open_in_new") {
		t.Errorf("body missing open_in_new icon")
	}

	// Defensive path: caveat + divergences note (README service table).
	// The caveat comes from the committed generated data.
	if !strings.Contains(html, "served does not mean correct") {
		t.Errorf("body missing apicoverage caveat")
	}
	if doc.Caveat != "" && !strings.Contains(html, doc.Caveat) {
		t.Errorf("body missing committed caveat %q", doc.Caveat)
	}
	for _, want := range []string{"json + xml apis", "get/put/delete", "multipart and chunked resumable uploads", "308 resume incomplete"} {
		if !strings.Contains(lower, want) {
			t.Errorf("body missing divergences item %q", want)
		}
	}
}

// TestConsoleKMSEncryptDecrypt creates a keyring/key via REST, then
// round-trips a plaintext through the console encrypt/decrypt API.
func TestConsoleKMSEncryptDecrypt(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v1/projects/local-project/locations/global"

	if r, b := doJSON(t, http.MethodPost, base+"/keyRings?keyRingId=ring-x", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("keyring: %d %s", r.StatusCode, b)
	}
	if r, b := doJSON(t, http.MethodPost, base+"/keyRings/ring-x/cryptoKeys?cryptoKeyId=key-x", map[string]any{
		"purpose": "ENCRYPT_DECRYPT",
	}); r.StatusCode != http.StatusOK {
		t.Fatalf("cryptokey: %d %s", r.StatusCode, b)
	}

	keyName := "projects/local-project/locations/global/keyRings/ring-x/cryptoKeys/key-x"
	r, body := doJSON(t, http.MethodPost, em.URL("/console/api/kms/encrypt?key="+keyName), map[string]any{"plaintext": "very secret"})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("encrypt: %d %s", r.StatusCode, body)
	}
	var encOut struct {
		Ciphertext string `json:"ciphertext"`
	}
	_ = json.Unmarshal(body, &encOut)
	if encOut.Ciphertext == "" {
		t.Fatal("empty ciphertext")
	}

	r, body = doJSON(t, http.MethodPost, em.URL("/console/api/kms/decrypt?key="+keyName), map[string]any{"ciphertext": encOut.Ciphertext})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("decrypt: %d %s", r.StatusCode, body)
	}
	var decOut struct {
		Plaintext string `json:"plaintext"`
	}
	_ = json.Unmarshal(body, &decOut)
	if decOut.Plaintext != "very secret" {
		t.Errorf("round-trip plaintext = %q want %q", decOut.Plaintext, "very secret")
	}
}

// TestConsoleKMSVersions seeds two versions via REST, then verifies the
// console KMS page references the versions endpoint, the versions API
// returns the seeded versions (sorted ascending by number), and the
// destroy verb reflects through the endpoint.
func TestConsoleKMSVersions(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v1/projects/local-project/locations/global"

	if r, b := doJSON(t, http.MethodPost, base+"/keyRings?keyRingId=ring-v", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("keyring: %d %s", r.StatusCode, b)
	}
	if r, b := doJSON(t, http.MethodPost, base+"/keyRings/ring-v/cryptoKeys?cryptoKeyId=key-v", map[string]any{
		"purpose": "ASYMMETRIC_SIGN",
	}); r.StatusCode != http.StatusOK {
		t.Fatalf("cryptokey: %d %s", r.StatusCode, b)
	}

	keyName := "projects/local-project/locations/global/keyRings/ring-v/cryptoKeys/key-v"
	versionNumbers := make([]int, 0, 2)
	for i := 0; i < 2; i++ {
		r, b := doJSON(t, http.MethodPost, base+"/keyRings/ring-v/cryptoKeys/key-v/cryptoKeyVersions", map[string]any{
			"algorithm": "EC_SIGN_P256_SHA256",
		})
		if r.StatusCode != http.StatusOK {
			t.Fatalf("cryptokeyversion: %d %s", r.StatusCode, b)
		}
		var v struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatalf("decode version: %v", err)
		}
		seg := v.Name
		if idx := strings.LastIndexByte(v.Name, '/'); idx >= 0 {
			seg = v.Name[idx+1:]
		}
		n, err := strconv.Atoi(seg)
		if err != nil {
			t.Fatalf("version number in %q: %v", v.Name, err)
		}
		versionNumbers = append(versionNumbers, n)
	}

	// Console page references the versions endpoint.
	page, err := http.Get(em.URL("/console/kms"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	if !strings.Contains(string(pageBody), "/console/api/kms/versions") {
		t.Errorf("page body does not contain /console/api/kms/versions")
	}

	type versionRow struct {
		Number          int    `json:"number"`
		State           string `json:"state"`
		Algorithm       string `json:"algorithm"`
		ProtectionLevel string `json:"protectionLevel"`
		CreateTime      string `json:"createTime"`
		GenerateTime    string `json:"generateTime"`
		DestroyTime     string `json:"destroyTime"`
	}
	fetchVersions := func() ([]versionRow, bool) {
		r, body := doJSON(t, http.MethodGet, em.URL("/console/api/kms/versions?key="+url.QueryEscape(keyName)), nil)
		if r.StatusCode != http.StatusOK {
			t.Errorf("versions endpoint status = %d: %s", r.StatusCode, body)
			return nil, false
		}
		var res struct {
			Versions []versionRow `json:"versions"`
		}
		if err := json.Unmarshal(body, &res); err != nil {
			t.Fatalf("decode versions: %v", err)
		}
		return res.Versions, true
	}

	rows, ok := fetchVersions()
	if ok {
		if len(rows) != 2 {
			t.Errorf("versions rows = %d, want 2", len(rows))
		}
		for i, row := range rows {
			if row.Number == 0 {
				t.Errorf("row %d has no number", i)
			}
			if row.State == "" {
				t.Errorf("row %d has no state", i)
			}
			if row.Algorithm != "EC_SIGN_P256_SHA256" {
				t.Errorf("row %d algorithm = %q, want EC_SIGN_P256_SHA256", i, row.Algorithm)
			}
			if row.CreateTime == "" {
				t.Errorf("row %d has no createTime", i)
			}
			if row.DestroyTime != "" {
				t.Errorf("row %d has destroyTime before destroy: %q", i, row.DestroyTime)
			}
		}
		for i := 1; i < len(rows); i++ {
			if rows[i].Number < rows[i-1].Number {
				t.Errorf("rows not ascending by number: %d after %d", rows[i].Number, rows[i-1].Number)
			}
		}
		for i, want := range versionNumbers {
			if i < len(rows) && rows[i].Number != want {
				t.Errorf("row %d number = %d, want %d", i, rows[i].Number, want)
			}
		}
	}

	// Destroy the first version and re-fetch.
	if r, b := doJSON(t, http.MethodPost, base+"/keyRings/ring-v/cryptoKeys/key-v/cryptoKeyVersions/"+strconv.Itoa(versionNumbers[0])+":destroy", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("destroy: %d %s", r.StatusCode, b)
	}
	rows2, ok2 := fetchVersions()
	if ok2 {
		for _, row := range rows2 {
			if row.Number == versionNumbers[0] {
				if row.State != "DESTROY_SCHEDULED" {
					t.Errorf("row %d state = %q, want DESTROY_SCHEDULED", row.Number, row.State)
				}
				if row.DestroyTime == "" {
					t.Errorf("row %d missing destroyTime after destroy", row.Number)
				}
			}
			if row.Number == versionNumbers[1] && row.DestroyTime != "" {
				t.Errorf("row %d has unexpected destroyTime after destroying version %d: %q", row.Number, versionNumbers[0], row.DestroyTime)
			}
		}
	}

	// Missing key param is a 400 with an error code.
	r, body := doJSON(t, http.MethodGet, em.URL("/console/api/kms/versions"), nil)
	if r.StatusCode != http.StatusBadRequest {
		t.Errorf("no-key status = %d, want 400", r.StatusCode)
	} else {
		var errBody struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &errBody); err != nil {
			t.Errorf("decode error body: %v", err)
		} else if errBody.Error.Code != 400 {
			t.Errorf("error.code = %d, want 400", errBody.Error.Code)
		}
	}
}

// TestConsoleBundleSize keeps the embedded console assets under the
// budget called out in the spec (target: <300 KB binary impact). It
// stats the built binary and asserts a hard ceiling on the file size
// uplift introduced by the console embed. The threshold is generous —
// it's a regression guard, not a tight target.
func TestConsoleBundleSize(t *testing.T) {
	binPath := testutil.BinaryPath(t)
	info, err := os.Stat(binPath)
	if err != nil {
		t.Fatalf("stat binary: %v", err)
	}
	// The pre-console binary sits around 45 MB; the console contributes
	// ~100 KB of pico + ~30 KB of templates + ~5 KB of JS/CSS. A 60 MB
	// upper bound leaves room for future service growth while still
	// catching obvious regressions like accidentally embedding a font.
	const maxBytes int64 = 60 * 1024 * 1024
	if info.Size() > maxBytes {
		t.Errorf("binary size = %d bytes, want < %d", info.Size(), maxBytes)
	}
}

// TestConsoleIAMAdminAPI seeds an account and key through the REST
// surface, then verifies the IAM Admin page and API endpoints — data,
// write paths, and the 400/404/409/405 error statuses.
func TestConsoleIAMAdminAPI(t *testing.T) {
	em := testutil.Start(t)
	rest := em.URL("/v1/projects/local-project/serviceAccounts")
	api := em.URL("/console/api/iamadmin")

	// Seed via REST: create account, then mint one key.
	resp, body := doJSON(t, http.MethodPost, rest, map[string]any{
		"accountId":      "console-sa",
		"serviceAccount": map[string]any{"displayName": "Console SA"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seed create: %d %s", resp.StatusCode, body)
	}
	email := "console-sa@local-project.iam.gserviceaccount.com"
	resp, body = doJSON(t, http.MethodPost, rest+"/"+email+"/keys", map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seed key: %d %s", resp.StatusCode, body)
	}
	var seedKey struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &seedKey); err != nil {
		t.Fatalf("decode seed key: %v body=%s", err, body)
	}
	seedKeyID := seedKey.Name[strings.LastIndexByte(seedKey.Name, '/')+1:]
	if seedKeyID == "" {
		t.Fatalf("seed key name %q has no id", seedKey.Name)
	}

	// The page renders the seeded account.
	page, err := http.Get(em.URL("/console/iamadmin"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	// Client-side rendered: the inline JS fills the lists after load, so
	// the server HTML carries the chrome; data parity is checked on the API.
	html := string(pageBody)
	if !strings.Contains(html, "Service Accounts") || !strings.Contains(html, "/console/api/iamadmin/accounts") {
		t.Errorf("page body missing IAM Admin chrome:\n%s", html)
	}

	// accounts endpoint carries email, display name and unique ID.
	resp, body = doJSON(t, http.MethodGet, api+"/accounts", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("accounts: %d %s", resp.StatusCode, body)
	}
	var accounts struct {
		Accounts []struct {
			Email       string `json:"email"`
			DisplayName string `json:"displayName"`
			UniqueID    string `json:"uniqueId"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(body, &accounts); err != nil {
		t.Fatalf("decode accounts: %v body=%s", err, body)
	}
	var seededUniqueID string
	for _, a := range accounts.Accounts {
		if a.Email != email {
			continue
		}
		if a.DisplayName != "Console SA" {
			t.Errorf("displayName = %q want Console SA", a.DisplayName)
		}
		if a.UniqueID == "" {
			t.Errorf("uniqueId empty for %s", email)
		}
		seededUniqueID = a.UniqueID
	}
	if seededUniqueID == "" {
		t.Fatalf("accounts endpoint missing %s: %s", email, body)
	}
	// keys endpoint shows the seeded key with the full projection.
	resp, body = doJSON(t, http.MethodGet, api+"/keys?account="+url.QueryEscape(email), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("keys: %d %s", resp.StatusCode, body)
	}
	var keys struct {
		Keys []map[string]any `json:"keys"`
	}
	if err := json.Unmarshal(body, &keys); err != nil {
		t.Fatalf("decode keys: %v body=%s", err, body)
	}
	var seededRow map[string]any
	for _, k := range keys.Keys {
		if k["keyId"] == seedKeyID {
			seededRow = k
		}
	}
	if seededRow == nil {
		t.Fatalf("seeded key %s not in keys response: %s", seedKeyID, body)
	}
	for _, field := range []string{"keyId", "keyAlgorithm", "keyType", "validAfterTime", "validBeforeTime"} {
		if v, _ := seededRow[field].(string); v == "" {
			t.Errorf("key row field %q empty or missing", field)
		}
	}
	// Credentials download: decoded JSON + attachment header.
	credResp, err := http.Get(api + "/keys/" + seedKeyID + "/credentials?account=" + url.QueryEscape(email))
	if err != nil {
		t.Fatalf("credentials: %v", err)
	}
	credBody, _ := io.ReadAll(credResp.Body)
	credResp.Body.Close()
	if credResp.StatusCode != http.StatusOK {
		t.Fatalf("credentials status = %d body=%s", credResp.StatusCode, credBody)
	}
	var cred struct {
		Type         string `json:"type"`
		ClientEmail  string `json:"client_email"`
		PrivateKeyID string `json:"private_key_id"`
	}
	if err := json.Unmarshal(credBody, &cred); err != nil {
		t.Fatalf("decode credentials: %v body=%s", err, credBody)
	}
	if cred.Type != "service_account" || cred.ClientEmail != email || cred.PrivateKeyID != seedKeyID {
		t.Errorf("credentials = %+v", cred)
	}
	disp := credResp.Header.Get("Content-Disposition")
	if !strings.Contains(disp, ".json") || !strings.Contains(disp, seedKeyID) {
		t.Errorf("content-disposition = %q", disp)
	}
	// Write paths: create key, then delete key, account; cascade visible.
	resp, body = doJSON(t, http.MethodPost, api+"/keys?account="+url.QueryEscape(email), map[string]any{})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("api create key: %d %s", resp.StatusCode, body)
	}
	var createdKey struct {
		KeyID string `json:"keyId"`
	}
	if err := json.Unmarshal(body, &createdKey); err != nil || createdKey.KeyID == "" {
		t.Fatalf("api create key body=%s err=%v", body, err)
	}
	var afterCreate struct {
		Keys []struct {
			KeyID string `json:"keyId"`
		} `json:"keys"`
	}
	resp, body = doJSON(t, http.MethodGet, api+"/keys?account="+url.QueryEscape(email), nil)
	_ = json.Unmarshal(body, &afterCreate)
	found := false
	for _, k := range afterCreate.Keys {
		if k.KeyID == createdKey.KeyID {
			found = true
		}
	}
	if !found {
		t.Errorf("created key %s not listed after create: %s", createdKey.KeyID, body)
	}
	resp, body = doJSON(t, http.MethodDelete, api+"/keys?account="+url.QueryEscape(email)+"&key="+url.QueryEscape(createdKey.KeyID), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("api delete key: %d %s", resp.StatusCode, body)
	}
	// Wrong method on the accounts endpoint → 405; empty accountId → 400.
	resp, _ = doJSON(t, http.MethodPut, api+"/accounts", map[string]any{})
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("accounts PUT status = %d want 405", resp.StatusCode)
	}
	resp, body = doJSON(t, http.MethodPost, api+"/accounts", map[string]any{"accountId": ""})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("create empty accountId status = %d want 400 body=%s", resp.StatusCode, body)
	}
	// Duplicate account → 409 and the message names the account.
	resp, body = doJSON(t, http.MethodPost, api+"/accounts", map[string]any{
		"accountId": "console-sa",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("duplicate create status = %d want 409 body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), email) {
		t.Errorf("409 message %q does not name the account", body)
	}

	// Delete the account; the cascade and the 404 on repeat are visible.
	resp, body = doJSON(t, http.MethodDelete, api+"/accounts?email="+url.QueryEscape(email), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("api delete account: %d %s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodGet, api+"/accounts", nil)
	if strings.Contains(string(body), email) {
		t.Errorf("account %s still listed after delete: %s", email, body)
	}
	resp, _ = doJSON(t, http.MethodGet, api+"/keys?account="+url.QueryEscape(email), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("keys after cascade status = %d want 404", resp.StatusCode)
	}
	resp, body = doJSON(t, http.MethodDelete, api+"/accounts?email="+url.QueryEscape(email), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("second delete status = %d want 404 body=%s", resp.StatusCode, body)
	}
}

// bigtableConsoleHost returns the host of the emulator that
// bigtableClients dialed. bigtableClients sets BIGTABLE_EMULATOR_HOST
// for the test, so the console API can hit the same instance the SDK
// seeded.
func bigtableConsoleHost(t *testing.T) string {
	t.Helper()
	host := os.Getenv("BIGTABLE_EMULATOR_HOST")
	if host == "" {
		t.Fatal("BIGTABLE_EMULATOR_HOST not set; call bigtableClients first")
	}
	return host
}

// bigtableGet fetches one URL and returns the response with its body
// already read. The status code stays valid after the body is closed.
func bigtableGet(t *testing.T, url string) (*http.Response, []byte) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("get %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	return resp, body
}

// TestConsoleBigtableAPI seeds a table through the real Go admin and
// data SDKs over BIGTABLE_EMULATOR_HOST, then verifies the console page
// and the console API reflect the seeded table, family and row.
func TestConsoleBigtableAPI(t *testing.T) {
	data, admin := bigtableClients(t)
	base := "http://" + bigtableConsoleHost(t)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Seed: one table with one family that carries an explicit value
	// type and a GC policy, then one row with an explicit-timestamp
	// cell and a printable-text cell.
	conf := &bigtable.TableConf{
		TableID: "console-t",
		ColumnFamilies: map[string]bigtable.Family{
			"cf": {
				ValueType: bigtable.StringType{},
				GCPolicy:  bigtable.MaxVersionsPolicy(3),
			},
		},
	}
	if err := admin.CreateTableFromConf(ctx, conf); err != nil {
		t.Fatalf("CreateTableWithConfig(console-t): %v", err)
	}
	tbl := data.Open("console-t")
	mut := bigtable.NewMutation()
	mut.Set("cf", "qual-ts", 1_700_000_000_000_000, []byte("v-ts"))
	mut.Set("cf", "qual-text", bigtable.ServerTime, []byte("hello console"))
	if err := tbl.Apply(ctx, "row1", mut); err != nil {
		t.Fatalf("Apply row1: %v", err)
	}

	fullName := "projects/testproj/instances/testinst/tables/console-t"

	// Page: 200 and the seeded identifiers in the HTML body.
	resp, body := bigtableGet(t, base+"/console/bigtable")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", resp.StatusCode)
	}
	for _, want := range []string{"console-t", "cf", "row1", "hello console"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("page body missing %q", want)
		}
	}

	// Bootstrap script: the page embeds its first-load data as JSON in
	// a script tag. json.Marshal escapes <, > and & as \u003c etc., so
	// decode the payload and compare the decoded strings, not the raw
	// body text.
	const bootOpen = `<script type="application/json" id="bigtable-bootstrap">`
	const bootClose = `</script>`
	start := strings.Index(string(body), bootOpen)
	if start < 0 {
		t.Fatalf("page body missing %q", bootOpen)
	}
	payload := string(body[start+len(bootOpen):])
	end := strings.Index(payload, bootClose)
	if end < 0 {
		t.Fatalf("page body missing %q after %q", bootClose, bootOpen)
	}
	payload = payload[:end]
	var boot struct {
		Tables []struct {
			Name     string `json:"name"`
			ID       string `json:"id"`
			Rows     int    `json:"rows"`
			Families []struct {
				ID        string `json:"id"`
				ValueType string `json:"valueType"`
				GcRule    string `json:"gcRule"`
			} `json:"families"`
		} `json:"tables"`
		Rows []struct {
			Key      string `json:"key"`
			Families []struct {
				Cells []struct {
					Value string `json:"value"`
				} `json:"cells"`
			} `json:"families"`
		} `json:"rows"`
	}
	if err := json.Unmarshal([]byte(payload), &boot); err != nil {
		t.Fatalf("decode bootstrap: %v (%s)", err, payload)
	}
	if len(boot.Tables) != 1 {
		t.Fatalf("bootstrap tables = %d, want 1 (%s)", len(boot.Tables), payload)
	}
	bt := boot.Tables[0]
	if bt.Name != fullName {
		t.Errorf("bootstrap table name = %q, want %q", bt.Name, fullName)
	}
	if len(bt.Families) != 1 {
		t.Fatalf("bootstrap families = %d, want 1 (%s)", len(bt.Families), payload)
	}
	bf := bt.Families[0]
	if bf.ID != "cf" {
		t.Errorf("bootstrap family id = %q, want cf", bf.ID)
	}
	if bf.ValueType != "STRING" {
		t.Errorf("bootstrap family valueType = %q, want STRING", bf.ValueType)
	}
	if bf.GcRule != "versions > 3" {
		t.Errorf("bootstrap family gcRule = %q, want %q", bf.GcRule, "versions > 3")
	}
	var bootRow, bootHello bool
	for _, br := range boot.Rows {
		if br.Key != "row1" {
			continue
		}
		bootRow = true
		for _, f := range br.Families {
			for _, c := range f.Cells {
				if c.Value == "hello console" {
					bootHello = true
				}
			}
		}
	}
	if !bootRow {
		t.Errorf("bootstrap rows missing key row1 (%s)", payload)
	}
	if !bootHello {
		t.Errorf("bootstrap row row1 missing cell value %q (%s)", "hello console", payload)
	}

	// Tables endpoint: the seeded table with its family config.
	resp, body = bigtableGet(t, base+"/console/api/bigtable/tables")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tables status = %d: %s", resp.StatusCode, body)
	}
	var tablesOut struct {
		Tables []struct {
			Name     string `json:"name"`
			ID       string `json:"id"`
			Rows     int    `json:"rows"`
			Families []struct {
				ID        string `json:"id"`
				ValueType string `json:"valueType"`
				GcRule    string `json:"gcRule"`
			} `json:"families"`
		} `json:"tables"`
	}
	if err := json.Unmarshal(body, &tablesOut); err != nil {
		t.Fatalf("decode tables: %v (%s)", err, body)
	}
	if len(tablesOut.Tables) != 1 {
		t.Fatalf("tables = %d, want 1 (%s)", len(tablesOut.Tables), body)
	}
	tb := tablesOut.Tables[0]
	if tb.Name != fullName {
		t.Errorf("table name = %q, want %q", tb.Name, fullName)
	}
	if tb.ID != "console-t" {
		t.Errorf("table id = %q, want console-t", tb.ID)
	}
	if tb.Rows != 1 {
		t.Errorf("table rows = %d, want 1", tb.Rows)
	}
	if len(tb.Families) != 1 {
		t.Fatalf("families = %d, want 1 (%s)", len(tb.Families), body)
	}
	fam := tb.Families[0]
	if fam.ID != "cf" {
		t.Errorf("family id = %q, want cf", fam.ID)
	}
	if fam.ValueType != "STRING" {
		t.Errorf("family valueType = %q, want STRING", fam.ValueType)
	}
	if fam.GcRule == "" {
		t.Errorf("family gcRule is empty, want the seeded policy")
	}

	// Rows endpoint: the seeded row with timestamp, text and cell count.
	resp, body = bigtableGet(t, base+"/console/api/bigtable/rows?table="+fullName)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rows status = %d: %s", resp.StatusCode, body)
	}
	var rowsOut struct {
		Rows []struct {
			Key       string `json:"key"`
			CellCount int    `json:"cellCount"`
			Families  []struct {
				Cells []struct {
					Qualifier string `json:"qualifier"`
					Ts        int64  `json:"ts"`
					Value     string `json:"value"`
				} `json:"cells"`
			} `json:"families"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(body, &rowsOut); err != nil {
		t.Fatalf("decode rows: %v (%s)", err, body)
	}
	if len(rowsOut.Rows) != 1 {
		t.Fatalf("rows = %d, want 1 (%s)", len(rowsOut.Rows), body)
	}
	row := rowsOut.Rows[0]
	if row.Key != "row1" {
		t.Errorf("row key = %q, want row1", row.Key)
	}
	if row.CellCount != 2 {
		t.Errorf("cellCount = %d, want 2", row.CellCount)
	}
	var sawTs, sawText bool
	for _, f := range row.Families {
		for _, c := range f.Cells {
			if c.Ts == 1_700_000_000_000_000 {
				sawTs = true
			}
			if c.Value == "hello console" {
				sawText = true
			}
		}
	}
	if !sawTs {
		t.Errorf("no cell with seeded timestamp 1700000000000000 (%s)", body)
	}
	if !sawText {
		t.Errorf("no cell with text %q (%s)", "hello console", body)
	}

	// limit=1 returns exactly one row.
	resp, body = bigtableGet(t, base+"/console/api/bigtable/rows?table="+fullName+"&limit=1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rows limit=1 status = %d: %s", resp.StatusCode, body)
	}
	var limited struct {
		Rows []struct {
			Key string `json:"key"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(body, &limited); err != nil {
		t.Fatalf("decode limited rows: %v (%s)", err, body)
	}
	if len(limited.Rows) != 1 || limited.Rows[0].Key != "row1" {
		t.Errorf("limit=1 rows = %s, want exactly row1", body)
	}

	// Unknown table: 404 with a GCP-style error body.
	resp, body = bigtableGet(t, base+"/console/api/bigtable/rows?table=projects/testproj/instances/testinst/tables/unknown-t")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown table status = %d, want 404", resp.StatusCode)
	}
	var errOut struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &errOut); err != nil {
		t.Errorf("decode unknown-table error: %v (%s)", err, body)
	} else {
		if errOut.Error.Code != http.StatusNotFound {
			t.Errorf("error.code = %d, want 404", errOut.Error.Code)
		}
		if errOut.Error.Message == "" {
			t.Errorf("error.message is empty")
		}
	}

	// Missing table param and limit=0 are client errors.
	if resp, _ := bigtableGet(t, base+"/console/api/bigtable/rows"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("missing table status = %d, want 400", resp.StatusCode)
	}
	if resp, _ := bigtableGet(t, base+"/console/api/bigtable/rows?table="+fullName+"&limit=0"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("limit=0 status = %d, want 400", resp.StatusCode)
	}

	// Fresh emulator: the page renders the empty-state note and the
	// tables endpoint returns an empty list.
	t.Run("fresh", func(t *testing.T) {
		fresh := testutil.Start(t)
		resp, body := bigtableGet(t, fresh.URL("/console/bigtable"))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("fresh page status = %d", resp.StatusCode)
		}
		if !strings.Contains(string(body), "No tables yet") {
			t.Errorf("fresh page body missing \"No tables yet\"")
		}
		resp, body = bigtableGet(t, fresh.URL("/console/api/bigtable/tables"))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("fresh tables status = %d: %s", resp.StatusCode, body)
		}
		var freshOut struct {
			Tables []map[string]any `json:"tables"`
		}
		if err := json.Unmarshal(body, &freshOut); err != nil {
			t.Fatalf("decode fresh tables: %v (%s)", err, body)
		}
		if len(freshOut.Tables) != 0 {
			t.Errorf("fresh tables = %s, want []", body)
		}
	})
}

// TestConsoleBigtableRestoreOrder verifies that a restored table keeps a
// family order counter past its copied families: a family created after
// the restore must be last in the console bootstrap, not collide with a
// restored family's order.
func TestConsoleBigtableRestoreOrder(t *testing.T) {
	_, admin := bigtableClients(t)
	base := "http://" + bigtableConsoleHost(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	conf := &bigtable.TableConf{
		TableID: "restore-order",
		ColumnFamilies: map[string]bigtable.Family{
			"f1": {},
			"f2": {},
		},
	}
	if err := admin.CreateTableFromConf(ctx, conf); err != nil {
		t.Fatalf("CreateTableFromConf: %v", err)
	}
	if err := admin.CreateBackup(ctx, "restore-order", "cluster-order", "bkp-order", time.Now().Add(48*time.Hour)); err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	if err := admin.RestoreTable(ctx, "restored-order", "cluster-order", "bkp-order"); err != nil {
		t.Fatalf("RestoreTable: %v", err)
	}
	if err := admin.CreateColumnFamily(ctx, "restored-order", "f3"); err != nil {
		t.Fatalf("CreateColumnFamily(f3): %v", err)
	}

	resp, body := bigtableGet(t, base+"/console/bigtable")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", resp.StatusCode)
	}
	const bootOpen = `<script type="application/json" id="bigtable-bootstrap">`
	const bootClose = `</script>`
	start := strings.Index(string(body), bootOpen)
	if start < 0 {
		t.Fatalf("page body missing %q", bootOpen)
	}
	payload := string(body[start+len(bootOpen):])
	end := strings.Index(payload, bootClose)
	if end < 0 {
		t.Fatalf("page body missing %q after %q", bootClose, bootOpen)
	}
	payload = payload[:end]
	var boot struct {
		Tables []struct {
			Name     string `json:"name"`
			Families []struct {
				ID    string `json:"id"`
				Order uint64 `json:"order"`
			} `json:"families"`
		} `json:"tables"`
	}
	if err := json.Unmarshal([]byte(payload), &boot); err != nil {
		t.Fatalf("decode bootstrap: %v (%s)", err, payload)
	}
	fullName := "projects/testproj/instances/testinst/tables/restored-order"
	var families []struct {
		ID    string
		Order uint64
	}
	found := false
	for _, tb := range boot.Tables {
		if tb.Name != fullName {
			continue
		}
		found = true
		for _, f := range tb.Families {
			families = append(families, struct {
				ID    string
				Order uint64
			}{f.ID, f.Order})
		}
	}
	if !found {
		t.Fatalf("bootstrap missing restored table %q (%s)", fullName, payload)
	}
	if len(families) != 3 {
		t.Fatalf("restored table families = %d, want 3 (%s)", len(families), payload)
	}
	seen := map[uint64]string{}
	for _, f := range families {
		if prev, ok := seen[f.Order]; ok {
			t.Errorf("families %q and %q share order %d", prev, f.ID, f.Order)
		}
		seen[f.Order] = f.ID
	}
	if families[len(families)-1].ID != "f3" {
		t.Errorf("last family = %q, want f3 (%v)", families[len(families)-1].ID, families)
	}
}

// TestConsoleSpannerAPI seeds a database and tables through the real
// Spanner admin and data SDKs, creates a session over raw gRPC, then
// verifies the console page chrome and each /console/api/spanner endpoint.
func TestConsoleSpannerAPI(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	createSpannerDatabase(t, admin)
	client := newSpannerClient(t, em)

	ctx, cancel := contextWithTimeout(t)
	defer cancel()

	// Second table via UpdateDatabaseDdl, waiting for the LRO.
	op, err := admin.UpdateDatabaseDdl(ctx, &adminpb.UpdateDatabaseDdlRequest{
		Database: spannerDB,
		Statements: []string{`CREATE TABLE performers (
			performerId INT64 NOT NULL,
			name STRING(1024)
		) PRIMARY KEY (performerId)`},
	})
	if err != nil {
		t.Fatalf("UpdateDatabaseDdl: %v", err)
	}
	if err := op.Wait(ctx); err != nil {
		t.Fatalf("UpdateDatabaseDdl wait: %v", err)
	}

	// Seed rows through the real data path so a row count is assertable.
	if _, err := client.Apply(ctx, []*spanner.Mutation{
		spanner.Insert("songs", []string{"songId", "title"}, []any{int64(1), "Song One"}),
		spanner.Insert("songs", []string{"songId", "title"}, []any{int64(2), "Song Two"}),
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// Session via the raw gRPC CreateSession pattern.
	conn := dialGRPC(t, em)
	srpc := sppb.NewSpannerClient(conn)
	sess, err := srpc.CreateSession(ctx, &sppb.CreateSessionRequest{Database: spannerDB})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Page chrome: server HTML carries title and headings; data parity is
	// checked on the API endpoints below.
	page, err := http.Get(em.URL("/console/spanner"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	html := string(pageBody)
	if !strings.Contains(html, "<title>Spanner") || !strings.Contains(html, "Databases") {
		t.Errorf("page body missing Spanner chrome:\n%s", html)
	}

	// Databases endpoint: seeded database with exact counts. CreateDatabase
	// records only the extra statements (the songs CREATE), and
	// UpdateDatabaseDdl adds the performers CREATE → exactly 2.
	resp, body := doJSON(t, http.MethodGet, em.URL("/console/api/spanner/databases"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("databases: %d %s", resp.StatusCode, body)
	}
	var dbs struct {
		Databases []struct {
			Name          string `json:"name"`
			ID            string `json:"id"`
			Tables        int    `json:"tables"`
			DDLStatements int    `json:"ddlStatements"`
		} `json:"databases"`
	}
	if err := json.Unmarshal(body, &dbs); err != nil {
		t.Fatalf("decode databases: %v body=%s", err, body)
	}
	if len(dbs.Databases) != 1 {
		t.Fatalf("databases = %d, want 1: %s", len(dbs.Databases), body)
	}
	db := dbs.Databases[0]
	if db.Name != spannerDB || db.ID != "local-db" {
		t.Errorf("database = %q/%q, want %q/local-db", db.Name, db.ID, spannerDB)
	}
	if db.Tables != 2 {
		t.Errorf("tables = %d, want 2", db.Tables)
	}
	if db.DDLStatements != 2 {
		t.Errorf("ddlStatements = %d, want 2", db.DDLStatements)
	}

	// Tables endpoint: songs with 2 rows, performers with 0.
	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/spanner/tables?database="+url.QueryEscape(spannerDB)), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tables: %d %s", resp.StatusCode, body)
	}
	var tables struct {
		Tables []struct {
			Name string `json:"name"`
			Rows int    `json:"rows"`
		} `json:"tables"`
	}
	if err := json.Unmarshal(body, &tables); err != nil {
		t.Fatalf("decode tables: %v body=%s", err, body)
	}
	if len(tables.Tables) != 2 {
		t.Fatalf("tables = %d, want 2: %s", len(tables.Tables), body)
	}
	if tables.Tables[0].Name != "performers" || tables.Tables[0].Rows != 0 {
		t.Errorf("tables[0] = %+v, want performers with 0 rows", tables.Tables[0])
	}
	if tables.Tables[1].Name != "songs" || tables.Tables[1].Rows != 2 {
		t.Errorf("tables[1] = %+v, want songs with 2 rows", tables.Tables[1])
	}

	// DDL endpoint: recorded statements in order, songs before performers.
	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/spanner/ddl?database="+url.QueryEscape(spannerDB)), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ddl: %d %s", resp.StatusCode, body)
	}
	var ddl struct {
		Statements []string `json:"statements"`
	}
	if err := json.Unmarshal(body, &ddl); err != nil {
		t.Fatalf("decode ddl: %v body=%s", err, body)
	}
	if len(ddl.Statements) != 2 {
		t.Fatalf("statements = %d, want 2: %s", len(ddl.Statements), body)
	}
	if !strings.Contains(ddl.Statements[0], "CREATE TABLE songs") {
		t.Errorf("statements[0] = %q, want songs CREATE", ddl.Statements[0])
	}
	if !strings.Contains(ddl.Statements[1], "CREATE TABLE performers") {
		t.Errorf("statements[1] = %q, want performers CREATE", ddl.Statements[1])
	}

	// Sessions endpoint: the created session, with the full projection.
	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/spanner/sessions"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sessions: %d %s", resp.StatusCode, body)
	}
	var sessions struct {
		Sessions []struct {
			Name        string `json:"name"`
			Database    string `json:"database"`
			Multiplexed bool   `json:"multiplexed"`
			Created     string `json:"created"`
			LastUsed    string `json:"lastUsed"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(body, &sessions); err != nil {
		t.Fatalf("decode sessions: %v body=%s", err, body)
	}
	var got struct {
		Name        string `json:"name"`
		Database    string `json:"database"`
		Multiplexed bool   `json:"multiplexed"`
		Created     string `json:"created"`
		LastUsed    string `json:"lastUsed"`
	}
	// The SDK client keeps its own pooled sessions, so find ours by name.
	for _, s := range sessions.Sessions {
		if s.Name == sess.GetName() {
			got = s
			break
		}
	}
	if got.Name == "" {
		t.Fatalf("created session %s not in sessions response: %s", sess.GetName(), body)
	}
	if got.Name != sess.GetName() || got.Database != spannerDB || got.Multiplexed {
		t.Errorf("session = %+v, want name %q database %q multiplexed false", got, sess.GetName(), spannerDB)
	}
	for _, field := range []string{got.Created, got.LastUsed} {
		if field == "" {
			t.Error("session created/lastUsed empty")
			continue
		}
		if _, err := time.Parse(time.RFC3339, field); err != nil {
			t.Errorf("timestamp %q not RFC3339: %v", field, err)
		}
	}
}

// TestConsoleSpannerEmpty verifies the fresh-emulator behaviour: the page
// shows the empty note and the API endpoints answer with the empty list,
// the 404 with the exact message, and the 400 without a database param.
func TestConsoleSpannerEmpty(t *testing.T) {
	em := testutil.Start(t)
	nope := "projects/local-project/instances/test/databases/nope"

	page, err := http.Get(em.URL("/console/spanner"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if !strings.Contains(string(pageBody), "No databases yet") {
		t.Errorf("page body missing empty note:\n%s", pageBody)
	}

	resp, body := doJSON(t, http.MethodGet, em.URL("/console/api/spanner/databases"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("databases: %d %s", resp.StatusCode, body)
	}
	var dbs struct {
		Databases []map[string]any `json:"databases"`
	}
	if err := json.Unmarshal(body, &dbs); err != nil {
		t.Fatalf("decode databases: %v body=%s", err, body)
	}
	if len(dbs.Databases) != 0 {
		t.Errorf("databases = %v, want empty", dbs.Databases)
	}

	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/spanner/tables?database="+url.QueryEscape(nope)), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("tables unknown db status = %d want 404 body=%s", resp.StatusCode, body)
	}
	var notFound struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &notFound); err != nil {
		t.Fatalf("decode 404: %v body=%s", err, body)
	}
	if notFound.Error.Code != http.StatusNotFound {
		t.Errorf("404 code = %d, want 404", notFound.Error.Code)
	}
	if notFound.Error.Message != "Database not found: "+nope {
		t.Errorf("404 message = %q, want %q", notFound.Error.Message, "Database not found: "+nope)
	}

	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/spanner/tables"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("tables no param status = %d want 400 body=%s", resp.StatusCode, body)
	}
	var badReq struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &badReq); err != nil {
		t.Fatalf("decode 400: %v body=%s", err, body)
	}
	if badReq.Error.Code != http.StatusBadRequest || badReq.Error.Message != "database required" {
		t.Errorf("400 body = %+v, want code 400 message %q", badReq.Error, "database required")
	}
}

// contextWithTimeout is a small helper so both tests share one timeout shape.
func contextWithTimeout(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), 30*time.Second)
}

// spannerStructList wraps string values in a structpb.ListValue for raw
// gRPC mutations.
func spannerStructList(vals ...string) *structpb.ListValue {
	lv := &structpb.ListValue{}
	for _, v := range vals {
		lv.Values = append(lv.Values, &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: v}})
	}
	return lv
}

// TestConsoleMetadataAPI covers the metadata console API: status reads,
// the access-token read, ID-token signing with default and explicit
// claims, the published JWKS, and the error paths.
func TestConsoleMetadataAPI(t *testing.T) {
	em := testutil.Start(t)
	api := em.URL("/console/api/metadata")
	email := "gcp-local@local-project.iam.gserviceaccount.com"

	// Status: full projection of the identity fields.
	resp, body := doJSON(t, http.MethodGet, api+"/status", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: %d %s", resp.StatusCode, body)
	}
	var status struct {
		Project          string   `json:"project"`
		NumericProjectID string   `json:"numericProjectId"`
		Email            string   `json:"email"`
		Aliases          []string `json:"aliases"`
		Scopes           []string `json:"scopes"`
		Kid              string   `json:"kid"`
	}
	if err := json.Unmarshal(body, &status); err != nil {
		t.Fatalf("decode status: %v body=%s", err, body)
	}
	if status.Project != "local-project" {
		t.Errorf("project = %q, want local-project", status.Project)
	}
	if status.NumericProjectID != "1234567890" {
		t.Errorf("numericProjectId = %q, want 1234567890", status.NumericProjectID)
	}
	if status.Email != email {
		t.Errorf("email = %q, want %q", status.Email, email)
	}
	if len(status.Aliases) != 1 || status.Aliases[0] != "default" {
		t.Errorf("aliases = %v, want [default]", status.Aliases)
	}
	if len(status.Scopes) == 0 || status.Scopes[0] != "https://www.googleapis.com/auth/cloud-platform" {
		t.Errorf("scopes = %v, want cloud-platform", status.Scopes)
	}
	if status.Kid != "gcp-local-key-1" {
		t.Errorf("kid = %q, want gcp-local-key-1", status.Kid)
	}

	// Access token: stable bearer token with a one-hour TTL.
	resp, body = doJSON(t, http.MethodGet, api+"/token", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("token: %d %s", resp.StatusCode, body)
	}
	var tok struct {
		AccessToken string `json:"accessToken"`
		ExpiresIn   int    `json:"expiresIn"`
		TokenType   string `json:"tokenType"`
	}
	if err := json.Unmarshal(body, &tok); err != nil {
		t.Fatalf("decode token: %v body=%s", err, body)
	}
	if tok.AccessToken != "gcp-local-access-token" {
		t.Errorf("accessToken = %q, want gcp-local-access-token", tok.AccessToken)
	}
	if tok.ExpiresIn != 3600 {
		t.Errorf("expiresIn = %d, want 3600", tok.ExpiresIn)
	}
	if tok.TokenType != "Bearer" {
		t.Errorf("tokenType = %q, want Bearer", tok.TokenType)
	}

	// ID token with defaults: the header is a JWT header, and the claims
	// carry the default sub and the service-account email.
	resp, body = doJSON(t, http.MethodPost, api+"/id-token", map[string]any{
		"audience": "https://target/",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("id-token: %d %s", resp.StatusCode, body)
	}
	var idt struct {
		Token  string         `json:"token"`
		Claims map[string]any `json:"claims"`
	}
	if err := json.Unmarshal(body, &idt); err != nil {
		t.Fatalf("decode id-token: %v body=%s", err, body)
	}
	parts := strings.Split(idt.Token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts, want 3: %s", len(parts), idt.Token)
	}
	hdr, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("decode jwt header: %v", err)
	}
	var jwtHeader map[string]any
	if err := json.Unmarshal(hdr, &jwtHeader); err != nil {
		t.Fatalf("decode jwt header json: %v (%s)", err, hdr)
	}
	if jwtHeader["alg"] != "RS256" || jwtHeader["typ"] != "JWT" || jwtHeader["kid"] != "gcp-local-key-1" {
		t.Errorf("jwt header = %v, want RS256/JWT/gcp-local-key-1", jwtHeader)
	}
	if idt.Claims["iss"] != "gcp-local" {
		t.Errorf("iss = %v, want gcp-local", idt.Claims["iss"])
	}
	if idt.Claims["aud"] != "https://target/" {
		t.Errorf("aud = %v, want https://target/", idt.Claims["aud"])
	}
	if idt.Claims["sub"] != "000000000000000000000" {
		t.Errorf("sub = %v, want default 000000000000000000000", idt.Claims["sub"])
	}
	if idt.Claims["email"] != email {
		t.Errorf("email = %v, want %q", idt.Claims["email"], email)
	}
	exp, _ := idt.Claims["exp"].(float64)
	iat, _ := idt.Claims["iat"].(float64)
	if exp == 0 || iat == 0 || exp != iat+3600 {
		t.Errorf("exp/iat = %v/%v, want exp = iat + 3600", idt.Claims["exp"], idt.Claims["iat"])
	}
	// The returned claims must decode from the returned token itself.
	if got := decodeJWTClaims(t, idt.Token); got["aud"] != "https://target/" {
		t.Errorf("token claims aud = %v, want https://target/", got["aud"])
	}

	// Explicit sub and email round-trip into the claims exactly.
	resp, body = doJSON(t, http.MethodPost, api+"/id-token", map[string]any{
		"audience": "https://target/",
		"sub":      "my-sub-123",
		"email":    "someone@example.com",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("id-token explicit: %d %s", resp.StatusCode, body)
	}
	var idt2 struct {
		Claims map[string]any `json:"claims"`
	}
	if err := json.Unmarshal(body, &idt2); err != nil {
		t.Fatalf("decode id-token explicit: %v body=%s", err, body)
	}
	if idt2.Claims["sub"] != "my-sub-123" {
		t.Errorf("sub = %v, want my-sub-123", idt2.Claims["sub"])
	}
	if idt2.Claims["email"] != "someone@example.com" {
		t.Errorf("email = %v, want someone@example.com", idt2.Claims["email"])
	}

	// JWKS: one RSA/RS256 key with the fixed kid; the modulus is a
	// 2048-bit RSA modulus and the exponent is 65537.
	resp, body = doJSON(t, http.MethodGet, api+"/jwks", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("jwks: %d %s", resp.StatusCode, body)
	}
	var jwks struct {
		Keys []struct {
			Kty string `json:"kty"`
			Alg string `json:"alg"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(body, &jwks); err != nil {
		t.Fatalf("decode jwks: %v body=%s", err, body)
	}
	if len(jwks.Keys) != 1 {
		t.Fatalf("keys = %d, want 1: %s", len(jwks.Keys), body)
	}
	k := jwks.Keys[0]
	if k.Kty != "RSA" || k.Alg != "RS256" || k.Kid != "gcp-local-key-1" {
		t.Errorf("key = %+v, want RSA/RS256/gcp-local-key-1", k)
	}
	nb, err := base64.RawURLEncoding.DecodeString(k.N)
	if err != nil {
		t.Fatalf("decode n: %v", err)
	}
	n := new(big.Int).SetBytes(nb)
	if n.BitLen() != 2048 {
		t.Errorf("modulus bitlen = %d, want 2048", n.BitLen())
	}
	eb, err := base64.RawURLEncoding.DecodeString(k.E)
	if err != nil {
		t.Fatalf("decode e: %v", err)
	}
	if new(big.Int).SetBytes(eb).Int64() != 65537 {
		t.Errorf("exponent = %d, want 65537", new(big.Int).SetBytes(eb).Int64())
	}

	// Errors: empty audience, malformed body, wrong method, unknown path.
	resp, body = doJSON(t, http.MethodPost, api+"/id-token", map[string]any{"audience": ""})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty audience status = %d want 400 body=%s", resp.StatusCode, body)
	}
	var errBody struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatalf("decode 400: %v body=%s", err, body)
	}
	if errBody.Error.Code != http.StatusBadRequest {
		t.Errorf("400 code = %d, want 400", errBody.Error.Code)
	}
	if errBody.Error.Message != "non-empty audience parameter required" {
		t.Errorf("400 message = %q, want %q", errBody.Error.Message, "non-empty audience parameter required")
	}

	req, _ := http.NewRequest(http.MethodPost, api+"/id-token", strings.NewReader("{not json"))
	req.Header.Set("Content-Type", "application/json")
	badResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("bad body: %v", err)
	}
	badBody, _ := io.ReadAll(badResp.Body)
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Errorf("malformed body status = %d want 400", badResp.StatusCode)
	}
	var badErr struct {
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(badBody, &badErr); err != nil {
		t.Fatalf("decode malformed-body 400: %v body=%s", err, badBody)
	}
	if badErr.Error.Code != http.StatusBadRequest {
		t.Errorf("malformed body 400 code = %d, want 400", badErr.Error.Code)
	}

	resp, _ = doJSON(t, http.MethodGet, api+"/id-token", nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET id-token status = %d want 405", resp.StatusCode)
	}

	resp, body = doJSON(t, http.MethodGet, api+"/nope", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown subpath status = %d want 404 body=%s", resp.StatusCode, body)
	}
	var notFound struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &notFound); err != nil {
		t.Fatalf("decode 404: %v body=%s", err, body)
	}
	if notFound.Error.Code != http.StatusNotFound {
		t.Errorf("404 code = %d, want 404", notFound.Error.Code)
	}
	if notFound.Error.Message == "" {
		t.Errorf("404 message is empty")
	}
}

// TestConsoleMetadataDisabled verifies a config with the metadata
// service off: the page 404s, the sidebar drops the link, and the API
// is gone.
func TestConsoleMetadataDisabled(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "gcp-local.yaml")
	cfgBody := "project: local-project\nstate: memory\nservices:\n  metadata:\n    enabled: false\n"
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o644); err != nil {
		t.Fatal(err)
	}
	em := startWithConfig(t, cfgPath)

	resp, err := http.Get(em.URL("/console/metadata"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("page status = %d want 404", resp.StatusCode)
	}

	resp2, body := doJSON(t, http.MethodGet, em.URL("/console/api/metadata/status"), nil)
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("api status = %d want 404 body=%s", resp2.StatusCode, body)
	}

	// The 404 page renders no sidebar, so the sidebar-drop check must
	// run against the overview page's sidebar nav. The overview's
	// summary table still links every page, so the whole body is not
	// the right place to look for the href.
	overview, err := http.Get(em.URL("/console"))
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	overviewBody, _ := io.ReadAll(overview.Body)
	overview.Body.Close()
	if overview.StatusCode != http.StatusOK {
		t.Fatalf("overview status = %d want 200", overview.StatusCode)
	}
	overviewText := string(overviewBody)
	navStart := strings.Index(overviewText, `<nav class="sidebar">`)
	navEnd := strings.Index(overviewText, "</nav>")
	if navStart < 0 || navEnd < 0 || navEnd < navStart {
		t.Fatalf("sidebar not found in overview body:\n%s", overviewText)
	}
	sidebar := overviewText[navStart:navEnd]
	if strings.Contains(sidebar, `href="/console/metadata"`) {
		t.Errorf("sidebar links /console/metadata:\n%s", sidebar)
	}
}

// TestConsolePubSubCounts exercises GET /console/api/pubsub/counts across
// the pull/ack lifecycle against the real REST surface, and cross-checks
// the counts with the peek rows at every step.
func TestConsolePubSubCounts(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v1/projects/local-project"
	topicName := "projects/local-project/topics/console-counts-t"
	subName := "projects/local-project/subscriptions/console-counts-s"

	if r, b := doJSON(t, http.MethodPut, base+"/topics/console-counts-t", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("topic: %d %s", r.StatusCode, b)
	}
	if r, b := doJSON(t, http.MethodPut, base+"/subscriptions/console-counts-s", map[string]any{
		"topic": topicName,
	}); r.StatusCode != http.StatusOK {
		t.Fatalf("sub: %d %s", r.StatusCode, b)
	}

	type countsEntry struct {
		Subscription string `json:"subscription"`
		Topic        string `json:"topic"`
		Queued       int    `json:"queued"`
		Inflight     int    `json:"inflight"`
	}
	countsFor := func() []countsEntry {
		t.Helper()
		resp, err := http.Get(em.URL("/console/api/pubsub/counts?topic=" + url.QueryEscape(topicName)))
		if err != nil {
			t.Fatalf("counts: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("counts status = %d body=%s", resp.StatusCode, body)
		}
		var out struct {
			Counts []countsEntry `json:"counts"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode counts: %v body=%s", err, body)
		}
		return out.Counts
	}
	entryFor := func(counts []countsEntry, name string) countsEntry {
		t.Helper()
		for _, c := range counts {
			if c.Subscription == name {
				return c
			}
		}
		t.Fatalf("no count entry for %s: %+v", name, counts)
		return countsEntry{}
	}

	type peekRow struct {
		MessageID string `json:"messageId"`
		Inflight  bool   `json:"inflight"`
	}
	peekRows := func() []peekRow {
		t.Helper()
		resp, err := http.Get(em.URL("/console/api/pubsub/peek?subscription=" + url.QueryEscape(subName) + "&limit=20"))
		if err != nil {
			t.Fatalf("peek: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("peek status = %d body=%s", resp.StatusCode, body)
		}
		var out struct {
			Messages []peekRow `json:"messages"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode peek: %v body=%s", err, body)
		}
		return out.Messages
	}
	inflightRows := func(rows []peekRow) int {
		n := 0
		for _, r := range rows {
			if r.Inflight {
				n++
			}
		}
		return n
	}
	assertCountsAgree := func(counts []countsEntry, rows []peekRow) {
		t.Helper()
		e := entryFor(counts, subName)
		if e.Queued != len(rows) || e.Inflight != inflightRows(rows) {
			t.Errorf("counts %d/%d disagree with peek rows %d (inflight %d)",
				e.Queued, e.Inflight, len(rows), inflightRows(rows))
		}
	}

	// Fresh subscription: queued=0, inflight=0.
	counts := countsFor()
	if len(counts) != 1 {
		t.Fatalf("counts = %+v, want 1 entry", counts)
	}
	e := entryFor(counts, subName)
	if e.Topic != topicName {
		t.Errorf("topic = %q, want %q", e.Topic, topicName)
	}
	if e.Queued != 0 || e.Inflight != 0 {
		t.Errorf("fresh entry = queued %d inflight %d, want 0/0", e.Queued, e.Inflight)
	}
	assertCountsAgree(counts, peekRows())

	// Publish one message.
	msgData := base64.StdEncoding.EncodeToString([]byte("counts-msg"))
	resp, b := doJSON(t, http.MethodPost, base+"/topics/console-counts-t:publish", map[string]any{
		"messages": []map[string]any{{"data": msgData}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("publish: %d %s", resp.StatusCode, b)
	}
	var pubResp struct {
		MessageIDs []string `json:"messageIds"`
	}
	if err := json.Unmarshal(b, &pubResp); err != nil {
		t.Fatalf("decode publish: %v body=%s", err, b)
	}
	if len(pubResp.MessageIDs) != 1 {
		t.Fatalf("publish returned %d message IDs, want 1", len(pubResp.MessageIDs))
	}

	counts = countsFor()
	e = entryFor(counts, subName)
	if e.Queued != 1 || e.Inflight != 0 {
		t.Errorf("after publish entry = queued %d inflight %d, want 1/0", e.Queued, e.Inflight)
	}
	assertCountsAgree(counts, peekRows())

	// Pull through the REST surface: message becomes inflight.
	pullRespRaw, pb := doJSON(t, http.MethodPost, base+"/subscriptions/console-counts-s:pull", map[string]any{
		"maxMessages":       1,
		"returnImmediately": true,
	})
	if pullRespRaw.StatusCode != http.StatusOK {
		t.Fatalf("pull: %d %s", pullRespRaw.StatusCode, pb)
	}
	var pullResp struct {
		ReceivedMessages []struct {
			AckID string `json:"ackId"`
		} `json:"receivedMessages"`
	}
	if err := json.Unmarshal(pb, &pullResp); err != nil {
		t.Fatalf("decode pull: %v body=%s", err, pb)
	}
	if len(pullResp.ReceivedMessages) != 1 {
		t.Fatalf("pull returned %d messages, want 1", len(pullResp.ReceivedMessages))
	}
	ackID := pullResp.ReceivedMessages[0].AckID
	if ackID == "" {
		t.Fatalf("pull returned empty ackId: %s", pb)
	}

	counts = countsFor()
	e = entryFor(counts, subName)
	if e.Queued != 1 || e.Inflight != 1 {
		t.Errorf("after pull entry = queued %d inflight %d, want 1/1", e.Queued, e.Inflight)
	}
	assertCountsAgree(counts, peekRows())

	// Ack right after pull.
	ackResp, ab := doJSON(t, http.MethodPost, base+"/subscriptions/console-counts-s:acknowledge", map[string]any{
		"ackIds": []string{ackID},
	})
	if ackResp.StatusCode != http.StatusOK {
		t.Fatalf("ack: %d %s", ackResp.StatusCode, ab)
	}

	counts = countsFor()
	e = entryFor(counts, subName)
	if e.Queued != 0 || e.Inflight != 0 {
		t.Errorf("after ack entry = queued %d inflight %d, want 0/0", e.Queued, e.Inflight)
	}
	assertCountsAgree(counts, peekRows())

	// Missing topic param → 400 with a GCP-style error body.
	respMissing, missingBody := doJSON(t, http.MethodGet, em.URL("/console/api/pubsub/counts"), nil)
	if respMissing.StatusCode != http.StatusBadRequest {
		t.Errorf("counts without topic status = %d, want 400 body=%s", respMissing.StatusCode, missingBody)
	}
	var missingErr struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(missingBody, &missingErr); err != nil {
		t.Errorf("decode 400 body: %v body=%s", err, missingBody)
	} else if missingErr.Error.Code != 400 || missingErr.Error.Message != "topic required" {
		t.Errorf("400 body = %s, want code 400 message \"topic required\"", missingBody)
	}

	// Topic with no subscriptions → 200 with an empty counts list.
	if r, b := doJSON(t, http.MethodPut, base+"/topics/console-counts-empty-t", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("empty topic: %d %s", r.StatusCode, b)
	}
	respEmpty, err := http.Get(em.URL("/console/api/pubsub/counts?topic=" + url.QueryEscape("projects/local-project/topics/console-counts-empty-t")))
	if err != nil {
		t.Fatalf("counts empty topic: %v", err)
	}
	defer respEmpty.Body.Close()
	emptyBody, _ := io.ReadAll(respEmpty.Body)
	if respEmpty.StatusCode != http.StatusOK {
		t.Fatalf("counts empty topic status = %d body=%s", respEmpty.StatusCode, emptyBody)
	}
	var emptyOut struct {
		Counts []countsEntry `json:"counts"`
	}
	if err := json.Unmarshal(emptyBody, &emptyOut); err != nil {
		t.Fatalf("decode empty counts: %v body=%s", err, emptyBody)
	}
	if len(emptyOut.Counts) != 0 {
		t.Errorf("counts for topic with no subscriptions = %+v, want []", emptyOut.Counts)
	}

	// The Pub/Sub page renders and embeds the counts-line JS.
	page, err := http.Get(em.URL("/console/pubsub"))
	if err != nil {
		t.Fatalf("pubsub page: %v", err)
	}
	defer page.Body.Close()
	pageBody, _ := io.ReadAll(page.Body)
	if page.StatusCode != http.StatusOK {
		t.Fatalf("pubsub page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("pubsub page content-type = %q", ct)
	}
	pageText := string(pageBody)
	if !strings.Contains(pageText, "/console/api/pubsub/counts") {
		t.Errorf("pubsub page JS lacks the counts endpoint call")
	}
	if !strings.Contains(pageText, "queued") || !strings.Contains(pageText, "inflight") {
		t.Errorf("pubsub page JS lacks the counts-line rendering")
	}
}

// TestConsoleWorkflowsAPI seeds a workflow through the REST surface,
// then verifies the console page and the list/detail/delete API plus the
// error surfaces.
func TestConsoleWorkflowsAPI(t *testing.T) {
	em := testutil.Start(t)
	fullName := "projects/local-project/locations/us-central1/workflows/console-wf"
	source := "main:\n  steps:\n    - init:\n        assign:\n          - x: 1\n"

	// Seed via REST.
	resp, body := doJSON(t, http.MethodPost, em.URL("/v1/projects/local-project/locations/us-central1/workflows?workflowId=console-wf"), map[string]any{
		"sourceContents": source,
		"description":    "console test",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seed create: %d %s", resp.StatusCode, body)
	}

	// List: seeded entry present with state ACTIVE and a revisionId.
	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/workflows/workflows"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	var list struct {
		Workflows []struct {
			Name       string `json:"name"`
			State      string `json:"state"`
			RevisionID string `json:"revisionId"`
		} `json:"workflows"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode list: %v body=%s", err, body)
	}
	var seeded bool
	for _, wf := range list.Workflows {
		if wf.Name != fullName {
			continue
		}
		if wf.State != "ACTIVE" {
			t.Errorf("state = %q, want ACTIVE", wf.State)
		}
		if wf.RevisionID == "" {
			t.Errorf("revisionId empty for %s", fullName)
		}
		seeded = true
	}
	if !seeded {
		t.Fatalf("seeded workflow %s missing from list: %s", fullName, body)
	}

	// Detail: name, state, revisionId and sourceContents round-trip.
	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/workflows/workflow?name="+url.QueryEscape(fullName)), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("detail: %d %s", resp.StatusCode, body)
	}
	var detail struct {
		Name           string `json:"name"`
		State          string `json:"state"`
		RevisionID     string `json:"revisionId"`
		SourceContents string `json:"sourceContents"`
	}
	if err := json.Unmarshal(body, &detail); err != nil {
		t.Fatalf("decode detail: %v body=%s", err, body)
	}
	if detail.Name != fullName {
		t.Errorf("name = %q, want %q", detail.Name, fullName)
	}
	if detail.State != "ACTIVE" {
		t.Errorf("state = %q, want ACTIVE", detail.State)
	}
	if detail.RevisionID == "" {
		t.Errorf("revisionId empty")
	}
	if detail.SourceContents != source {
		t.Errorf("sourceContents = %q, want %q", detail.SourceContents, source)
	}

	// Delete: 200, then the list comes back empty.
	resp, body = doJSON(t, http.MethodDelete, em.URL("/console/api/workflows/workflow?name="+url.QueryEscape(fullName)), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/workflows/workflows"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list after delete: %d %s", resp.StatusCode, body)
	}
	var afterDelete struct {
		Workflows []struct {
			Name string `json:"name"`
		} `json:"workflows"`
	}
	if err := json.Unmarshal(body, &afterDelete); err != nil {
		t.Fatalf("decode list after delete: %v body=%s", err, body)
	}
	if len(afterDelete.Workflows) != 0 {
		t.Errorf("workflows after delete = %s, want empty", body)
	}

	// Errors: unknown name -> 404 GCP-style body; DELETE -> 404;
	// missing name query -> 400.
	unknown := "projects/local-project/locations/us-central1/workflows/never-existed"
	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/workflows/workflow?name="+url.QueryEscape(unknown)), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("detail unknown status = %d, want 404 body=%s", resp.StatusCode, body)
	}
	var notFound struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &notFound); err != nil {
		t.Errorf("decode 404 body: %v body=%s", err, body)
	} else {
		if notFound.Error.Code != http.StatusNotFound {
			t.Errorf("404 code = %d, want 404", notFound.Error.Code)
		}
		if notFound.Error.Message == "" {
			t.Errorf("404 message empty")
		}
	}

	resp, _ = doJSON(t, http.MethodDelete, em.URL("/console/api/workflows/workflow?name="+url.QueryEscape(unknown)), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("delete unknown status = %d, want 404", resp.StatusCode)
	}

	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/workflows/workflow"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("missing name status = %d, want 400 body=%s", resp.StatusCode, body)
	}

	// Page: 200, text/html, and the list + detail column chrome.
	page, err := http.Get(em.URL("/console/workflows"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	pageText := string(pageBody)
	if !strings.Contains(pageText, `id="workflows"`) {
		t.Errorf("page body missing workflows list column")
	}
	if !strings.Contains(pageText, `id="source"`) {
		t.Errorf("page body missing source detail column")
	}
}

// seedConsoleBuild posts a build to the real REST surface and returns its id.
func seedConsoleBuild(t *testing.T, em *testutil.Emulator) string {
	t.Helper()
	resp, body := doJSON(t, http.MethodPost, em.URL("/v1/projects/local-project/builds"), map[string]any{
		"steps": []map[string]any{
			{"name": "golang:1.22", "args": []string{"go", "test"}},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seed build: %d %s", resp.StatusCode, body)
	}
	var op struct {
		Metadata struct {
			Build struct {
				ID string `json:"id"`
			} `json:"build"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(body, &op); err != nil {
		t.Fatalf("decode seed build: %v body=%s", err, body)
	}
	if op.Metadata.Build.ID == "" {
		t.Fatalf("seed build id empty: %s", body)
	}
	return op.Metadata.Build.ID
}

// consoleBuildRows fetches the build rows from the console builds API.
func consoleBuildRows(t *testing.T, em *testutil.Emulator) []map[string]any {
	t.Helper()
	resp, err := http.Get(em.URL("/console/api/cloudbuild/builds"))
	if err != nil {
		t.Fatalf("list builds: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list builds status = %d body=%s", resp.StatusCode, body)
	}
	var out struct {
		Builds []map[string]any `json:"builds"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode builds: %v body=%s", err, body)
	}
	return out.Builds
}

// consoleBuildRow polls until the named build reaches wantStatus.
func consoleBuildRow(t *testing.T, em *testutil.Emulator, id, wantStatus string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		for _, b := range consoleBuildRows(t, em) {
			if b["id"] == id && b["status"] == wantStatus {
				return b
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("build %s never reached %s", id, wantStatus)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestConsoleCloudBuild verifies the Cloud Build console page and the two
// console endpoints: the live builds table and the cancel action.
func TestConsoleCloudBuild(t *testing.T) {
	em := testutil.Start(t)

	t.Run("page", func(t *testing.T) {
		resp, err := http.Get(em.URL("/console/cloudbuild"))
		if err != nil {
			t.Fatalf("get page: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("page status = %d", resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("page content-type = %q", ct)
		}
		body, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(body), "Cloud Build") {
			t.Errorf("page body missing title: %s", body)
		}
		if !strings.Contains(string(body), "/console/api/cloudbuild/builds") {
			t.Errorf("page body missing the builds endpoint call: %s", body)
		}
	})

	t.Run("empty-list", func(t *testing.T) {
		resp, body := doJSON(t, http.MethodGet, em.URL("/console/api/cloudbuild/builds"), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("list status = %d body=%s", resp.StatusCode, body)
		}
		var out struct {
			Builds []map[string]any `json:"builds"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode builds: %v body=%s", err, body)
		}
		if len(out.Builds) != 0 {
			t.Errorf("builds on fresh emulator = %d, want 0", len(out.Builds))
		}
	})

	t.Run("lifecycle", func(t *testing.T) {
		id := seedConsoleBuild(t, em)

		queued := consoleBuildRow(t, em, id, "QUEUED")
		if !hex64.MatchString(id) {
			t.Errorf("id %q: want 64 lowercase hex chars", id)
		}
		if s, _ := queued["createTime"].(string); s == "" {
			t.Errorf("QUEUED row missing createTime: %s", queued)
		}
		if s, _ := queued["timeout"].(string); s == "" {
			t.Errorf("QUEUED row missing timeout: %s", queued)
		}

		working := consoleBuildRow(t, em, id, "WORKING")
		if s, _ := working["startTime"].(string); s == "" {
			t.Errorf("WORKING row missing startTime: %s", working)
		}

		success := consoleBuildRow(t, em, id, "SUCCESS")
		if s, _ := success["finishTime"].(string); s == "" {
			t.Errorf("SUCCESS row missing finishTime: %s", success)
		}
	})

	t.Run("cancel", func(t *testing.T) {
		id := seedConsoleBuild(t, em)

		resp, body := doJSON(t, http.MethodPost, em.URL("/console/api/cloudbuild/builds/"+id+"/cancel"), map[string]any{})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("cancel status = %d body=%s", resp.StatusCode, body)
		}
		var row struct {
			Status     string `json:"status"`
			FinishTime string `json:"finishTime"`
		}
		if err := json.Unmarshal(body, &row); err != nil {
			t.Fatalf("decode cancel row: %v body=%s", err, body)
		}
		if row.Status != "CANCELLED" {
			t.Errorf("cancel status = %q, want CANCELLED: %s", row.Status, body)
		}
		if row.FinishTime == "" {
			t.Errorf("cancel row missing finishTime: %s", body)
		}

		// A second cancel returns 400 with the GCP-style service error body.
		resp, body = doJSON(t, http.MethodPost, em.URL("/console/api/cloudbuild/builds/"+id+"/cancel"), map[string]any{})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("second cancel status = %d body=%s", resp.StatusCode, body)
		}
		var errBody struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &errBody); err != nil {
			t.Fatalf("decode 400 body: %v body=%s", err, body)
		}
		wantMsg := "build projects/local-project/locations/global/builds/" + id + " is already finished and cannot be cancelled"
		if errBody.Error.Code != 400 || errBody.Error.Message != wantMsg {
			t.Errorf("400 body = %s, want code 400 message %q", body, wantMsg)
		}

		// The list still shows the build as CANCELLED.
		final := consoleBuildRow(t, em, id, "CANCELLED")
		if s, _ := final["finishTime"].(string); s == "" {
			t.Errorf("CANCELLED row missing finishTime: %s", final)
		}
	})

	t.Run("unknown-id", func(t *testing.T) {
		unknown := strings.Repeat("a", 64)
		resp, body := doJSON(t, http.MethodPost, em.URL("/console/api/cloudbuild/builds/"+unknown+"/cancel"), map[string]any{})
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("unknown id status = %d body=%s", resp.StatusCode, body)
		}
		var errBody struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &errBody); err != nil {
			t.Fatalf("decode 404 body: %v body=%s", err, body)
		}
		if errBody.Error.Code != 404 || errBody.Error.Message != "build "+unknown+" not found" {
			t.Errorf("404 body = %s, want code 404 message %q", body, "build "+unknown+" not found")
		}
	})
}

// TestConsoleServiceUsageAPI verifies the Service Usage page and the
// three console endpoints it drives. The list and the REST surface share
// one store namespace, so a console round trip and a REST read agree on
// the stored state. 19 rows are expected on a fresh emulator.
func TestConsoleServiceUsageAPI(t *testing.T) {
	em := testutil.Start(t)

	const (
		bqName  = "bigquery.googleapis.com"
		unknown = "nope.googleapis.com"
	)

	strVal := func(row map[string]any, key string) string {
		if row == nil {
			return ""
		}
		if v, ok := row[key].(string); ok {
			return v
		}
		return ""
	}
	// findRow decodes the three-row list shape and returns the row for
	// name, failing the test when it is missing.
	findRow := func(name string) map[string]any {
		t.Helper()
		resp, body := doJSON(t, http.MethodGet, em.URL("/console/api/serviceusage/services"), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("services: %d %s", resp.StatusCode, body)
		}
		var out struct {
			Services []map[string]any `json:"services"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode services: %v body=%s", err, body)
		}
		if len(out.Services) != 19 {
			t.Fatalf("services rows = %d, want 19: %s", len(out.Services), body)
		}
		for _, row := range out.Services {
			if row["name"] == name {
				return row
			}
		}
		t.Fatalf("service %s missing from list: %s", name, body)
		return nil
	}
	// listState reads the same row set. Used to assert the console keeps
	// the stored state through enable/disable round trips.
	listEnabledCount := func() int {
		t.Helper()
		resp, body := doJSON(t, http.MethodGet, em.URL("/console/api/serviceusage/services"), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("services: %d %s", resp.StatusCode, body)
		}
		var out struct {
			Services []map[string]any `json:"services"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode services: %v body=%s", err, body)
		}
		enabled := 0
		for _, row := range out.Services {
			if row["state"] == "ENABLED" {
				enabled++
			}
		}
		return enabled
	}
	// restState reads the REST projection for the service, proving the
	// console write lands on the same store records the REST surface serves.
	restState := func() string {
		t.Helper()
		resp, body := doJSON(t, http.MethodGet, em.URL("/v1/projects/local-project/services/"+bqName), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("REST get: %d %s", resp.StatusCode, body)
		}
		var res struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(body, &res); err != nil {
			t.Fatalf("decode REST body: %v body=%s", err, body)
		}
		return res.State
	}

	t.Run("page", func(t *testing.T) {
		resp, err := http.Get(em.URL("/console/serviceusage"))
		if err != nil {
			t.Fatalf("get page: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("page status = %d", resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("page content-type = %q", ct)
		}
		body, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(body), "Service Usage") {
			t.Errorf("page body missing title: %s", body)
		}
		if !strings.Contains(string(body), "/console/api/serviceusage/services") {
			t.Errorf("page body missing the services endpoint call: %s", body)
		}
		if !strings.Contains(string(body), `<a href="/console/serviceusage"`) {
			t.Errorf("page body missing the sidebar entry: %s", body)
		}
	})

	t.Run("overview", func(t *testing.T) {
		resp, err := http.Get(em.URL("/console"))
		if err != nil {
			t.Fatalf("get overview: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(body), "Service Usage") {
			t.Errorf("overview body missing the Service Usage label: %s", body)
		}
		if !strings.Contains(string(body), `<a href="/console/serviceusage"`) {
			t.Errorf("overview body missing the sidebar entry: %s", body)
		}
		if !strings.Contains(string(body), `<a href="/console/serviceusage">Service Usage</a>`) {
			t.Errorf("overview body missing the overview row link: %s", body)
		}
		if !strings.Contains(string(body), `>Service Usage</a>`) {
			t.Errorf("overview body missing the overview row label: %s", body)
		}
	})

	t.Run("list", func(t *testing.T) {
		resp, body := doJSON(t, http.MethodGet, em.URL("/console/api/serviceusage/services"), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("services: %d %s", resp.StatusCode, body)
		}
		var out struct {
			Services []map[string]any `json:"services"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode services: %v body=%s", err, body)
		}
		if len(out.Services) != 19 {
			t.Errorf("services rows = %d, want 19: %s", len(out.Services), body)
		}
		for _, row := range out.Services {
			if strVal(row, "name") == "" || strVal(row, "title") == "" || strVal(row, "state") == "" {
				t.Errorf("row missing name/title/state: %s", row)
			}
			if row["state"] != "ENABLED" {
				t.Errorf("state = %q for %s, want ENABLED on a fresh emulator", row["state"], row["name"])
			}
		}
		if bq := findRow(bqName); strVal(bq, "title") != "BigQuery API" {
			t.Errorf("bigquery title = %q, want %q", strVal(bq, "title"), "BigQuery API")
		}
	})

	t.Run("enable-enabled", func(t *testing.T) {
		resp, body := doJSON(t, http.MethodPost, em.URL("/console/api/serviceusage/enable?service="+bqName), map[string]any{})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("enable: %d %s", resp.StatusCode, body)
		}
		var row struct {
			Name  string `json:"name"`
			Title string `json:"title"`
			State string `json:"state"`
		}
		if err := json.Unmarshal(body, &row); err != nil {
			t.Fatalf("decode enable row: %v body=%s", err, body)
		}
		if row.Name != bqName || row.State != "ENABLED" || row.Title == "" {
			t.Errorf("enable row = %s, want name %s state ENABLED", body, bqName)
		}
		if got := listEnabledCount(); got != 19 {
			t.Errorf("enabled services after enable = %d, want 19", got)
		}
	})

	t.Run("disable-enable", func(t *testing.T) {
		resp, body := doJSON(t, http.MethodPost, em.URL("/console/api/serviceusage/disable?service="+bqName), map[string]any{})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("disable: %d %s", resp.StatusCode, body)
		}
		var row struct {
			Name  string `json:"name"`
			State string `json:"state"`
		}
		if err := json.Unmarshal(body, &row); err != nil {
			t.Fatalf("decode disable row: %v body=%s", err, body)
		}
		if row.Name != bqName || row.State != "DISABLED" {
			t.Errorf("disable row = %s, want name %s state DISABLED", body, bqName)
		}
		if got := strVal(findRow(bqName), "state"); got != "DISABLED" {
			t.Errorf("list state after disable = %q, want DISABLED", got)
		}
		if got := restState(); got != "DISABLED" {
			t.Errorf("REST state after disable = %q, want DISABLED", got)
		}

		resp, body = doJSON(t, http.MethodPost, em.URL("/console/api/serviceusage/enable?service="+bqName), map[string]any{})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("enable: %d %s", resp.StatusCode, body)
		}
		if err := json.Unmarshal(body, &row); err != nil {
			t.Fatalf("decode re-enable row: %v body=%s", err, body)
		}
		if row.Name != bqName || row.State != "ENABLED" {
			t.Errorf("re-enable row = %s, want name %s state ENABLED", body, bqName)
		}
		if got := strVal(findRow(bqName), "state"); got != "ENABLED" {
			t.Errorf("list state after re-enable = %q, want ENABLED", got)
		}
		if got := restState(); got != "ENABLED" {
			t.Errorf("REST state after re-enable = %q, want ENABLED", got)
		}
	})

	t.Run("unknown-name", func(t *testing.T) {
		for _, endpoint := range []string{"enable", "disable"} {
			resp, body := doJSON(t, http.MethodPost, em.URL("/console/api/serviceusage/"+endpoint+"?service="+unknown), map[string]any{})
			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("%s unknown status = %d body=%s", endpoint, resp.StatusCode, body)
			}
			var errBody struct {
				Error struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(body, &errBody); err != nil {
				t.Fatalf("%s: decode 404 body: %v body=%s", endpoint, err, body)
			}
			if errBody.Error.Code != 404 {
				t.Errorf("%s 404 code = %d, want 404 body=%s", endpoint, errBody.Error.Code, body)
			}
			if errBody.Error.Message != "Service "+unknown+" not found." {
				t.Errorf("%s 404 message = %q, want %q", endpoint, errBody.Error.Message, "Service "+unknown+" not found.")
			}
		}
		// The list still shows every service ENABLED.
		if got := listEnabledCount(); got != 19 {
			t.Errorf("enabled services after unknown-name errors = %d, want 19", got)
		}
	})

	t.Run("double-disable", func(t *testing.T) {
		resp, body := doJSON(t, http.MethodPost, em.URL("/console/api/serviceusage/disable?service="+bqName), map[string]any{})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("first disable: %d %s", resp.StatusCode, body)
		}

		resp, body = doJSON(t, http.MethodPost, em.URL("/console/api/serviceusage/disable?service="+bqName), map[string]any{})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("second disable status = %d body=%s", resp.StatusCode, body)
		}
		var errBody struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &errBody); err != nil {
			t.Fatalf("decode 400 body: %v body=%s", err, body)
		}
		if errBody.Error.Code != 400 {
			t.Errorf("400 code = %d, want 400 body=%s", errBody.Error.Code, body)
		}
		if errBody.Error.Message != "Service "+bqName+" is not enabled." {
			t.Errorf("400 message = %q, want %q", errBody.Error.Message, "Service "+bqName+" is not enabled.")
		}
		if got := strVal(findRow(bqName), "state"); got != "DISABLED" {
			t.Errorf("list state after double disable = %q, want DISABLED", got)
		}
	})

	t.Run("wrong-method", func(t *testing.T) {
		for _, endpoint := range []string{"enable", "disable"} {
			resp, body := doJSON(t, http.MethodGet, em.URL("/console/api/serviceusage/"+endpoint+"?service="+bqName), nil)
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Errorf("%s GET status = %d, want 405 body=%s", endpoint, resp.StatusCode, body)
			}
		}
	})
}

// TestConsoleOverviewDisabledRows verifies the overview page renders
// disabled services (Gemini and Memorystore under the default config)
// as plain text instead of links, keeps enabled services linked, and
// that a direct page for a disabled service still returns HTTP 404.
func TestConsoleOverviewDisabledRows(t *testing.T) {
	em := testutil.Start(t)

	resp, err := http.Get(em.URL("/console"))
	if err != nil {
		t.Fatalf("get /console: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/console status = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /console body: %v", err)
	}
	html := string(body)

	for _, href := range []string{"/console/gemini", "/console/memorystore"} {
		if strings.Contains(html, `href="`+href+`"`) {
			t.Errorf("disabled service %s rendered as a link", href)
		}
	}
	if !strings.Contains(html, `href="/console/storage"`) {
		t.Error("enabled service /console/storage missing link")
	}

	// Disabled rows carry no count cell content and no links.
	rows := consoleRows(t, html)
	for _, label := range []string{"Gemini", "Memorystore"} {
		row := rowForLabel(t, rows, label)
		if c := countCell(row); c != "" {
			t.Errorf("%s row carries a count: %s", label, row)
		}
		if strings.Contains(row, "<a ") {
			t.Errorf("%s row contains a link: %s", label, row)
		}
	}

	resp2, err := http.Get(em.URL("/console/gemini"))
	if err != nil {
		t.Fatalf("get /console/gemini: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Errorf("/console/gemini status = %d, want 404", resp2.StatusCode)
	}
}

// TestConsoleMonitoringLastValue seeds a time series over the real REST
// surface and checks the console series API carries the last value, and
// the page renders the Last Value column.
func TestConsoleMonitoringLastValue(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v3/projects/local-project/timeSeries"

	resp, body := doJSON(t, http.MethodPost, base, map[string]any{
		"timeSeries": []map[string]any{
			{
				"metric":     map[string]any{"type": "custom.googleapis.com/console-last-value"},
				"resource":   map[string]any{"type": "global"},
				"metricKind": "GAUGE",
				"valueType":  "INT64",
				"points": []map[string]any{
					{"interval": map[string]any{"endTime": "2026-01-01T00:00:00Z"}, "value": map[string]any{"int64Value": 42}},
				},
			},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seed create: %d %s", resp.StatusCode, body)
	}

	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/monitoring/series"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("series: %d %s", resp.StatusCode, body)
	}
	var series struct {
		Series []map[string]any `json:"series"`
	}
	if err := json.Unmarshal(body, &series); err != nil {
		t.Fatalf("decode series: %v body=%s", err, body)
	}
	var row map[string]any
	for _, s := range series.Series {
		if s["metricType"] == "custom.googleapis.com/console-last-value" {
			row = s
			break
		}
	}
	if row == nil {
		t.Fatalf("seeded series missing from console API: %s", body)
	}
	if s, _ := row["metricType"].(string); s != "custom.googleapis.com/console-last-value" {
		t.Errorf("metricType = %v, want seeded metric", row["metricType"])
	}
	if s, _ := row["lastEndTime"].(string); s != "2026-01-01T00:00:00Z" {
		t.Errorf("lastEndTime = %v, want 2026-01-01T00:00:00Z", row["lastEndTime"])
	}
	lv, ok := row["lastValue"].(map[string]any)
	if !ok {
		t.Fatalf("lastValue missing or not an object: %s", body)
	}
	if got, _ := lv["int64Value"].(float64); got != 42 {
		t.Errorf("lastValue.int64Value = %v, want 42", lv["int64Value"])
	}

	page, err := http.Get(em.URL("/console/monitoring"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	pageText := string(pageBody)
	if !strings.Contains(pageText, "<th>Last Value</th>") {
		t.Errorf("page body missing the Last Value column header")
	}
	if !strings.Contains(pageText, "renderLastValue") {
		t.Errorf("page body missing the lastValue rendering script")
	}
}

// TestConsoleSchedulerRunNow verifies the console's Run now action end to
// end: the page references the run-now endpoint, a job fired through
// POST /console/api/scheduler/run reaches the HTTP target, and unknown or
// target-less jobs return GCP-style errors.
func TestConsoleSchedulerRunNow(t *testing.T) {
	em := testutil.Start(t)

	var hits int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	t.Run("page", func(t *testing.T) {
		resp, err := http.Get(em.URL("/console/scheduler"))
		if err != nil {
			t.Fatalf("get page: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("page status = %d", resp.StatusCode)
		}
		body, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(body), "/console/api/scheduler/run") {
			t.Errorf("page body missing the run-now endpoint call: %s", body)
		}
		if !strings.Contains(string(body), "Cloud Scheduler") {
			t.Errorf("page body missing the page title: %s", body)
		}
	})

	base := "http://" + em.Host + "/v1/projects/" + project + "/locations/us-central1/jobs"

	resp, body := doJSON(t, http.MethodPost, base, map[string]any{
		"name":     "run-now-job",
		"schedule": "0 9 * * 1-5",
		"httpTarget": map[string]any{
			"uri":        target.URL,
			"httpMethod": "POST",
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create job: %d %s", resp.StatusCode, body)
	}
	var created struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode created job: %v body=%s", err, body)
	}
	if created.Name == "" {
		t.Fatalf("created job missing name: %s", body)
	}

	t.Run("run-now", func(t *testing.T) {
		resp, body := doJSON(t, http.MethodPost, em.URL("/console/api/scheduler/run?name="+url.QueryEscape(created.Name)), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("run now: %d %s", resp.StatusCode, body)
		}
		var result struct {
			Name    string `json:"name"`
			Outcome string `json:"outcome"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatalf("decode run-now result: %v body=%s", err, body)
		}
		if result.Name != created.Name {
			t.Errorf("name = %q, want %q", result.Name, created.Name)
		}
		if result.Outcome != "ok" {
			t.Errorf("outcome = %q, want ok", result.Outcome)
		}
		if got := atomic.LoadInt32(&hits); got != 1 {
			t.Errorf("target hits = %d, want 1", got)
		}
	})

	t.Run("unknown-job", func(t *testing.T) {
		unknown := "projects/local-project/locations/us-central1/jobs/nope"
		resp, body := doJSON(t, http.MethodPost, em.URL("/console/api/scheduler/run?name="+url.QueryEscape(unknown)), nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("unknown job status = %d, want 404: %s", resp.StatusCode, body)
		}
		var errBody struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &errBody); err != nil {
			t.Fatalf("decode error body: %v body=%s", err, body)
		}
		if errBody.Error.Code != http.StatusNotFound {
			t.Errorf("code = %d, want 404", errBody.Error.Code)
		}
	})

	t.Run("no-target-job", func(t *testing.T) {
		resp, body := doJSON(t, http.MethodPost, base, map[string]any{
			"name":     "no-target-job",
			"schedule": "0 9 * * 1-5",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("create no-target job: %d %s", resp.StatusCode, body)
		}
		var noTarget struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(body, &noTarget); err != nil {
			t.Fatalf("decode no-target job: %v body=%s", err, body)
		}
		resp, body = doJSON(t, http.MethodPost, em.URL("/console/api/scheduler/run?name="+url.QueryEscape(noTarget.Name)), nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("no-target job status = %d, want 400: %s", resp.StatusCode, body)
		}
		var errBody struct {
			Error struct {
				Code int `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &errBody); err != nil {
			t.Fatalf("decode error body: %v body=%s", err, body)
		}
		if errBody.Error.Code != http.StatusBadRequest {
			t.Errorf("code = %d, want 400", errBody.Error.Code)
		}
	})
}

// consoleFullResource is the decoded shape of one row from the cloudrun/
// functions console list endpoint. The page test asserts the same fields
// appear in the rendered body once the page server-renders the bootstrap.
type consoleFullResource struct {
	Name       string            `json:"name"`
	BackendURL string            `json:"backendUrl"`
	CreateTime string            `json:"createTime"`
	Command    []string          `json:"command"`
	Env        map[string]string `json:"env"`
	Labels     map[string]string `json:"labels"`
}

// checkConsoleFullResourceDetail seeds one resource over the real v2 wire
// surface, then checks the console page and list endpoint carry its full
// detail. collection is "services" or "functions"; pageID and apiID are
// the page/API path segments ("cloudrun" and "functions").
func checkConsoleFullResourceDetail(t *testing.T, em *testutil.Emulator, collection, pageID, apiID, id string) {
	t.Helper()

	resp, body := doJSON(t, http.MethodPost, em.URL("/v2/projects/local-project/locations/us-central1/"+collection), map[string]any{
		"name":       id,
		"backendUrl": "http://127.0.0.1:1",
		"command":    []string{"/bin/sh", "-c", "echo hi"},
		"env":        map[string]string{"ECHO_TOKEN": "abc123"},
		"labels":     map[string]string{"team": "alpha"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seed %s: %d %s", collection, resp.StatusCode, body)
	}

	// Second resource with no command, env or labels: the list must
	// report command null and env/labels {}.
	emptyID := id + "-empty"
	resp, body = doJSON(t, http.MethodPost, em.URL("/v2/projects/local-project/locations/us-central1/"+collection), map[string]any{
		"name":       emptyID,
		"backendUrl": "http://127.0.0.1:2",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seed empty %s: %d %s", collection, resp.StatusCode, body)
	}

	// Page: 200, text/html, body carries the command argv, env and label.
	pageResp, err := http.Get(em.URL("/console/" + pageID))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	defer pageResp.Body.Close()
	if pageResp.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", pageResp.StatusCode)
	}
	if ct := pageResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	pageBody, _ := io.ReadAll(pageResp.Body)
	pageText := string(pageBody)
	for _, tok := range []string{"/bin/sh", "-c", "echo hi", "ECHO_TOKEN", "abc123", "team", "alpha"} {
		if !strings.Contains(pageText, tok) {
			t.Errorf("page body missing %q", tok)
		}
	}

	// List API: 200; the matching row carries the full resource fields.
	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/"+apiID+"/list"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	var list struct {
		Resources []consoleFullResource `json:"resources"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode list: %v body=%s", err, body)
	}
	wantName := "projects/local-project/locations/us-central1/" + collection + "/" + id
	emptyName := "projects/local-project/locations/us-central1/" + collection + "/" + emptyID
	var row, emptyRow *consoleFullResource
	for i := range list.Resources {
		switch list.Resources[i].Name {
		case wantName:
			row = &list.Resources[i]
		case emptyName:
			emptyRow = &list.Resources[i]
		}
	}
	if row == nil {
		t.Fatalf("seeded resource %s missing from list: %s", wantName, body)
	}
	if emptyRow == nil {
		t.Fatalf("seeded empty resource %s missing from list: %s", emptyName, body)
	}
	if row.BackendURL != "http://127.0.0.1:1" {
		t.Errorf("backendUrl = %q, want %q", row.BackendURL, "http://127.0.0.1:1")
	}
	if row.CreateTime == "" {
		t.Errorf("createTime empty for %s", wantName)
	}
	if len(row.Command) != 3 || row.Command[0] != "/bin/sh" || row.Command[1] != "-c" || row.Command[2] != "echo hi" {
		t.Errorf("command = %v, want [/bin/sh -c echo hi]", row.Command)
	}
	if row.Env["ECHO_TOKEN"] != "abc123" {
		t.Errorf("env.ECHO_TOKEN = %q, want abc123 (env=%v)", row.Env["ECHO_TOKEN"], row.Env)
	}
	if row.Labels["team"] != "alpha" {
		t.Errorf("labels.team = %q, want alpha (labels=%v)", row.Labels["team"], row.Labels)
	}
	if emptyRow.Command != nil {
		t.Errorf("empty command = %v, want null", emptyRow.Command)
	}
	if len(emptyRow.Env) != 0 {
		t.Errorf("empty env = %v, want {}", emptyRow.Env)
	}
	if len(emptyRow.Labels) != 0 {
		t.Errorf("empty labels = %v, want {}", emptyRow.Labels)
	}
}

// TestConsoleCloudrunFullResourceDetail verifies the Cloud Run console page
// renders the full stored resource and the console list endpoint carries
// the same fields. Page assertions fail until the page subtask lands the
// bootstrap block.
func TestConsoleCloudrunFullResourceDetail(t *testing.T) {
	em := testutil.Start(t)
	checkConsoleFullResourceDetail(t, em, "services", "cloudrun", "cloudrun", "console-full-detail-svc")
}

// TestConsoleFunctionsFullResourceDetail is the Cloud Functions twin.
func TestConsoleFunctionsFullResourceDetail(t *testing.T) {
	em := testutil.Start(t)
	checkConsoleFullResourceDetail(t, em, "functions", "functions", "functions", "console-full-detail-fn")
}

// TestConsoleCloudSQLDatabasesBackupRuns seeds an instance, a database and a
// backup run through the real sqladmin wire surface, then verifies the Cloud
// SQL console page and the databases/backup-runs console endpoints. The page
// and endpoints land in #586, so page and endpoint checks fail until then.
func TestConsoleCloudSQLDatabasesBackupRuns(t *testing.T) {
	em := testutil.Start(t)
	svc := sqladminClient(t, em)

	if _, err := svc.Instances.Insert(project, &sqladmin.DatabaseInstance{
		Name:            "db-console-bb",
		DatabaseVersion: "POSTGRES_15",
	}).Do(); err != nil {
		t.Fatalf("insert instance: %v", err)
	}
	if _, err := svc.Databases.Insert(project, "db-console-bb", &sqladmin.Database{
		Name:      "appdb",
		Charset:   "UTF8",
		Collation: "en_US.UTF-8",
	}).Do(); err != nil {
		t.Fatalf("insert database: %v", err)
	}
	if _, err := svc.BackupRuns.Insert(project, "db-console-bb", &sqladmin.BackupRun{
		Description: "console bb backup",
	}).Do(); err != nil {
		t.Fatalf("insert backup run: %v", err)
	}

	// Console page references the new endpoints.
	page, err := http.Get(em.URL("/console/cloudsql"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	if !strings.Contains(string(pageBody), "/console/api/cloudsql/databases") {
		t.Errorf("page body does not contain /console/api/cloudsql/databases")
	}
	if !strings.Contains(string(pageBody), "/console/api/cloudsql/backup-runs") {
		t.Errorf("page body does not contain /console/api/cloudsql/backup-runs")
	}
	if !strings.Contains(string(pageBody), "Cloud SQL") {
		t.Errorf("page body does not contain Cloud SQL")
	}

	// Databases endpoint.
	r, body := doJSON(t, http.MethodGet, em.URL("/console/api/cloudsql/databases?instance=db-console-bb"), nil)
	if r.StatusCode != http.StatusOK {
		t.Errorf("databases status = %d: %s", r.StatusCode, body)
	} else {
		var res struct {
			Databases []struct {
				Name      string `json:"name"`
				Charset   string `json:"charset"`
				Collation string `json:"collation"`
			} `json:"databases"`
		}
		if err := json.Unmarshal(body, &res); err != nil {
			t.Errorf("decode databases: %v body=%s", err, body)
		} else {
			found := false
			for _, row := range res.Databases {
				if row.Name != "appdb" {
					continue
				}
				found = true
				if row.Charset != "UTF8" {
					t.Errorf("appdb charset = %q, want UTF8", row.Charset)
				}
				if row.Collation != "en_US.UTF-8" {
					t.Errorf("appdb collation = %q, want en_US.UTF-8", row.Collation)
				}
			}
			if !found {
				t.Errorf("no appdb row in databases response")
			}
		}
	}

	// Backup runs endpoint.
	r, body = doJSON(t, http.MethodGet, em.URL("/console/api/cloudsql/backup-runs?instance=db-console-bb"), nil)
	if r.StatusCode != http.StatusOK {
		t.Errorf("backup-runs status = %d: %s", r.StatusCode, body)
	} else {
		var res struct {
			BackupRuns []struct {
				ID          string `json:"id"`
				Type        string `json:"type"`
				Status      string `json:"status"`
				Description string `json:"description"`
			} `json:"backupRuns"`
		}
		if err := json.Unmarshal(body, &res); err != nil {
			t.Errorf("decode backup-runs: %v body=%s", err, body)
		} else {
			found := false
			for _, row := range res.BackupRuns {
				if row.Description != "console bb backup" {
					continue
				}
				found = true
				if row.ID == "" {
					t.Errorf("console bb backup row has empty id")
				}
				if row.Status != "SUCCESSFUL" {
					t.Errorf("console bb backup status = %q, want SUCCESSFUL", row.Status)
				}
				if row.Type != "ON_DEMAND" {
					t.Errorf("console bb backup type = %q, want ON_DEMAND", row.Type)
				}
			}
			if !found {
				t.Errorf("no console bb backup row in backup-runs response")
			}
		}
	}

	// Unknown instance -> 404 with a GCP-style body.
	for _, path := range []string{"databases", "backup-runs"} {
		r, body := doJSON(t, http.MethodGet, em.URL("/console/api/cloudsql/"+path+"?instance=no-such-instance"), nil)
		if r.StatusCode != http.StatusNotFound {
			t.Errorf("%s unknown instance status = %d, want 404", path, r.StatusCode)
			continue
		}
		var errBody struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &errBody); err != nil {
			t.Errorf("%s decode error body: %v body=%s", path, err, body)
			continue
		}
		if errBody.Error.Code != http.StatusNotFound {
			t.Errorf("%s code = %d, want 404", path, errBody.Error.Code)
		}
	}

	// Missing instance param -> 400 with a GCP-style body.
	for _, path := range []string{"databases", "backup-runs"} {
		r, body := doJSON(t, http.MethodGet, em.URL("/console/api/cloudsql/"+path), nil)
		if r.StatusCode != http.StatusBadRequest {
			t.Errorf("%s missing instance status = %d, want 400", path, r.StatusCode)
			continue
		}
		var errBody struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &errBody); err != nil {
			t.Errorf("%s decode error body: %v body=%s", path, err, body)
			continue
		}
		if errBody.Error.Code != http.StatusBadRequest {
			t.Errorf("%s code = %d, want 400", path, errBody.Error.Code)
		}
		if !strings.Contains(errBody.Error.Message, "instance required") {
			t.Errorf("%s message = %q, want it to contain \"instance required\"", path, errBody.Error.Message)
		}
	}
}

// TestConsoleBigQueryRowCounts seeds a dataset through the real BigQuery
// REST surface and verifies the console page and the tables endpoint
// carry the per-table row counts.
func TestConsoleBigQueryRowCounts(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/bigquery/v2/projects/local-project"

	// Seed a dataset, two tables, and the rows.
	resp, body := doJSON(t, http.MethodPost, base+"/datasets", map[string]any{
		"datasetReference": map[string]any{"datasetId": "console-rows-ds"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create dataset: %d %s", resp.StatusCode, body)
	}

	schema := map[string]any{
		"fields": []map[string]any{
			{"name": "id", "type": "INTEGER"},
			{"name": "label", "type": "STRING"},
		},
	}
	for _, tableID := range []string{"t_a", "t_b"} {
		resp, body = doJSON(t, http.MethodPost, base+"/datasets/console-rows-ds/tables", map[string]any{
			"tableReference": map[string]any{"tableId": tableID},
			"schema":         schema,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("create table %s: %d %s", tableID, resp.StatusCode, body)
		}
	}

	seedRows := func(tableID string, n int) {
		t.Helper()
		rows := []map[string]any{}
		for i := 0; i < n; i++ {
			rows = append(rows, map[string]any{
				"json": map[string]any{"id": i + 1, "label": "label"},
			})
		}
		resp, body := doJSON(t, http.MethodPost, base+"/datasets/console-rows-ds/tables/"+tableID+"/insertAll", map[string]any{
			"rows": rows,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("insertAll %s: %d %s", tableID, resp.StatusCode, body)
		}
	}
	seedRows("t_a", 3)
	seedRows("t_b", 1)

	// The console page renders and carries the Rows column header.
	page, err := http.Get(em.URL("/console/bigquery"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	defer page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	pageBody, _ := io.ReadAll(page.Body)
	if !strings.Contains(string(pageBody), "<th>Rows</th>") {
		t.Errorf("page body missing the Rows column header")
	}

	// The tables endpoint carries per-table integer row counts.
	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/bigquery/tables?dataset=console-rows-ds"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tables: %d %s", resp.StatusCode, body)
	}
	var out struct {
		Tables []map[string]any `json:"tables"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode tables: %v body=%s", err, body)
	}
	if len(out.Tables) != 2 {
		t.Fatalf("tables = %+v, want 2 entries", out.Tables)
	}

	wantRows := map[string]float64{"t_a": 3, "t_b": 1}
	for i, tbl := range out.Tables {
		id, _ := tbl["id"].(string)
		if id == "" {
			t.Errorf("table %d missing id: %+v", i, tbl)
		}
		if _, ok := tbl["datasetId"]; !ok {
			t.Errorf("%s missing datasetId: %+v", id, tbl)
		}
		if s, _ := tbl["creationTime"].(string); s == "" {
			t.Errorf("%s creationTime missing or empty: %+v", id, tbl)
		}
		if _, ok := tbl["fields"]; !ok {
			t.Errorf("%s missing fields: %+v", id, tbl)
		}
		want, ok := wantRows[id]
		if !ok {
			t.Errorf("unexpected table %q: %+v", id, tbl)
			continue
		}
		if rows, _ := tbl["rows"].(float64); rows != want {
			t.Errorf("%s rows = %v, want %v", id, tbl["rows"], want)
		}
	}
	if out.Tables[0]["id"] != "t_a" || out.Tables[1]["id"] != "t_b" {
		t.Errorf("table order = %v, %v; want t_a, t_b (sorted by id)", out.Tables[0]["id"], out.Tables[1]["id"])
	}
}

// TestConsoleFirestoreDelete seeds a collection and document through the
// real gRPC SDK, then verifies the console delete action end to end: the
// page carries the delete button hook, the list reflects the document,
// DELETE removes it, and the error surfaces match the contract.
func TestConsoleFirestoreDelete(t *testing.T) {
	em := testutil.Start(t)
	client := newFirestore(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	doc := client.Collection("users").Doc("alice")
	if _, err := doc.Set(ctx, map[string]any{
		"name": "Alice",
		"age":  30,
	}); err != nil {
		t.Fatalf("set: %v", err)
	}
	snap, err := doc.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	fullName := snap.Ref.Path
	if fullName == "" {
		t.Fatalf("snapshot ref path empty")
	}

	// Page: 200, text/html, and the delete button hook.
	page, err := http.Get(em.URL("/console/firestore"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	if !strings.Contains(string(pageBody), `id="delete-btn"`) {
		t.Errorf("page body missing delete-btn: %s", pageBody)
	}

	// List before delete: body carries the document id and full name.
	resp, body := doJSON(t, http.MethodGet, em.URL("/console/api/firestore/documents?collection=users"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("documents status = %d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "alice") {
		t.Errorf("documents body missing alice: %s", body)
	}
	if !strings.Contains(string(body), fullName) {
		t.Errorf("documents body missing full name %s: %s", fullName, body)
	}

	// Delete: 204 with an empty body.
	resp, body = doJSON(t, http.MethodDelete, em.URL("/console/api/firestore/document?name="+url.QueryEscape(fullName)), nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d body=%s", resp.StatusCode, body)
	}
	if len(strings.TrimSpace(string(body))) != 0 {
		t.Errorf("delete body = %q, want empty", body)
	}

	// List after delete: the document is gone.
	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/firestore/documents?collection=users"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("documents after delete status = %d body=%s", resp.StatusCode, body)
	}
	if strings.Contains(string(body), "alice") {
		t.Errorf("documents after delete still contain alice: %s", body)
	}

	// Unknown name: 404 with a GCP-style error body.
	unknown := "projects/local-project/databases/(default)/documents/users/ghost"
	resp, body = doJSON(t, http.MethodDelete, em.URL("/console/api/firestore/document?name="+url.QueryEscape(unknown)), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("delete unknown status = %d, want 404 body=%s", resp.StatusCode, body)
	}
	var notFound struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &notFound); err != nil {
		t.Errorf("decode 404 body: %v body=%s", err, body)
	} else {
		if notFound.Error.Code != http.StatusNotFound {
			t.Errorf("404 code = %d, want 404", notFound.Error.Code)
		}
		if notFound.Error.Message == "" {
			t.Errorf("404 message empty")
		}
	}

	// No name at all: 400 with a GCP-style error body.
	resp, body = doJSON(t, http.MethodDelete, em.URL("/console/api/firestore/document"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("delete missing name status = %d, want 400 body=%s", resp.StatusCode, body)
	}
	var missing struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &missing); err != nil {
		t.Errorf("decode 400 body: %v body=%s", err, body)
	} else {
		if missing.Error.Code != http.StatusBadRequest {
			t.Errorf("400 code = %d, want 400", missing.Error.Code)
		}
		if missing.Error.Message == "" {
			t.Errorf("400 message empty")
		}
	}
}

// TestConsoleTasksCreateTimeAndDelete seeds a task through the real Cloud
// Tasks wire path and verifies the console page shows the Create time
// column and delete action, the list API surfaces the task with a
// non-empty createTime, and the delete endpoint removes it.
func TestConsoleTasksCreateTimeAndDelete(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v2/projects/" + project + "/locations/us-central1/queues"

	// Create queue via the real wire path.
	resp, body := doJSON(t, http.MethodPost, base, map[string]any{
		"name": "console-queue",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create queue: %d %s", resp.StatusCode, body)
	}
	var q struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("queue body not JSON: %v", err)
	}
	queue := q.Name
	if queue == "" {
		t.Fatalf("queue name empty: %s", body)
	}

	// Create a task with no httpRequest — no dispatch fires.
	resp, body = doJSON(t, http.MethodPost, base+"/console-queue/tasks", map[string]any{
		"task": map[string]any{},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create task: %d %s", resp.StatusCode, body)
	}
	var task struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &task); err != nil {
		t.Fatalf("task body not JSON: %v", err)
	}
	taskName := task.Name
	if taskName == "" {
		t.Fatalf("task name empty: %s", body)
	}

	// Page markup carries the Create time column header and the Action
	// delete hook.
	page, err := http.Get(em.URL("/console/tasks"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	defer page.Body.Close()
	pageBody, _ := io.ReadAll(page.Body)
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	html := string(pageBody)
	for _, s := range []string{"Create time", "Action"} {
		if !strings.Contains(html, s) {
			t.Errorf("page body missing %q", s)
		}
	}

	// List API returns the created task with a non-empty createTime.
	listURL := em.URL("/console/api/tasks/tasks?queue=" + url.QueryEscape(queue))
	resp, body = doJSON(t, http.MethodGet, listURL, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d %s", resp.StatusCode, body)
	}
	var list struct {
		Tasks []struct {
			Name       string `json:"name"`
			CreateTime string `json:"createTime"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("list body not JSON: %v", err)
	}
	found := false
	for _, tk := range list.Tasks {
		if tk.Name == taskName {
			found = true
			if strings.TrimSpace(tk.CreateTime) == "" {
				t.Errorf("created task createTime empty")
			}
		}
	}
	if !found {
		t.Errorf("created task %q absent from console list", taskName)
	}

	// Delete: 204 with an empty body.
	resp, body = doJSON(t, http.MethodDelete, em.URL("/console/api/tasks/task?name="+url.QueryEscape(taskName)), nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d %s", resp.StatusCode, body)
	}
	if len(strings.TrimSpace(string(body))) != 0 {
		t.Errorf("delete body = %q, want empty", body)
	}

	// List again: the task must be absent.
	resp, body = doJSON(t, http.MethodGet, listURL, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list after delete status = %d %s", resp.StatusCode, body)
	}
	list = struct {
		Tasks []struct {
			Name       string `json:"name"`
			CreateTime string `json:"createTime"`
		} `json:"tasks"`
	}{}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("list body not JSON: %v", err)
	}
	for _, tk := range list.Tasks {
		if tk.Name == taskName {
			t.Errorf("task %q still present after delete", taskName)
		}
	}

	// Delete with an unknown name: 404 with a GCP-style body.
	resp, body = doJSON(t, http.MethodDelete, em.URL("/console/api/tasks/task?name="+url.QueryEscape(queue+"/tasks/task-doesnotexist")), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown name status = %d %s", resp.StatusCode, body)
	}
	var eResp struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &eResp); err != nil {
		t.Fatalf("404 body not JSON: %v", err)
	}
	if eResp.Error.Code != http.StatusNotFound {
		t.Errorf("404 code = %d, want 404", eResp.Error.Code)
	}
	if eResp.Error.Message != "task not found" {
		t.Errorf("404 message = %q, want %q", eResp.Error.Message, "task not found")
	}

	// Delete with no name: 400 with a GCP-style body.
	resp, body = doJSON(t, http.MethodDelete, em.URL("/console/api/tasks/task"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("no name status = %d %s", resp.StatusCode, body)
	}
	var missing struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &missing); err != nil {
		t.Fatalf("400 body not JSON: %v", err)
	}
	if missing.Error.Code != http.StatusBadRequest {
		t.Errorf("400 code = %d, want 400", missing.Error.Code)
	}
	if missing.Error.Message != "name required" {
		t.Errorf("400 message = %q, want %q", missing.Error.Message, "name required")
	}
}

// TestConsoleStorageSharedListRows verifies the storage page wires the
// shared row component through the inlined page JS: the buckets and
// objects lists are built with gcp.listRow (short name, grey meta line,
// full-name tooltip, active row, chevron) and the page carries a
// result-count line above each list.
func TestConsoleStorageSharedListRows(t *testing.T) {
	em := testutil.Start(t)
	resp, err := http.Get(em.URL("/console/storage"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	html := string(body)
	for _, needle := range []string{"gcp.listRow", "result-count", "buckets-count", "objects-count", "preview-full-name"} {
		if !strings.Contains(html, needle) {
			t.Errorf("page body missing %q", needle)
		}
	}
	// The buckets list renders through the shared row component: the page
	// wires gcp.listRow and app.js gives every row the shared list-row class.
	jsResp, err := http.Get(em.URL("/console/static/app.js"))
	if err != nil {
		t.Fatalf("app.js: %v", err)
	}
	defer jsResp.Body.Close()
	if jsResp.StatusCode != http.StatusOK {
		t.Fatalf("app.js status = %d", jsResp.StatusCode)
	}
	jsBody, _ := io.ReadAll(jsResp.Body)
	if !strings.Contains(string(jsBody), "list-row") {
		t.Errorf("app.js missing shared list-row class")
	}
}

// TestConsoleListStatesInBody asserts that every console page with list
// containers renders the shared list-state shell as server-side markup:
// each container carries an empty state with its sentence and a <code>
// hint element, and the shared "list-state" class is present. Selection-gated
// containers keep their pre-selection sentence in the static markup.
func TestConsoleListStatesInBody(t *testing.T) {
	em := testutil.Start(t)

	type page struct {
		path      string
		sentences []string
	}
	pages := []page{
		{"/console/pubsub", []string{
			"No topics yet.",
			"No subscriptions yet.",
			"Select a subscription to see its messages.",
		}},
		{"/console/storage", []string{
			"No buckets yet.",
			"Select a bucket to see its objects.",
		}},
		{"/console/spanner", []string{
			"No databases yet.",
			"Select a database to see its tables.",
			"Select a database to see recorded DDL.",
			"No sessions yet.",
		}},
		{"/console/bigquery", []string{
			"No datasets yet.",
			"Select a dataset to see its tables.",
		}},
		{"/console/bigtable", []string{
			"No tables yet.",
			"Select a table to see its families.",
			"Select a table to see its rows.",
		}},
		{"/console/cloudbuild", []string{
			"No builds yet.",
		}},
		{"/console/cloudrun", []string{
			"No services yet.",
		}},
		{"/console/functions", []string{
			"No functions yet.",
		}},
		{"/console/cloudsql", []string{
			"No instances yet.",
			"Select an instance to see its databases.",
			"Select an instance to see its backup runs.",
		}},
		{"/console/firestore", []string{
			"No collections yet.",
			"Select a collection to see its documents.",
		}},
		{"/console/iamadmin", []string{
			"No service accounts yet.",
			"Select a service account to see its keys.",
		}},
		{"/console/kms", []string{
			"No key rings yet.",
			"Select a key ring to see its keys.",
			"Select a key to see its versions.",
		}},
		{"/console/logging", []string{
			"No logs yet.",
		}},
		{"/console/metadata", []string{
			"No signing keys yet.",
		}},
		{"/console/monitoring", []string{
			"No time series yet.",
		}},
		{"/console/scheduler", []string{
			"No jobs yet.",
		}},
		{"/console/secrets", []string{
			"No secrets yet.",
			"Select a secret to see its versions.",
		}},
		{"/console/serviceusage", []string{
			"No services yet.",
		}},
		{"/console/tasks", []string{
			"No queues yet.",
			"Select a queue to see its tasks.",
		}},
		{"/console/workflows", []string{
			"No workflows yet.",
			"Select a workflow to see its labels.",
			"Select a workflow to see its executions.",
		}},
	}
	for _, p := range pages {
		p := p
		t.Run(p.path, func(t *testing.T) {
			resp, err := http.Get(em.URL(p.path))
			if err != nil {
				t.Fatalf("get %s: %v", p.path, err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			text := string(body)
			if !strings.Contains(text, "list-state") {
				t.Errorf("%s: body missing shared list-state shell class", p.path)
			}
			for _, sentence := range p.sentences {
				idx := strings.Index(text, sentence)
				if idx < 0 {
					t.Errorf("%s: body missing sentence %q", p.path, sentence)
					continue
				}
				end := idx + 400
				if end > len(text) {
					end = len(text)
				}
				if !strings.Contains(text[idx:end], "<code>") {
					t.Errorf("%s: no <code> hint element after sentence %q", p.path, sentence)
				}
			}
		})
	}
}

// consoleExecutionsPoll polls the executions endpoint until the created
// execution reaches a terminal state and returns the matched row.
func consoleExecutionsPoll(t *testing.T, em *testutil.Emulator, fullName, exeID string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, body := doJSON(t, http.MethodGet, em.URL("/console/api/workflows/executions?name="+url.QueryEscape(fullName)+"&limit=100"), nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("console executions poll: %d %s", resp.StatusCode, body)
		}
		for _, row := range decodeList(t, body, "executions") {
			id, _ := row["id"].(string)
			if id == exeID {
				if state, _ := row["state"].(string); state != "ACTIVE" {
					return row
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution %s not terminal in console body (last body: %s)", exeID, body)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestConsoleWorkflowsExecutionsAPI seeds a succeeding workflow, creates
// an execution through the REST executions surface, and verifies the
// console row body carries the terminal projection.
func TestConsoleWorkflowsExecutionsAPI(t *testing.T) {
	em := testutil.Start(t)
	fullName := "projects/local-project/locations/us-central1/workflows/console-exec-wf"
	source := "main:\n  steps:\n    - init:\n        assign:\n          - x: 1\n    - done:\n        return: \"'ok'\"\n"

	resp, body := doJSON(t, http.MethodPost, em.URL("/v1/projects/local-project/locations/us-central1/workflows?workflowId=console-exec-wf"), map[string]any{
		"sourceContents": source,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seed create: %d %s", resp.StatusCode, body)
	}

	created := createExecution(t, em, "console-exec-wf", `{}`)
	exeID := executionIDFromName(created["name"].(string))

	row := consoleExecutionsPoll(t, em, fullName, exeID)

	var matches int
	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/workflows/executions?name="+url.QueryEscape(fullName)+"&limit=100"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("console fetch: %d %s", resp.StatusCode, body)
	}
	for _, r := range decodeList(t, body, "executions") {
		if id, _ := r["id"].(string); id == exeID {
			matches++
		}
	}
	if matches != 1 {
		t.Errorf("rows carrying created execution id = %d, want 1 (%s)", matches, body)
	}

	state, _ := row["state"].(string)
	if state != "SUCCEEDED" {
		t.Errorf("row state = %q, want SUCCEEDED", state)
	}
	if start, _ := row["startTime"].(string); start == "" {
		t.Errorf("row startTime empty: %v", row)
	}
	if duration, _ := row["duration"].(string); duration == "" {
		t.Errorf("row duration empty: %v", row)
	}
	result, _ := row["result"].(string)
	if result == "" {
		t.Errorf("row result empty for SUCCEEDED execution: %v", row)
	} else if !json.Valid([]byte(result)) {
		t.Errorf("row result does not parse as JSON: %s", result)
	}

	restCode, rest := executionGet(t, em, "console-exec-wf", exeID)
	if restCode != http.StatusOK {
		t.Fatalf("REST get: %d", restCode)
	}
	if rest["name"] != row["name"] {
		t.Errorf("row name = %v, REST name = %v", row["name"], rest["name"])
	}
	restStart, err := time.Parse(time.RFC3339Nano, rest["startTime"].(string))
	if err != nil {
		t.Fatalf("parse REST startTime: %v", err)
	}
	consoleStart, err := time.Parse(time.RFC3339Nano, row["startTime"].(string))
	if err != nil {
		t.Fatalf("parse console startTime: %v", err)
	}
	if !consoleStart.Equal(restStart) {
		t.Errorf("console startTime = %v, REST startTime = %v", consoleStart, restStart)
	}
}

// TestConsoleWorkflowsExecutionsFailure verifies the console row body for
// a FAILED execution: the error object payload is JSON with the
// ExecutionError tag and a message naming the construct.
func TestConsoleWorkflowsExecutionsFailure(t *testing.T) {
	em := testutil.Start(t)
	fullName := "projects/local-project/locations/us-central1/workflows/console-exec-fail"
	source := "main:\n  steps:\n    - step:\n        parallel:\n          steps: []\n"

	resp, body := doJSON(t, http.MethodPost, em.URL("/v1/projects/local-project/locations/us-central1/workflows?workflowId=console-exec-fail"), map[string]any{
		"sourceContents": source,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seed create: %d %s", resp.StatusCode, body)
	}

	created := createExecution(t, em, "console-exec-fail", `{}`)
	exeID := executionIDFromName(created["name"].(string))

	row := consoleExecutionsPoll(t, em, fullName, exeID)

	if state, _ := row["state"].(string); state != "FAILED" {
		t.Fatalf("row state = %q, want FAILED (%v)", state, row)
	}
	payload := executionPayload(t, row)
	if !hasTag(payload, "ExecutionError") {
		t.Errorf("failure payload missing ExecutionError tag: %v", payload)
	}
	if msg, _ := payload["message"].(string); !strings.Contains(msg, "parallel") {
		t.Errorf("failure message = %q, want it to name the construct", msg)
	}
}

// TestConsoleWorkflowsExecutionsErrors verifies the error surfaces of the
// executions endpoint: 400 without a name, 404 for an unknown workflow,
// 405 for a POST.
func TestConsoleWorkflowsExecutionsErrors(t *testing.T) {
	em := testutil.Start(t)

	resp, body := doJSON(t, http.MethodGet, em.URL("/console/api/workflows/executions"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing name status = %d, want 400 body=%s", resp.StatusCode, body)
	}
	var missing struct {
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &missing); err != nil {
		t.Fatalf("decode 400 body: %v body=%s", err, body)
	}
	if missing.Error.Code != http.StatusBadRequest {
		t.Errorf("400 body code = %d, want 400", missing.Error.Code)
	}

	unknown := "projects/local-project/locations/us-central1/workflows/nope"
	resp, body = doJSON(t, http.MethodGet, em.URL("/console/api/workflows/executions?name="+url.QueryEscape(unknown)), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown workflow status = %d, want 404 body=%s", resp.StatusCode, body)
	}
	var notFound struct {
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &notFound); err != nil {
		t.Fatalf("decode 404 body: %v body=%s", err, body)
	}
	if notFound.Error.Code != http.StatusNotFound {
		t.Errorf("404 body code = %d, want 404", notFound.Error.Code)
	}

	resp, body = doJSON(t, http.MethodPost, em.URL("/console/api/workflows/executions?name="+url.QueryEscape(unknown)), map[string]any{})
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d, want 405 body=%s", resp.StatusCode, body)
	}
}

// TestConsoleConnect verifies the Connect panel on the Overview page:
// one export line per enabled service (with the emulator's real port),
// the project and credentials lines, the Copy control, and the note
// that points at the fake credentials file path.
func TestConsoleConnect(t *testing.T) {
	em := testutil.Start(t)

	resp, err := http.Get(em.URL("/console"))
	if err != nil {
		t.Fatalf("get /console: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/console status = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /console body: %v", err)
	}
	html := string(body)

	host := em.Host
	if !strings.Contains(host, ":") {
		t.Fatalf("emulator host %q missing port", host)
	}
	credsPath := ""
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("user home: %v", err)
	}
	credsPath = filepath.Join(home, ".gcp-local", "fake-creds.json")

	want := []string{
		"export STORAGE_EMULATOR_HOST=http://" + host,
		"export PUBSUB_EMULATOR_HOST=" + host,
		"export FIRESTORE_EMULATOR_HOST=" + host,
		"export BIGTABLE_EMULATOR_HOST=" + host,
		"export SPANNER_EMULATOR_HOST=" + host,
		"export GOOGLE_CLOUD_PROJECT=local-project",
		"export GOOGLE_APPLICATION_CREDENTIALS=" + credsPath,
		`id="copy-env"`,
		"The fake credentials file is at",
		credsPath,
	}
	for _, s := range want {
		if !strings.Contains(html, s) {
			t.Errorf("/console body missing %q", s)
		}
	}
	// 4443 can be a real free port
	if !strings.HasSuffix(host, ":4443") && strings.Contains(html, ":4443") {
		t.Errorf("/console body mentions port 4443, want the emulator's real port")
	}
}

// TestConsoleConnectDisabledService starts the emulator with pubsub
// disabled and verifies the Connect panel emits no PUBSUB line while
// the other enabled lines remain, and the STORAGE line still carries
// the real host.
func TestConsoleConnectDisabledService(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	cfg := "services:\n  pubsub:\n    enabled: false\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	em := testutil.StartArgs(t, "--config="+cfgPath)

	resp, err := http.Get(em.URL("/console"))
	if err != nil {
		t.Fatalf("get /console: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/console status = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /console body: %v", err)
	}
	html := string(body)

	if strings.Contains(html, "PUBSUB_EMULATOR_HOST") {
		t.Errorf("/console body contains PUBSUB_EMULATOR_HOST, want absent")
	}
	want := "export STORAGE_EMULATOR_HOST=http://" + em.Host
	if !strings.Contains(html, want) {
		t.Errorf("/console body missing %q", want)
	}
}

// --- Overview counts acceptance tests (#719) --------------------------------

// consoleRows splits the overview <tbody> into one chunk per row.
func consoleRows(t *testing.T, html string) []string {
	t.Helper()
	start := strings.Index(html, "<tbody>")
	end := strings.Index(html, "</tbody>")
	if start < 0 || end < 0 {
		t.Fatalf("overview table missing tbody: %s", html)
	}
	var rows []string
	for _, r := range strings.Split(html[start:end], "<tr>") {
		if strings.Contains(r, "</tr>") {
			rows = append(rows, r)
		}
	}
	return rows
}

// stripTags removes tags from a row chunk so the visible text can be
// compared without coupling to the exact anchor markup.
func stripTags(row string) string {
	return regexp.MustCompile(`<[^>]+>`).ReplaceAllString(row, " ")
}

// rowForLabel returns the rendered row whose visible text carries label.
func rowForLabel(t *testing.T, rows []string, label string) string {
	t.Helper()
	for _, row := range rows {
		if strings.Contains(stripTags(row), label) {
			return row
		}
	}
	t.Fatalf("row with label %q not found", label)
	return ""
}

// countCell returns the trimmed text of the row's count cell, or "" when
// the row carries no count cell or carries an empty one.
func countCell(row string) string {
	start := strings.Index(row, `<td class="count"`)
	if start < 0 {
		return ""
	}
	rest := row[start:]
	end := strings.Index(rest, "</td>")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(stripTags(rest[:end]))
}

// TestConsoleOverviewCountsRender verifies the /console overview page
// renders the pinned contract: column order, count cells with count +
// unit (or em dash), per-label links on enabled rows, and disabled rows
// without links or counts. No support pill or env line is rendered.
func TestConsoleOverviewCountsRender(t *testing.T) {
	em := testutil.Start(t)
	resp, err := http.Get(em.URL("/console"))
	if err != nil {
		t.Fatalf("get /console: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/console status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type = %q", ct)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /console body: %v", err)
	}
	page := string(body)

	if strings.Contains(page, "support-") {
		t.Errorf("page contains a support pill: %s", page)
	}
	if strings.Contains(page, `<code class="env">`) {
		t.Errorf("page contains an env line: %s", page)
	}

	// Column order: Service, Status, Count, Endpoint.
	tableStart := strings.Index(page, "<table")
	if tableStart < 0 {
		t.Fatal("overview contains no table")
	}
	headEnd := strings.Index(page[tableStart:], "</thead>")
	if headEnd < 0 {
		t.Fatal("overview table missing </thead>")
	}
	thead := page[tableStart : tableStart+headEnd]
	pos := 0
	for _, h := range []string{"Service", "Status", "Count", "Endpoint"} {
		i := strings.Index(thead[pos:], h)
		if i < 0 {
			t.Errorf("thead missing %q in column order: %s", h, thead)
			break
		}
		pos += i + len(h)
	}

	rows := consoleRows(t, page)
	if len(rows) == 0 {
		t.Fatal("overview rendered no rows")
	}

	for _, row := range rows {
		if strings.Contains(row, "<a ") {
			// Enabled row: label is a per-label link; status pill has no anchor.
			if !strings.Contains(row, `href="/console/`) {
				t.Errorf("enabled row missing /console link: %s", row)
			}
			if c := countCell(row); c == "" {
				t.Errorf("enabled row missing count cell: %s", row)
			}
			continue
		}
		if !strings.Contains(row, ">Disabled<") {
			t.Errorf("disabled row missing Disabled pill: %s", row)
		}
		if c := countCell(row); c != "" {
			t.Errorf("disabled row carries a count: %s", row)
		}
	}
}

// TestConsoleOverviewCountsAcceptance creates two topics through the Go
// Pub/Sub client and verifies the /console overview row shows the count.
func TestConsoleOverviewCountsAcceptance(t *testing.T) {
	em := testutil.Start(t)
	client := newPubSubClient(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := client.CreateTopic(ctx, "console-count-topic-1"); err != nil {
		t.Fatalf("create topic 1: %v", err)
	}
	if _, err := client.CreateTopic(ctx, "console-count-topic-2"); err != nil {
		t.Fatalf("create topic 2: %v", err)
	}

	resp, err := http.Get(em.URL("/console"))
	if err != nil {
		t.Fatalf("get /console: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/console status = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /console body: %v", err)
	}
	rows := consoleRows(t, string(body))
	pubSub := rowForLabel(t, rows, "Pub/Sub")
	if c := countCell(pubSub); c != "2 topics" {
		t.Errorf("Pub/Sub count = %q, want \"2 topics\": %s", c, pubSub)
	}
}

// TestConsoleOverviewDisabledRowsAcceptance verifies the default config
// renders Gemini and Memorystore as disabled rows with no count and no
// links, and that a direct disabled page returns 404.
func TestConsoleOverviewDisabledRowsAcceptance(t *testing.T) {
	em := testutil.Start(t)
	resp, err := http.Get(em.URL("/console"))
	if err != nil {
		t.Fatalf("get /console: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/console status = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /console body: %v", err)
	}
	rows := consoleRows(t, string(body))

	for _, label := range []string{"Gemini", "Memorystore"} {
		row := rowForLabel(t, rows, label)
		if !strings.Contains(row, ">Disabled<") {
			t.Errorf("%s row missing Disabled pill: %s", label, row)
		}
		if c := countCell(row); c != "" {
			t.Errorf("%s row carries a count: %s", label, row)
		}
		if strings.Contains(row, "<a ") {
			t.Errorf("%s row contains a link: %s", label, row)
		}
	}

	resp2, err := http.Get(em.URL("/console/gemini"))
	if err != nil {
		t.Fatalf("get /console/gemini: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Errorf("/console/gemini status = %d, want 404", resp2.StatusCode)
	}
}

// TestConsoleConnectPanelSDKTabs verifies the Connect panel renders the Go,
// Python and TypeScript SDK examples with the real emulator host INSIDE each
// example block, not just on the page.
func TestConsoleConnectPanelSDKTabs(t *testing.T) {
	em := testutil.Start(t)
	resp, err := http.Get(em.URL("/console"))
	if err != nil {
		t.Fatalf("get /console: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/console status = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /console body: %v", err)
	}
	page := string(body)

	for _, tab := range []string{`data-tab="go"`, `data-tab="python"`, `data-tab="typescript"`} {
		if !strings.Contains(page, tab) {
			t.Errorf("tab %s missing", tab)
		}
	}

	exampleBlock := func(lang string) string {
		marker := `data-example="` + lang + `"`
		start := strings.Index(page, marker)
		if start < 0 {
			t.Fatalf("example block %s missing", marker)
		}
		rest := page[start:]
		end := strings.Index(rest, "</pre>")
		if end < 0 {
			t.Fatalf("closing </pre> for %s missing", marker)
		}
		return rest[:end]
	}

	goBlock := exampleBlock("go")
	if !strings.Contains(goBlock, "http://"+em.Host+"/storage/v1/") {
		t.Errorf("Go example missing storage endpoint for host %s", em.Host)
	}
	if !strings.Contains(goBlock, "storage.NewClient") {
		t.Errorf("Go example missing storage.NewClient")
	}
	if !strings.Contains(goBlock, "package main") {
		t.Errorf("Go example missing package main")
	}
	if !strings.Contains(goBlock, "func main()") {
		t.Errorf("Go example missing func main()")
	}
	if !strings.Contains(goBlock, "defer client.Close()") {
		t.Errorf("Go example missing defer client.Close()")
	}
	if !strings.Contains(goBlock, "fmt.Println") {
		t.Errorf("Go example missing fmt.Println")
	}

	pythonBlock := exampleBlock("python")
	if !strings.Contains(pythonBlock, "api_endpoint") {
		t.Errorf("Python example missing api_endpoint")
	}
	if !strings.Contains(pythonBlock, "http://"+em.Host) {
		t.Errorf("Python example missing host %s", em.Host)
	}
	if !strings.Contains(pythonBlock, "storage.Client") {
		t.Errorf("Python example missing storage.Client")
	}

	tsBlock := exampleBlock("typescript")
	if !strings.Contains(tsBlock, "apiEndpoint") {
		t.Errorf("TypeScript example missing apiEndpoint")
	}
	if !strings.Contains(tsBlock, "http://"+em.Host) {
		t.Errorf("TypeScript example missing host %s", em.Host)
	}
	if !strings.Contains(tsBlock, "new Storage") {
		t.Errorf("TypeScript example missing new Storage")
	}

	if !strings.Contains(page, "http://"+em.Host+"/storage/v1/") {
		t.Errorf("Go example missing storage endpoint for host %s", em.Host)
	}
	if !strings.Contains(page, "api_endpoint") {
		t.Errorf("Python example missing api_endpoint")
	}
	if !strings.Contains(page, "apiEndpoint") {
		t.Errorf("TypeScript example missing apiEndpoint")
	}
	for _, call := range []string{"storage.NewClient", "storage.Client", "new Storage"} {
		if !strings.Contains(page, call) {
			t.Errorf("client-construction call %q missing", call)
		}
	}
}

// TestConsoleConnectPanelCopyUnchanged verifies the Copy control and the
// export block render unchanged: every export line appears exactly once in
// the page and the tab example content stays out of the copied content.
func TestConsoleConnectPanelCopyUnchanged(t *testing.T) {
	em := testutil.Start(t)
	resp, err := http.Get(em.URL("/console"))
	if err != nil {
		t.Fatalf("get /console: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/console status = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /console body: %v", err)
	}
	page := string(body)

	for _, id := range []string{`id="copy-env"`, `id="connect-lines"`} {
		if !strings.Contains(page, id) {
			t.Errorf("control %s missing", id)
		}
	}

	for _, line := range []string{
		"export STORAGE_EMULATOR_HOST=http://" + em.Host,
		"export GOOGLE_CLOUD_PROJECT=local-project",
		"export GOOGLE_APPLICATION_CREDENTIALS=",
	} {
		if n := strings.Count(page, line); n != 1 {
			t.Errorf("export line %q appears %d times, want exactly 1", line, n)
		}
	}

	start := strings.Index(page, `id="connect-lines"`)
	if start < 0 {
		t.Fatal("id=\"connect-lines\" missing")
	}
	rest := page[start:]
	end := strings.Index(rest, "</pre>")
	if end < 0 {
		t.Fatal("closing </pre> of connect-lines missing")
	}
	exportBlock := rest[:end]
	for _, bad := range []string{"storage.NewClient", "new Storage", "connect-example"} {
		if strings.Contains(exportBlock, bad) {
			t.Errorf("export block contains tab content %q", bad)
		}
	}
}
