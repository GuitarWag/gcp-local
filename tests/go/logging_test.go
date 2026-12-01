package gcplocaltest

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

func TestLoggingWriteAndList(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v2"

	resp, body := doJSON(t, http.MethodPost, base+"/entries:write", map[string]any{
		"logName": "projects/local-project/logs/test",
		"resource": map[string]any{
			"type": "global",
		},
		"entries": []map[string]any{
			{"severity": "INFO", "textPayload": "hello"},
			{"severity": "WARNING", "textPayload": "world"},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("write: %d %s", resp.StatusCode, body)
	}

	resp, body = doJSON(t, http.MethodPost, base+"/entries:list", map[string]any{
		"resourceNames": []string{"projects/local-project"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	var lr struct {
		Entries []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(body, &lr); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(lr.Entries) < 2 {
		t.Errorf("expected ≥2 entries, got %d", len(lr.Entries))
	}
}

// listProjectLogs GETs /v2/projects/local-project/logs with one
// resourceNames value and returns the decoded logNames.
func listProjectLogs(t *testing.T, base, resourceName string) []string {
	t.Helper()
	resp, body := doJSON(t, http.MethodGet,
		base+"/projects/local-project/logs?resourceNames="+url.QueryEscape(resourceName), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logs.list: %d %s", resp.StatusCode, body)
	}
	var lr struct {
		LogNames []string `json:"logNames"`
	}
	if err := json.Unmarshal(body, &lr); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, body)
	}
	return lr.LogNames
}

func TestLoggingListResourceNames(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v2"
	for _, name := range []string{"foo", "bar"} {
		resp, body := doJSON(t, http.MethodPost, base+"/entries:write", map[string]any{
			"logName":  "projects/local-project/logs/" + name,
			"resource": map[string]any{"type": "global"},
			"entries":  []map[string]any{{"severity": "INFO", "textPayload": name}},
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("write %s: %d %s", name, resp.StatusCode, body)
		}
	}
	// The parent stays in the match set, so a resourceNames value never
	// narrows the project log list, whether it names the parent or one log.
	want := "projects/local-project/logs/bar,projects/local-project/logs/foo"
	for _, rn := range []string{"projects/local-project", "projects/local-project/logs/foo"} {
		if got := strings.Join(listProjectLogs(t, base, rn), ","); got != want {
			t.Errorf("resourceNames=%s: logNames = %q, want %q", rn, got, want)
		}
	}
}
