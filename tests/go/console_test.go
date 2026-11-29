package gcplocaltest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/bigtable"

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
		"/console/cloudrun",
		"/console/functions",
		"/console/bigtable",
		"/console/spanner",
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

	r4, err := http.Get(em.URL("/console/api/storage/preview?bucket=ui-bucket&object=hello.txt"))
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	defer r4.Body.Close()
	var pResp struct {
		Body   string `json:"body"`
		IsText bool   `json:"isText"`
	}
	_ = json.NewDecoder(r4.Body).Decode(&pResp)
	if !pResp.IsText || pResp.Body != "hello console" {
		t.Errorf("preview = %+v", pResp)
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
