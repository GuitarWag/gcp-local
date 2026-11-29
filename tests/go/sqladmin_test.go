package gcplocaltest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
	sqladmin "google.golang.org/api/sqladmin/v1beta4"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// sqladminClient builds a real sqladmin v1beta4 client against the emulator.
// The SDK appends "sql/v1beta4/" to the base path itself, so the endpoint is
// the bare host root.
func sqladminClient(t *testing.T, em *testutil.Emulator) *sqladmin.Service {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	svc, err := sqladmin.NewService(ctx,
		option.WithEndpoint(em.URL("/")),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("sqladmin client: %v", err)
	}
	return svc
}

// sqladminWithInstance starts an emulator and creates one POSTGRES_15
// instance with the SDK. It returns both for tests that also need raw HTTP.
func sqladminWithInstance(t *testing.T, name string) (*testutil.Emulator, *sqladmin.Service) {
	t.Helper()
	em := testutil.Start(t)
	svc := sqladminClient(t, em)
	op, err := svc.Instances.Insert(project, &sqladmin.DatabaseInstance{
		Name:            name,
		DatabaseVersion: "POSTGRES_15",
	}).Do()
	if err != nil {
		t.Fatalf("insert instance %s: %v", name, err)
	}
	if op == nil {
		t.Fatalf("insert instance %s: nil operation", name)
	}
	return em, svc
}

// deleteInstanceRaw removes an instance through the REST surface. The SDK
// Instances.Delete decodes the response body into an Operation, so the
// cascade test uses the same raw helper as cloudsql_test.go.
func deleteInstanceRaw(t *testing.T, em *testutil.Emulator, name string) {
	t.Helper()
	resp, body := doJSON(t, http.MethodDelete,
		em.URL("/sql/v1beta4/projects/"+project+"/instances/"+name), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete instance %s: %d %s", name, resp.StatusCode, body)
	}
}

func wantAPIError(t *testing.T, err error, code int, what string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: want %d, got nil error", what, code)
	}
	var apiErr *googleapi.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("%s: want googleapi.Error, got %v", what, err)
	}
	if apiErr.Code != code {
		t.Fatalf("%s: code %d, want %d (%s)", what, apiErr.Code, code, apiErr.Message)
	}
	if apiErr.Message == "" {
		t.Errorf("%s: empty error message, want repo shape {\"error\":{\"code\":N,\"message\":\"...\"}}", what)
	}
}

// assertOperation checks the fields every mutation operation carries.
// For DATABASE operations target is the database name; for BACKUP
// operations target is the instance name (the real API behavior).
func assertOperation(t *testing.T, op *sqladmin.Operation, opType, target, targetLinkSuffix string) {
	t.Helper()
	if op.Kind != "sql#operation" {
		t.Errorf("op.Kind = %q, want sql#operation", op.Kind)
	}
	if op.Status != "DONE" {
		t.Errorf("op.Status = %q, want DONE", op.Status)
	}
	if op.OperationType != opType {
		t.Errorf("op.OperationType = %q, want %s", op.OperationType, opType)
	}
	if !strings.HasPrefix(op.Name, "projects/"+project+"/operations/op-") {
		t.Errorf("op.Name = %q, want projects/%s/operations/op-...", op.Name, project)
	}
	if op.TargetId != target || op.TargetProject != project {
		t.Errorf("op target = %q/%q, want %s/%s", op.TargetId, op.TargetProject, target, project)
	}
	if targetLinkSuffix != "" && !strings.HasSuffix(op.TargetLink, targetLinkSuffix) {
		t.Errorf("op.TargetLink = %q, want suffix %q", op.TargetLink, targetLinkSuffix)
	}
	if op.User != "local" {
		t.Errorf("op.User = %q, want local", op.User)
	}
	if op.SelfLink == "" {
		t.Errorf("op.SelfLink is empty")
	}
	assertTimestamps(t, "operation", op.InsertTime, op.StartTime, op.EndTime)
}

