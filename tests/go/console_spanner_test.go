package gcplocaltest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	adminpb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	sppb "cloud.google.com/go/spanner/apiv1/spannerpb"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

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
