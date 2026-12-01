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

// listEntries posts an entries:list and returns the decoded entries.
func listEntries(t *testing.T, base, rawURL string) []map[string]any {
	t.Helper()
	resp, body := doJSON(t, http.MethodPost, rawURL, map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	var lr struct {
		Entries []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(body, &lr); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, body)
	}
	return lr.Entries
}

// entryByPayload finds the first entry with the given textPayload.
func entryByPayload(t *testing.T, entries []map[string]any, payload string) map[string]any {
	t.Helper()
	for _, e := range entries {
		if e["textPayload"] == payload {
			return e
		}
	}
	t.Fatalf("no entry with textPayload %q", payload)
	return nil
}

func TestLoggingEntriesWriteNumericSeverity(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v2"

	resp, body := doJSON(t, http.MethodPost, base+"/entries:write", map[string]any{
		"logName": "projects/local-project/logs/numeric",
		"resource": map[string]any{
			"type": "global",
		},
		"entries": []map[string]any{
			{"severity": 500, "textPayload": "numeric severity"},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("write: %d %s", resp.StatusCode, body)
	}

	got := entryByPayload(t, listEntries(t, base, base+"/entries:list"), "numeric severity")
	if got["severity"] != "ERROR" {
		t.Errorf("default encoding: severity = %v (%T), want \"ERROR\"", got["severity"], got["severity"])
	}
}

func TestLoggingEntriesListIntEnumEncoding(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v2"

	resp, body := doJSON(t, http.MethodPost, base+"/entries:write", map[string]any{
		"logName": "projects/local-project/logs/enum",
		"resource": map[string]any{
			"type": "global",
		},
		"entries": []map[string]any{
			{"severity": "ERROR", "textPayload": "int encoding"},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("write: %d %s", resp.StatusCode, body)
	}

	q := url.Values{}
	q.Set("$alt", "json;enum-encoding=int")
	got := entryByPayload(t, listEntries(t, base, base+"/entries:list?"+q.Encode()), "int encoding")
	n, ok := got["severity"].(float64)
	if !ok || n != 500 {
		t.Errorf("int encoding: severity = %v (%T), want number 500", got["severity"], got["severity"])
	}
}

func TestLoggingEntriesListUnknownNumericSeverity(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v2"

	resp, body := doJSON(t, http.MethodPost, base+"/entries:write", map[string]any{
		"logName": "projects/local-project/logs/unknown",
		"resource": map[string]any{
			"type": "global",
		},
		"entries": []map[string]any{
			{"severity": 999, "textPayload": "unknown numeric"},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("write: %d %s", resp.StatusCode, body)
	}

	// Default encoding: unknown numeric string is emitted as a number.
	got := entryByPayload(t, listEntries(t, base, base+"/entries:list"), "unknown numeric")
	if n, ok := got["severity"].(float64); !ok || n != 999 {
		t.Errorf("default encoding: severity = %v (%T), want number 999", got["severity"], got["severity"])
	}

	// Int encoding: same number.
	q := url.Values{}
	q.Set("$alt", "json;enum-encoding=int")
	got = entryByPayload(t, listEntries(t, base, base+"/entries:list?"+q.Encode()), "unknown numeric")
	if n, ok := got["severity"].(float64); !ok || n != 999 {
		t.Errorf("int encoding: severity = %v (%T), want number 999", got["severity"], got["severity"])
	}
}

func TestLoggingEntriesWriteRejectsBadSeverityType(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v2"

	for _, sev := range []any{true, map[string]any{"name": "ERROR"}, []string{"ERROR"}} {
		resp, body := doJSON(t, http.MethodPost, base+"/entries:write", map[string]any{
			"logName": "projects/local-project/logs/bad",
			"resource": map[string]any{
				"type": "global",
			},
			"entries": []map[string]any{
				{"severity": sev, "textPayload": "bad severity"},
			},
		})
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("severity %v: status = %d, want 400 (body=%s)", sev, resp.StatusCode, body)
		}
	}
}