func assertTimestamps(t *testing.T, what string, fields ...string) {
	t.Helper()
	for _, field := range fields {
		if field == "" {
			t.Errorf("%s timestamp missing", what)
			continue
		}
		if _, err := time.Parse(time.RFC3339, field); err != nil {
			t.Errorf("%s timestamp %q is not RFC3339: %v", what, field, err)
		}
	}
}

func TestSqladminDatabasesInsert(t *testing.T) {
	_, svc := sqladminWithInstance(t, "dbtest")

	op, err := svc.Databases.Insert(project, "dbtest", &sqladmin.Database{
		Name:      "app-db",
		Charset:   "UTF8",
		Collation: "en_US.utf8",
	}).Do()
	if err != nil {
		t.Fatalf("insert database: %v", err)
	}
	assertOperation(t, op, "CREATE_DATABASE", "app-db", "/instances/dbtest/databases/app-db")

	// Duplicate insert conflicts.
	_, err = svc.Databases.Insert(project, "dbtest", &sqladmin.Database{Name: "app-db"}).Do()
	wantAPIError(t, err, http.StatusConflict, "duplicate insert")

	// Insert without a name is a bad request.
	_, err = svc.Databases.Insert(project, "dbtest", &sqladmin.Database{Charset: "UTF8"}).Do()
	wantAPIError(t, err, http.StatusBadRequest, "insert without name")

	// Insert on an unknown instance is 404.
	_, err = svc.Databases.Insert(project, "no-such-instance", &sqladmin.Database{Name: "x"}).Do()
	wantAPIError(t, err, http.StatusNotFound, "insert on unknown instance")
}

func TestSqladminDatabasesGet(t *testing.T) {
	_, svc := sqladminWithInstance(t, "dbtest")

	if _, err := svc.Databases.Insert(project, "dbtest", &sqladmin.Database{
		Name:      "app-db",
		Charset:   "UTF8",
		Collation: "en_US.utf8",
	}).Do(); err != nil {
		t.Fatalf("insert database: %v", err)
	}

	db, err := svc.Databases.Get(project, "dbtest", "app-db").Do()
	if err != nil {
		t.Fatalf("get database: %v", err)
	}
	if db.Kind != "sql#database" {
		t.Errorf("db.Kind = %q, want sql#database", db.Kind)
	}
	if db.Name != "app-db" || db.Charset != "UTF8" || db.Collation != "en_US.utf8" {
		t.Errorf("db = %+v", db)
	}
	if db.Project != project || db.Instance != "dbtest" {
		t.Errorf("db project/instance = %q/%q, want %s/dbtest", db.Project, db.Instance, project)
	}
	if db.SelfLink == "" {
		t.Errorf("db.SelfLink is empty")
	}

	// Unknown database on get is 404.
	_, err = svc.Databases.Get(project, "dbtest", "no-such").Do()
	wantAPIError(t, err, http.StatusNotFound, "get unknown database")
}

func TestSqladminDatabasesList(t *testing.T) {
	_, svc := sqladminWithInstance(t, "fresh")

	// A fresh instance lists zero items, not null.
	list, err := svc.Databases.List(project, "fresh").Do()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if list.Kind != "sql#databasesList" {
		t.Errorf("list.Kind = %q, want sql#databasesList", list.Kind)
	}
	if list.Items == nil {
		t.Errorf("list.Items is nil, want empty slice")
	}
	if len(list.Items) != 0 {
		t.Errorf("list.Items = %+v, want empty", list.Items)
	}

	// Insert out of order; the list comes back sorted by name ascending.
	for _, name := range []string{"zeta", "alpha", "mid"} {
		if _, err := svc.Databases.Insert(project, "fresh", &sqladmin.Database{Name: name}).Do(); err != nil {
			t.Fatalf("insert %s: %v", name, err)
		}
	}
	list, err = svc.Databases.List(project, "fresh").Do()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	got := make([]string, 0, len(list.Items))
	for _, db := range list.Items {
		got = append(got, db.Name)
	}
	want := []string{"alpha", "mid", "zeta"}
	if len(got) != len(want) {
		t.Fatalf("list = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("list = %v, want sorted %v", got, want)
		}
	}

	// List on an unknown instance is 404.
	_, err = svc.Databases.List(project, "no-such-instance").Do()
	wantAPIError(t, err, http.StatusNotFound, "list on unknown instance")
}

