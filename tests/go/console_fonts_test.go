package gcplocaltest

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// TestConsoleUsesOnlyEmbeddedFonts verifies the console never reaches for
// the network for fonts: every page and the stylesheet must be free of
// Google Fonts references, and every local .woff2 referenced by the
// stylesheet must serve as font/woff2 with a non-empty body.
func TestConsoleUsesOnlyEmbeddedFonts(t *testing.T) {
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
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if strings.Contains(string(body), "fonts.googleapis.com") || strings.Contains(string(body), "fonts.gstatic.com") {
				t.Errorf("page body references Google Fonts")
			}
		})
	}

	cssResp, err := http.Get(em.URL("/console/static/app.css"))
	if err != nil {
		t.Fatalf("get app.css: %v", err)
	}
	defer cssResp.Body.Close()
	if cssResp.StatusCode != http.StatusOK {
		t.Fatalf("app.css status = %d", cssResp.StatusCode)
	}
	css, err := io.ReadAll(cssResp.Body)
	if err != nil {
		t.Fatalf("read app.css: %v", err)
	}
	if strings.Contains(string(css), "fonts.googleapis.com") || strings.Contains(string(css), "fonts.gstatic.com") {
		t.Error("app.css references Google Fonts")
	}

	matches := regexp.MustCompile(`/console/static/fonts/[A-Za-z0-9._-]+\.woff2`).FindAllString(string(css), -1)
	if len(matches) == 0 {
		t.Fatal("no local font URLs found in app.css")
	}
	seen := make(map[string]bool)
	var urls []string
	for _, m := range matches {
		if !seen[m] {
			seen[m] = true
			urls = append(urls, m)
		}
	}

	var total int
	for _, u := range urls {
		u := u
		t.Run(u, func(t *testing.T) {
			resp, err := http.Get(em.URL(u))
			if err != nil {
				t.Fatalf("get %s: %v", u, err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s status = %d", u, resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "font/woff2") {
				t.Errorf("%s content-type = %q, want font/woff2", u, ct)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read %s: %v", u, err)
			}
			if len(body) == 0 {
				t.Errorf("%s body is empty", u)
			}
			total += len(body)
		})
	}
	if total >= 500*1024 {
		t.Errorf("total font body size = %d bytes, want < 500 KB", total)
	}
}