func TestSqladminDatabasesUpdatePatch(t *testing.T) {
	_, svc := sqladminWithInstance(t, "dbtest")

	if _, err := svc.Databases.Insert(project, "dbtest", &sqladmin.Database{
		Name:      "app-db",
		Charset:   "UTF8",
		Collation: "en_US.utf8",
	}).Do(); err != nil {
		t.Fatalf("insert database: %v", err)
	}

	// Update replaces charset and collation with the request values.
	op, err := svc.Databases.Update(project, "dbtest", "app-db", &sqladmin.Database{
		Charset:   "SQL_ASCII",
		Collation: "C",
	}).Do()
	if err != nil {
		t.Fatalf("update database: %v", err)
	}
	assertOperation(t, op, "UPDATE_DATABASE", "app-db", "")

	db, err := svc.Databases.Get(project, "dbtest", "app-db").Do()
	if err != nil {
		t.Fatalf("get after update: %v", err)
	}
	if db.Charset != "SQL_ASCII" || db.Collation != "C" {
		t.Errorf("after update charset/collation = %q/%q, want SQL_ASCII/C", db.Charset, db.Collation)
	}

	// Patch overwrites only the fields the body carries.
	op, err = svc.Databases.Patch(project, "dbtest", "app-db", &sqladmin.Database{
		Charset: "UTF8",
	}).Do()
	if err != nil {
		t.Fatalf("patch database: %v", err)
	}
	assertOperation(t, op, "UPDATE_DATABASE", "app-db", "")

	db, err = svc.Databases.Get(project, "dbtest", "app-db").Do()
	if err != nil {
		t.Fatalf("get after patch: %v", err)
	}
	if db.Charset != "UTF8" {
		t.Errorf("after patch charset = %q, want UTF8", db.Charset)
	}
	if db.Collation != "C" {
		t.Errorf("after patch collation = %q, want C (patch must not touch it)", db.Collation)
	}

	// Unknown database on update and patch is 404.
	_, err = svc.Databases.Update(project, "dbtest", "no-such", &sqladmin.Database{Charset: "UTF8"}).Do()
	wantAPIError(t, err, http.StatusNotFound, "update unknown database")
	_, err = svc.Databases.Patch(project, "dbtest", "no-such", &sqladmin.Database{Charset: "UTF8"}).Do()
	wantAPIError(t, err, http.StatusNotFound, "patch unknown database")
}

func TestSqladminDatabasesImmutableName(t *testing.T) {
	_, svc := sqladminWithInstance(t, "dbtest")

	if _, err := svc.Databases.Insert(project, "dbtest", &sqladmin.Database{
		Name: "app-db",
	}).Do(); err != nil {
		t.Fatalf("insert database: %v", err)
	}

	// name/project/instance are immutable: a body with a different name
	// does not rename the database.
	if _, err := svc.Databases.Update(project, "dbtest", "app-db", &sqladmin.Database{
		Name: "renamed",
	}).Do(); err != nil {
		t.Fatalf("update with foreign name: %v", err)
	}
	_, err := svc.Databases.Get(project, "dbtest", "renamed").Do()
	wantAPIError(t, err, http.StatusNotFound, "get renamed database")
	db, err := svc.Databases.Get(project, "dbtest", "app-db").Do()
	if err != nil {
		t.Fatalf("get after rename attempt: %v", err)
	}
	if db.Name != "app-db" {
		t.Errorf("db.Name = %q, want app-db (rename must not happen)", db.Name)
	}
}

func TestSqladminDatabasesDelete(t *testing.T) {
	_, svc := sqladminWithInstance(t, "dbtest")

	if _, err := svc.Databases.Insert(project, "dbtest", &sqladmin.Database{
		Name: "app-db",
	}).Do(); err != nil {
		t.Fatalf("insert database: %v", err)
	}

	op, err := svc.Databases.Delete(project, "dbtest", "app-db").Do()
	if err != nil {
		t.Fatalf("delete database: %v", err)
	}
	assertOperation(t, op, "DELETE_DATABASE", "app-db", "")

	// After delete, Get is 404 and the list no longer has the database.
	_, err = svc.Databases.Get(project, "dbtest", "app-db").Do()
	wantAPIError(t, err, http.StatusNotFound, "get deleted database")
	list, err := svc.Databases.List(project, "dbtest").Do()
	if err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if len(list.Items) != 0 {
		t.Errorf("list after delete has %d items, want 0", len(list.Items))
	}

	// The name is reusable.
	if _, err := svc.Databases.Insert(project, "dbtest", &sqladmin.Database{Name: "app-db"}).Do(); err != nil {
		t.Errorf("reuse deleted name: %v", err)
	}

	// Unknown database on delete is 404.
	_, err = svc.Databases.Delete(project, "dbtest", "no-such").Do()
	wantAPIError(t, err, http.StatusNotFound, "delete unknown database")
}

// backupRunIDFromTargetLink recovers the emulator-assigned id from the
// operation targetLink; the BackupRun id field itself is output-only.
func backupRunIDFromTargetLink(t *testing.T, op *sqladmin.Operation) int64 {
	t.Helper()
	const seg = "/backupRuns/"
	i := strings.LastIndex(op.TargetLink, seg)
	if i < 0 {
		t.Fatalf("op.TargetLink = %q, want ...%s<id>", op.TargetLink, seg)
	}
	id, err := strconv.ParseInt(op.TargetLink[i+len(seg):], 10, 64)
	if err != nil {
		t.Fatalf("backupRun id %q is not an int64: %v", op.TargetLink[i+len(seg):], err)
	}
	return id
}

func assertBackupRun(t *testing.T, run *sqladmin.BackupRun, instance, description string, id int64) {
	t.Helper()
	if run.Kind != "sql#backupRun" {
		t.Errorf("run.Kind = %q, want sql#backupRun", run.Kind)
	}
	if run.Status != "SUCCESSFUL" {
		t.Errorf("run.Status = %q, want SUCCESSFUL", run.Status)
	}
	if run.Instance != instance {
		t.Errorf("run.Instance = %q, want %s", run.Instance, instance)
	}
	if run.Type != "ON_DEMAND" {
		t.Errorf("run.Type = %q, want ON_DEMAND", run.Type)
	}
	if run.Description != description {
		t.Errorf("run.Description = %q, want %s", run.Description, description)
	}
	if id != 0 && run.Id != id {
		t.Errorf("run.Id = %d, want %d", run.Id, id)
	}
	assertTimestamps(t, "backupRun", run.EnqueuedTime, run.WindowStartTime, run.StartTime, run.EndTime)
}

func TestSqladminBackupRunsInsertGet(t *testing.T) {
	em, svc := sqladminWithInstance(t, "bktest")

	op, err := svc.BackupRuns.Insert(project, "bktest", &sqladmin.BackupRun{
		Description: "nightly",
	}).Do()
	if err != nil {
		t.Fatalf("insert backupRun: %v", err)
	}
	assertOperation(t, op, "BACKUP_VOLUME", "bktest", "")
	if op.TargetId != "bktest" {
		t.Errorf("backup op.TargetId = %q, want bktest (the instance name)", op.TargetId)
	}
	firstID := backupRunIDFromTargetLink(t, op)

	run, err := svc.BackupRuns.Get(project, "bktest", firstID).Do()
	if err != nil {
		t.Fatalf("get backupRun: %v", err)
	}
	assertBackupRun(t, run, "bktest", "nightly", firstID)

	// The resource carries no project field; check the raw JSON.
	resp, body := doJSON(t, http.MethodGet,
		em.URL("/sql/v1beta4/projects/"+project+"/instances/bktest/backupRuns/"+strconv.FormatInt(firstID, 10)), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("raw get backupRun: %d %s", resp.StatusCode, body)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("raw get backupRun: %v", err)
	}
	if _, ok := raw["project"]; ok {
		t.Errorf("backupRun JSON has a project field, want none")
	}
}

func TestSqladminBackupRunsListOrder(t *testing.T) {
	_, svc := sqladminWithInstance(t, "bktest")

	insert := func(desc string) int64 {
		t.Helper()
		op, err := svc.BackupRuns.Insert(project, "bktest", &sqladmin.BackupRun{Description: desc}).Do()
		if err != nil {
			t.Fatalf("insert backupRun %q: %v", desc, err)
		}
		return backupRunIDFromTargetLink(t, op)
	}
	firstID := insert("first")
	secondID := insert("second")
	thirdID := insert("third")
	if firstID >= secondID || secondID >= thirdID {
		t.Fatalf("ids are not monotonic: %d, %d, %d", firstID, secondID, thirdID)
	}

	list, err := svc.BackupRuns.List(project, "bktest").Do()
	if err != nil {
		t.Fatalf("list backupRuns: %v", err)
	}
	if list.Kind != "sql#backupRunsList" {
		t.Errorf("list.Kind = %q, want sql#backupRunsList", list.Kind)
	}
	if len(list.Items) != 3 {
		t.Fatalf("list.Items = %+v, want 3 runs", list.Items)
	}
	for i, wantID := range []int64{thirdID, secondID, firstID} {
		if list.Items[i].Id != wantID {
			t.Errorf("list.Items[%d].Id = %d, want %d (newest first)", i, list.Items[i].Id, wantID)
		}
	}
	if list.NextPageToken != "" {
		t.Errorf("unpaged list has NextPageToken %q, want none", list.NextPageToken)
	}
}

func TestSqladminBackupRunsPagination(t *testing.T) {
	_, svc := sqladminWithInstance(t, "bktest")

	var ids []int64
	for i := 0; i < 3; i++ {
		op, err := svc.BackupRuns.Insert(project, "bktest", &sqladmin.BackupRun{}).Do()
		if err != nil {
			t.Fatalf("insert backupRun: %v", err)
		}
		ids = append(ids, backupRunIDFromTargetLink(t, op))
	}

	// maxResults cuts the list and yields a page token; the pages walk the
	// list newest first.
	token := ""
	page := 0
	for {
		call := svc.BackupRuns.List(project, "bktest").MaxResults(1)
		if token != "" {
			call = call.PageToken(token)
		}
		got, err := call.Do()
		if err != nil {
			t.Fatalf("page %d: %v", page+1, err)
		}
		if len(got.Items) != 1 {
			t.Fatalf("page %d has %d items, want 1", page+1, len(got.Items))
		}
		if got.Items[0].Id != ids[len(ids)-1-page] {
			t.Errorf("page %d id = %d, want %d", page+1, got.Items[0].Id, ids[len(ids)-1-page])
		}
		token = got.NextPageToken
		page++
		if token == "" {
			break
		}
	}
	if page != 3 {
		t.Errorf("walked %d pages, want 3", page)
	}
}

func TestSqladminBackupRunsDelete(t *testing.T) {
	_, svc := sqladminWithInstance(t, "bktest")

	op, err := svc.BackupRuns.Insert(project, "bktest", &sqladmin.BackupRun{}).Do()
	if err != nil {
		t.Fatalf("insert backupRun: %v", err)
	}
	id := backupRunIDFromTargetLink(t, op)

	opDel, err := svc.BackupRuns.Delete(project, "bktest", id).Do()
	if err != nil {
		t.Fatalf("delete backupRun: %v", err)
	}
	assertOperation(t, opDel, "DELETE_BACKUP", "bktest", "")
	if opDel.TargetId != "bktest" {
		t.Errorf("backup delete op.TargetId = %q, want bktest (the instance name)", opDel.TargetId)
	}

	// After delete, Get is 404.
	_, err = svc.BackupRuns.Get(project, "bktest", id).Do()
	wantAPIError(t, err, http.StatusNotFound, "get deleted backupRun")
}

func TestSqladminBackupRunsErrors(t *testing.T) {
	_, svc := sqladminWithInstance(t, "bktest")

	// Unknown backup run ids are 404 on get and delete.
	_, err := svc.BackupRuns.Get(project, "bktest", 424242).Do()
	wantAPIError(t, err, http.StatusNotFound, "get unknown backupRun")
	_, err = svc.BackupRuns.Delete(project, "bktest", 424242).Do()
	wantAPIError(t, err, http.StatusNotFound, "delete unknown backupRun")

	// BackupRuns calls against an unknown instance are 404.
	_, err = svc.BackupRuns.List(project, "no-such-instance").Do()
	wantAPIError(t, err, http.StatusNotFound, "list on unknown instance")
	_, err = svc.BackupRuns.Insert(project, "no-such-instance", &sqladmin.BackupRun{}).Do()
	wantAPIError(t, err, http.StatusNotFound, "insert on unknown instance")
}

// assertFlag checks the catalog fields one flag must carry.
func assertFlag(t *testing.T, f *sqladmin.Flag, name, flagType string, minValue, maxValue int64, hasBounds, restart bool) {
	t.Helper()
	if f.Kind != "sql#flag" {
		t.Errorf("%s Kind = %q, want sql#flag", name, f.Kind)
	}
	if f.Type != flagType {
		t.Errorf("%s Type = %q, want %s", name, f.Type, flagType)
	}
	if len(f.AppliesTo) == 0 {
		t.Errorf("%s has empty AppliesTo", name)
	}
	if f.RequiresRestart != restart {
		t.Errorf("%s RequiresRestart = %v, want %v", name, f.RequiresRestart, restart)
	}
	if hasBounds && (f.MinValue != minValue || f.MaxValue != maxValue) {
		t.Errorf("%s bounds = %d..%d, want %d..%d", name, f.MinValue, f.MaxValue, minValue, maxValue)
	}
}

func TestSqladminFlagsList(t *testing.T) {
	_, svc := sqladminWithInstance(t, "fltest")

	list, err := svc.Flags.List().Do()
	if err != nil {
		t.Fatalf("flags list: %v", err)
	}
	if list.Kind != "sql#flagsList" {
		t.Errorf("list.Kind = %q, want sql#flagsList", list.Kind)
	}
	byName := map[string]*sqladmin.Flag{}
	for _, f := range list.Items {
		byName[f.Name] = f
	}
	type wantFlag struct {
		name      string
		flagType  string
		minValue  int64
		maxValue  int64
		hasBounds bool
		restart   bool
	}
	want := []wantFlag{
		{"max_connections", "INTEGER", 1, 100000, true, true},
		{"autocommit", "BOOLEAN", 0, 0, false, true},
		{"character_set_server", "STRING", 0, 0, false, false},
		{"sql_mode", "STRING", 0, 0, false, false},
		{"wait_timeout", "INTEGER", 1, 2147483, true, false},
		{"standard_conforming_strings", "BOOLEAN", 0, 0, false, false},
		{"log_min_duration_statement", "INTEGER", -1, 2147483, true, false},
	}
	for _, w := range want {
		f, ok := byName[w.name]
		if !ok {
			t.Errorf("flags list misses %s", w.name)
			continue
		}
		assertFlag(t, f, w.name, w.flagType, w.minValue, w.maxValue, w.hasBounds, w.restart)
	}
}

func TestSqladminFlagsDatabaseVersion(t *testing.T) {
	_, svc := sqladminWithInstance(t, "fltest")

	// databaseVersion keeps only flags whose appliesTo holds that version.
	pg, err := svc.Flags.List().DatabaseVersion("POSTGRES_15").Do()
	if err != nil {
		t.Fatalf("flags list POSTGRES_15: %v", err)
	}
	pgWant := map[string]bool{
		"autocommit":                  true,
		"standard_conforming_strings": true,
		"log_min_duration_statement":  true,
	}
	if len(pg.Items) != len(pgWant) {
		t.Errorf("POSTGRES_15 flags = %d items, want %d", len(pg.Items), len(pgWant))
	}
	for _, f := range pg.Items {
		if !pgWant[f.Name] {
			t.Errorf("POSTGRES_15 flags include %s, want only %v", f.Name, pgWant)
		}
	}

	// An unknown version yields empty items, not an error.
	none, err := svc.Flags.List().DatabaseVersion("NO_SUCH_VERSION").Do()
	if err != nil {
		t.Fatalf("flags list unknown version: %v", err)
	}
	if len(none.Items) != 0 {
		t.Errorf("unknown version flags = %+v, want empty", none.Items)
	}
}

func TestSqladminOperationsGet(t *testing.T) {
	_, svc := sqladminWithInstance(t, "optest")

	op, err := svc.Databases.Insert(project, "optest", &sqladmin.Database{Name: "op-db"}).Do()
	if err != nil {
		t.Fatalf("insert database: %v", err)
	}

	// The SDK expands the full resource name into the path, so the request
	// path doubles to .../operations/projects/{p}/operations/{id}. The
	// handler must resolve the id after the last /operations/ boundary.
	full, err := svc.Operations.Get(project, op.Name).Do()
	if err != nil {
		t.Fatalf("get operation by full name %q: %v", op.Name, err)
	}
	if full.Status != "DONE" {
		t.Errorf("full name get Status = %q, want DONE", full.Status)
	}
	if full.Name != op.Name {
		t.Errorf("full name get Name = %q, want %q", full.Name, op.Name)
	}
	if full.OperationType != "CREATE_DATABASE" {
		t.Errorf("full name get OperationType = %q, want CREATE_DATABASE", full.OperationType)
	}

	// The bare id form resolves to the same operation.
	segments := strings.Split(op.Name, "/")
	bareID := segments[len(segments)-1]
	bare, err := svc.Operations.Get(project, bareID).Do()
	if err != nil {
		t.Fatalf("get operation by bare id %q: %v", bareID, err)
	}
	if bare.Name != op.Name || bare.OperationType != full.OperationType {
		t.Errorf("bare id get = %+v, want same operation as %+v", bare, full)
	}

	// Unknown operations are 404.
	_, err = svc.Operations.Get(project, "op-999999").Do()
	wantAPIError(t, err, http.StatusNotFound, "get unknown operation")
}

func TestSqladminOperationsOutliveInstance(t *testing.T) {
	em, svc := sqladminWithInstance(t, "optest")

	op, err := svc.Databases.Insert(project, "optest", &sqladmin.Database{Name: "op-db"}).Do()
	if err != nil {
		t.Fatalf("insert database: %v", err)
	}

	// Operations stay readable after the instance is gone.
	deleteInstanceRaw(t, em, "optest")
	after, err := svc.Operations.Get(project, op.Name).Do()
	if err != nil {
		t.Fatalf("get operation after instance delete: %v", err)
	}
	if after.Status != "DONE" || after.Name != op.Name {
		t.Errorf("operation after instance delete = %+v, want DONE %q", after, op.Name)
	}
}

func TestSqladminCascadeRecreate(t *testing.T) {
	em, svc := sqladminWithInstance(t, "cascade-1")

	if _, err := svc.Databases.Insert(project, "cascade-1", &sqladmin.Database{
		Name: "c-db",
	}).Do(); err != nil {
		t.Fatalf("insert database: %v", err)
	}

	deleteInstanceRaw(t, em, "cascade-1")
	_, svc = sqladminWithInstance(t, "cascade-1")

	// The recreated instance starts with no databases.
	list, err := svc.Databases.List(project, "cascade-1").Do()
	if err != nil {
		t.Fatalf("list after recreate: %v", err)
	}
	if len(list.Items) != 0 {
		t.Errorf("list after recreate = %+v, want empty", list.Items)
	}
	if list.Items == nil {
		t.Errorf("list after recreate is nil, want empty slice")
	}
}
