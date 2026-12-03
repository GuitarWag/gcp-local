package gcplocaltest

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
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

func TestSqladminUsersInsertGet(t *testing.T) {
	em, svc := sqladminWithInstance(t, "utest")

	op, err := svc.Users.Insert(project, "utest", &sqladmin.User{
		Name:     "app-user",
		Host:     "%",
		Password: "s3cr3t-password",
	}).Do()
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	assertOperation(t, op, "CREATE_USER", "app-user", "/users/app-user")

	user, err := svc.Users.Get(project, "utest", "app-user").Do()
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if user.Kind != "sql#user" {
		t.Errorf("user.Kind = %q, want sql#user", user.Kind)
	}
	if user.Name != "app-user" || user.Host != "%" || user.Project != project || user.Instance != "utest" {
		t.Errorf("user = %+v", user)
	}
	if user.Password != "" {
		t.Errorf("password leaked in response: %q", user.Password)
	}
	if user.DatabaseRoles == nil || user.ServerRoles == nil {
		t.Errorf("roles = %v/%v, want non-nil slices", user.DatabaseRoles, user.ServerRoles)
	}

	// The password never appears anywhere in the response body.
	resp, body := doJSON(t, http.MethodGet,
		em.URL("/sql/v1beta4/projects/"+project+"/instances/utest/users/app-user"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("raw get user: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(string(body), "s3cr3t-password") {
		t.Errorf("password leaked in get response: %s", body)
	}
	if !strings.Contains(string(body), `"selfLink":"http`) {
		t.Errorf("get response has no selfLink: %s", body)
	}

	// Duplicate insert conflicts.
	_, err = svc.Users.Insert(project, "utest", &sqladmin.User{Name: "app-user"}).Do()
	wantAPIError(t, err, http.StatusConflict, "duplicate insert")

	// Insert without a name is a bad request.
	_, err = svc.Users.Insert(project, "utest", &sqladmin.User{}).Do()
	wantAPIError(t, err, http.StatusBadRequest, "insert without name")

	// Insert on an unknown instance is 404.
	_, err = svc.Users.Insert(project, "no-such-instance", &sqladmin.User{Name: "x"}).Do()
	wantAPIError(t, err, http.StatusNotFound, "insert on unknown instance")

	// Unknown user on get is 404.
	_, err = svc.Users.Get(project, "utest", "no-such-user").Do()
	wantAPIError(t, err, http.StatusNotFound, "get unknown user")
}

func TestSqladminUsersList(t *testing.T) {
	_, svc := sqladminWithInstance(t, "ulist")

	list, err := svc.Users.List(project, "ulist").Do()
	if err != nil {
		t.Fatalf("list users: %v", err)
	}
	if list.Kind != "sql#usersList" {
		t.Errorf("list.Kind = %q, want sql#usersList", list.Kind)
	}
	if list.Items == nil {
		t.Errorf("list.Items is nil, want empty slice")
	}
	if len(list.Items) != 0 {
		t.Errorf("list.Items = %+v, want empty", list.Items)
	}

	// Insert out of order; the list comes back sorted by name ascending.
	for _, name := range []string{"zeta", "alpha", "mid"} {
		if _, err := svc.Users.Insert(project, "ulist", &sqladmin.User{Name: name}).Do(); err != nil {
			t.Fatalf("insert %s: %v", name, err)
		}
	}
	list, err = svc.Users.List(project, "ulist").Do()
	if err != nil {
		t.Fatalf("list users: %v", err)
	}
	got := make([]string, 0, len(list.Items))
	for _, u := range list.Items {
		if u.Kind != "sql#user" {
			t.Errorf("item.Kind = %q, want sql#user", u.Kind)
		}
		got = append(got, u.Name)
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
	_, err = svc.Users.List(project, "no-such-instance").Do()
	wantAPIError(t, err, http.StatusNotFound, "list on unknown instance")
}

func TestSqladminUsersUpdate(t *testing.T) {
	_, svc := sqladminWithInstance(t, "uupdate")

	if _, err := svc.Users.Insert(project, "uupdate", &sqladmin.User{
		Name: "app-user",
		Host: "%",
	}).Do(); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	// Body-name fallback: the user name travels only in the body, the roles
	// come from query params.
	op, err := svc.Users.Update(project, "uupdate", &sqladmin.User{Name: "app-user"}).
		DatabaseRoles("db_read").
		ServerRoles("srv_admin").
		Do()
	if err != nil {
		t.Fatalf("update user: %v", err)
	}
	assertOperation(t, op, "UPDATE_USER", "app-user", "")

	user, err := svc.Users.Get(project, "uupdate", "app-user").Do()
	if err != nil {
		t.Fatalf("get after update: %v", err)
	}
	if len(user.DatabaseRoles) != 1 || user.DatabaseRoles[0] != "db_read" {
		t.Errorf("databaseRoles = %v, want [db_read]", user.DatabaseRoles)
	}
	if len(user.ServerRoles) != 1 || user.ServerRoles[0] != "srv_admin" {
		t.Errorf("serverRoles = %v, want [srv_admin]", user.ServerRoles)
	}

	// A second update appends roles.
	_, err = svc.Users.Update(project, "uupdate", &sqladmin.User{Name: "app-user"}).
		DatabaseRoles("db_write").
		Do()
	if err != nil {
		t.Fatalf("update with appended role: %v", err)
	}
	user, err = svc.Users.Get(project, "uupdate", "app-user").Do()
	if err != nil {
		t.Fatalf("get after append: %v", err)
	}
	if len(user.DatabaseRoles) != 2 || user.DatabaseRoles[0] != "db_read" || user.DatabaseRoles[1] != "db_write" {
		t.Errorf("databaseRoles = %v, want [db_read db_write]", user.DatabaseRoles)
	}

	// revokeExistingRoles replaces the set outright.
	_, err = svc.Users.Update(project, "uupdate", &sqladmin.User{Name: "app-user"}).
		RevokeExistingRoles(true).
		DatabaseRoles("db_only").
		Do()
	if err != nil {
		t.Fatalf("update with revoke: %v", err)
	}
	user, err = svc.Users.Get(project, "uupdate", "app-user").Do()
	if err != nil {
		t.Fatalf("get after revoke: %v", err)
	}
	if len(user.DatabaseRoles) != 1 || user.DatabaseRoles[0] != "db_only" {
		t.Errorf("databaseRoles = %v, want [db_only]", user.DatabaseRoles)
	}

	// Revoke with no roles revokes every existing database role.
	_, err = svc.Users.Update(project, "uupdate", &sqladmin.User{Name: "app-user"}).
		RevokeExistingRoles(true).
		Do()
	if err != nil {
		t.Fatalf("update with empty revoke: %v", err)
	}
	user, err = svc.Users.Get(project, "uupdate", "app-user").Do()
	if err != nil {
		t.Fatalf("get after empty revoke: %v", err)
	}
	if len(user.DatabaseRoles) != 0 {
		t.Errorf("databaseRoles = %v, want empty", user.DatabaseRoles)
	}
	if len(user.ServerRoles) != 1 || user.ServerRoles[0] != "srv_admin" {
		t.Errorf("serverRoles = %v, want [srv_admin]", user.ServerRoles)
	}

	// Update on a name that does not exist creates the user.
	op, err = svc.Users.Update(project, "uupdate", &sqladmin.User{}).
		Name("brand-new").
		DatabaseRoles("db_read").
		Do()
	if err != nil {
		t.Fatalf("update creating user: %v", err)
	}
	assertOperation(t, op, "UPDATE_USER", "brand-new", "")
	user, err = svc.Users.Get(project, "uupdate", "brand-new").Do()
	if err != nil {
		t.Fatalf("get created user: %v", err)
	}
	if len(user.DatabaseRoles) != 1 || user.DatabaseRoles[0] != "db_read" {
		t.Errorf("brand-new databaseRoles = %v, want [db_read]", user.DatabaseRoles)
	}

	// The host is immutable: a query param host that differs from the stored
	// host answers 400.
	_, err = svc.Users.Update(project, "uupdate", &sqladmin.User{Name: "app-user"}).
		Host("localhost").
		Do()
	wantAPIError(t, err, http.StatusBadRequest, "host mismatch")

	// The same host passes.
	if _, err := svc.Users.Update(project, "uupdate", &sqladmin.User{Name: "app-user"}).
		Host("%").
		Do(); err != nil {
		t.Fatalf("update with same host: %v", err)
	}
}

func TestSqladminUsersDelete(t *testing.T) {
	_, svc := sqladminWithInstance(t, "udelete")

	if _, err := svc.Users.Insert(project, "udelete", &sqladmin.User{Name: "to-delete"}).Do(); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	op, err := svc.Users.Delete(project, "udelete").Name("to-delete").Do()
	if err != nil {
		t.Fatalf("delete user: %v", err)
	}
	assertOperation(t, op, "DELETE_USER", "to-delete", "/users/to-delete")

	// After delete, get is 404 and the list no longer has the user.
	_, err = svc.Users.Get(project, "udelete", "to-delete").Do()
	wantAPIError(t, err, http.StatusNotFound, "get deleted user")
	list, err := svc.Users.List(project, "udelete").Do()
	if err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if len(list.Items) != 0 {
		t.Errorf("list after delete has %d items, want 0", len(list.Items))
	}

	// Delete without a name is a bad request.
	_, err = svc.Users.Delete(project, "udelete").Do()
	wantAPIError(t, err, http.StatusBadRequest, "delete without name")

	// Delete of an unknown user is 404.
	_, err = svc.Users.Delete(project, "udelete").Name("no-such-user").Do()
	wantAPIError(t, err, http.StatusNotFound, "delete unknown user")
}

func TestSqladminSslCertsInsertGet(t *testing.T) {
	_, svc := sqladminWithInstance(t, "ssltest")

	res, err := svc.SslCerts.Insert(project, "ssltest", &sqladmin.SslCertsInsertRequest{
		CommonName: "my-cert",
	}).Do()
	if err != nil {
		t.Fatalf("insert sslCert: %v", err)
	}
	if res.Kind != "sql#sslCertsInsert" {
		t.Errorf("res.Kind = %q, want sql#sslCertsInsert", res.Kind)
	}
	if res.ClientCert == nil || res.ClientCert.CertInfo == nil {
		t.Fatalf("res.ClientCert is nil: %+v", res)
	}
	info := res.ClientCert.CertInfo
	if info.Kind != "sql#sslCert" {
		t.Errorf("certInfo.Kind = %q, want sql#sslCert", info.Kind)
	}
	if info.Cert == "" {
		t.Errorf("certInfo.Cert is empty")
	}
	if info.CommonName != "my-cert" {
		t.Errorf("certInfo.CommonName = %q, want my-cert", info.CommonName)
	}
	if info.Instance != "ssltest" {
		t.Errorf("certInfo.Instance = %q, want ssltest", info.Instance)
	}
	if info.Sha1Fingerprint == "" {
		t.Errorf("certInfo.Sha1Fingerprint is empty")
	}
	// The fingerprint is the sha1 hex of the cert PEM.
	h := sha1.Sum([]byte(info.Cert))
	if info.Sha1Fingerprint != hex.EncodeToString(h[:]) {
		t.Errorf("certInfo.Sha1Fingerprint = %q, want %q", info.Sha1Fingerprint, hex.EncodeToString(h[:]))
	}
	if res.ClientCert.CertPrivateKey == "" {
		t.Errorf("certPrivateKey is empty")
	}
	if res.ServerCaCert == nil || res.ServerCaCert.Cert == "" {
		t.Errorf("serverCaCert is missing: %+v", res.ServerCaCert)
	}
	if res.Operation == nil || res.Operation.Status != "DONE" {
		t.Errorf("op.Status = %+v, want DONE", res.Operation)
	} else if res.Operation.OperationType != "SQL_OPERATION_TYPE_UNSPECIFIED" {
		t.Errorf("op.OperationType = %q, want SQL_OPERATION_TYPE_UNSPECIFIED", res.Operation.OperationType)
	}

	// Insert without commonName is a bad request.
	_, err = svc.SslCerts.Insert(project, "ssltest", &sqladmin.SslCertsInsertRequest{}).Do()
	wantAPIError(t, err, http.StatusBadRequest, "insert without commonName")

	// Get the stored cert by fingerprint.
	got, err := svc.SslCerts.Get(project, "ssltest", info.Sha1Fingerprint).Do()
	if err != nil {
		t.Fatalf("get sslCert: %v", err)
	}
	if got.Sha1Fingerprint != info.Sha1Fingerprint || got.CommonName != "my-cert" {
		t.Errorf("get = %+v", got)
	}

	// Unknown fingerprint on get is 404.
	_, err = svc.SslCerts.Get(project, "ssltest", "0000000000000000000000000000000000000000").Do()
	wantAPIError(t, err, http.StatusNotFound, "get unknown sslCert")

	// List on an unknown instance is 404.
	_, err = svc.SslCerts.Get(project, "no-such-instance", "whatever").Do()
	wantAPIError(t, err, http.StatusNotFound, "get on unknown instance")
}

func TestSqladminSslCertsList(t *testing.T) {
	_, svc := sqladminWithInstance(t, "ssltest")

	list, err := svc.SslCerts.List(project, "ssltest").Do()
	if err != nil {
		t.Fatalf("list sslCerts: %v", err)
	}
	if list.Kind != "sql#sslCertsList" {
		t.Errorf("list.Kind = %q, want sql#sslCertsList", list.Kind)
	}
	if list.Items == nil {
		t.Errorf("list.Items is nil, want empty slice")
	}
	if len(list.Items) != 0 {
		t.Errorf("list.Items = %+v, want empty", list.Items)
	}

	for _, name := range []string{"beta", "alpha", "gamma"} {
		if _, err := svc.SslCerts.Insert(project, "ssltest", &sqladmin.SslCertsInsertRequest{CommonName: name}).Do(); err != nil {
			t.Fatalf("insert %s: %v", name, err)
		}
	}
	list, err = svc.SslCerts.List(project, "ssltest").Do()
	if err != nil {
		t.Fatalf("list sslCerts: %v", err)
	}
	if len(list.Items) != 3 {
		t.Fatalf("list.Items has %d items, want 3", len(list.Items))
	}
	for i, c := range list.Items {
		if c.Kind != "sql#sslCert" {
			t.Errorf("item %d Kind = %q, want sql#sslCert", i, c.Kind)
		}
		if c.Instance != "ssltest" {
			t.Errorf("item %d Instance = %q, want ssltest", i, c.Instance)
		}
		if i > 0 && list.Items[i-1].Sha1Fingerprint >= c.Sha1Fingerprint {
			t.Errorf("list is not sorted by sha1Fingerprint: %s >= %s",
				list.Items[i-1].Sha1Fingerprint, c.Sha1Fingerprint)
		}
	}

	// List on an unknown instance is 404.
	_, err = svc.SslCerts.List(project, "no-such-instance").Do()
	wantAPIError(t, err, http.StatusNotFound, "list on unknown instance")
}

func TestSqladminSslCertsDelete(t *testing.T) {
	_, svc := sqladminWithInstance(t, "ssltest")

	res, err := svc.SslCerts.Insert(project, "ssltest", &sqladmin.SslCertsInsertRequest{
		CommonName: "to-delete",
	}).Do()
	if err != nil {
		t.Fatalf("insert sslCert: %v", err)
	}
	fp := res.ClientCert.CertInfo.Sha1Fingerprint

	op, err := svc.SslCerts.Delete(project, "ssltest", fp).Do()
	if err != nil {
		t.Fatalf("delete sslCert: %v", err)
	}
	assertOperation(t, op, "SQL_OPERATION_TYPE_UNSPECIFIED", fp, "/sslCerts/"+fp)

	// After delete, get is 404 and the list no longer has the cert.
	_, err = svc.SslCerts.Get(project, "ssltest", fp).Do()
	wantAPIError(t, err, http.StatusNotFound, "get deleted sslCert")
	list, err := svc.SslCerts.List(project, "ssltest").Do()
	if err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if len(list.Items) != 0 {
		t.Errorf("list after delete has %d items, want 0", len(list.Items))
	}

	// Delete of an unknown fingerprint is 404.
	_, err = svc.SslCerts.Delete(project, "ssltest", "0000000000000000000000000000000000000000").Do()
	wantAPIError(t, err, http.StatusNotFound, "delete unknown sslCert")
}

func TestSqladminSslCertsCreateEphemeral(t *testing.T) {
	_, svc := sqladminWithInstance(t, "ssltest")

	cert, err := svc.SslCerts.CreateEphemeral(project, "ssltest", &sqladmin.SslCertsCreateEphemeralRequest{}).Do()
	if err != nil {
		t.Fatalf("createEphemeral: %v", err)
	}
	if cert.Kind != "sql#sslCert" {
		t.Errorf("cert.Kind = %q, want sql#sslCert", cert.Kind)
	}
	if cert.Cert == "" {
		t.Errorf("cert.Cert is empty")
	}
	if !strings.HasPrefix(cert.CommonName, "ephemeral-") {
		t.Errorf("cert.CommonName = %q, want ephemeral-*", cert.CommonName)
	}
	if cert.Instance != "ssltest" {
		t.Errorf("cert.Instance = %q, want ssltest", cert.Instance)
	}
	if cert.Sha1Fingerprint == "" {
		t.Errorf("cert.Sha1Fingerprint is empty")
	}

	// The cert is not persisted: get and list do not see it.
	_, err = svc.SslCerts.Get(project, "ssltest", cert.Sha1Fingerprint).Do()
	wantAPIError(t, err, http.StatusNotFound, "get ephemeral cert")
	list, err := svc.SslCerts.List(project, "ssltest").Do()
	if err != nil {
		t.Fatalf("list after ephemeral: %v", err)
	}
	if len(list.Items) != 0 {
		t.Errorf("ephemeral cert appears in list: %+v", list.Items)
	}

	// Unknown instance is 404.
	_, err = svc.SslCerts.CreateEphemeral(project, "no-such-instance", &sqladmin.SslCertsCreateEphemeralRequest{}).Do()
	wantAPIError(t, err, http.StatusNotFound, "ephemeral on unknown instance")
}

func TestSqladminTiersList(t *testing.T) {
	em, svc := sqladminWithInstance(t, "tiertest")

	list, err := svc.Tiers.List(project).Do()
	if err != nil {
		t.Fatalf("tiers list: %v", err)
	}
	if list.Kind != "sql#tiersList" {
		t.Errorf("list.Kind = %q, want sql#tiersList", list.Kind)
	}
	if len(list.Items) < 5 {
		t.Fatalf("list.Items has %d items, want at least 5", len(list.Items))
	}
	for _, tier := range list.Items {
		if tier.Kind != "sql#tier" {
			t.Errorf("tier.Kind = %q, want sql#tier", tier.Kind)
		}
		if tier.Tier == "" {
			t.Errorf("tier.Tier is empty")
		}
		if tier.RAM <= 0 {
			t.Errorf("tier %s RAM = %d, want positive", tier.Tier, tier.RAM)
		}
		if tier.DiskQuota <= 0 {
			t.Errorf("tier %s DiskQuota = %d, want positive", tier.Tier, tier.DiskQuota)
		}
		if len(tier.Region) == 0 {
			t.Errorf("tier %s has no regions", tier.Tier)
		}
	}

	// RAM and DiskQuota travel as strings in the wire shape.
	resp, body := doJSON(t, http.MethodGet, em.URL("/sql/v1beta4/projects/"+project+"/tiers"), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("raw tiers list: %d %s", resp.StatusCode, body)
	}
	var raw struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("raw tiers list: %v", err)
	}
	if len(raw.Items) == 0 {
		t.Fatalf("raw tiers list has no items")
	}
	for _, item := range raw.Items {
		if _, ok := item["RAM"].(string); !ok {
			t.Errorf("RAM = %v (%T), want string", item["RAM"], item["RAM"])
		}
		if _, ok := item["DiskQuota"].(string); !ok {
			t.Errorf("DiskQuota = %v (%T), want string", item["DiskQuota"], item["DiskQuota"])
		}
	}
}

func TestSqladminInstanceLifecycle(t *testing.T) {
	_, svc := sqladminWithInstance(t, "lifecycle")

	lifecycle := []struct {
		name   string
		call   func() (*sqladmin.Operation, error)
		opType string
		target string
	}{
		{"restart", func() (*sqladmin.Operation, error) {
			return svc.Instances.Restart(project, "lifecycle").Do()
		}, "RESTART", "lifecycle"},
		{"failover", func() (*sqladmin.Operation, error) {
			return svc.Instances.Failover(project, "lifecycle", &sqladmin.InstancesFailoverRequest{
				FailoverContext: &sqladmin.FailoverContext{Kind: "sql#failoverContext", SettingsVersion: 7},
			}).Do()
		}, "FAILOVER", "lifecycle"},
		{"promoteReplica", func() (*sqladmin.Operation, error) {
			return svc.Instances.PromoteReplica(project, "lifecycle").Failover(true).Do()
		}, "PROMOTE_REPLICA", "lifecycle"},
		{"startReplica", func() (*sqladmin.Operation, error) {
			return svc.Instances.StartReplica(project, "lifecycle").Do()
		}, "START_REPLICA", "lifecycle"},
		{"stopReplica", func() (*sqladmin.Operation, error) {
			return svc.Instances.StopReplica(project, "lifecycle").Do()
		}, "STOP_REPLICA", "lifecycle"},
		{"clone", func() (*sqladmin.Operation, error) {
			return svc.Instances.Clone(project, "lifecycle", &sqladmin.InstancesCloneRequest{}).Do()
		}, "CLONE", "lifecycle"},
	}
	for _, tc := range lifecycle {
		t.Run(tc.name, func(t *testing.T) {
			op, err := tc.call()
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			assertOperation(t, op, tc.opType, tc.target, "")

			// operations.get polls the operation DONE on first read.
			full, err := svc.Operations.Get(project, op.Name).Do()
			if err != nil {
				t.Fatalf("poll %s: %v", tc.name, err)
			}
			if full.Status != "DONE" {
				t.Errorf("poll %s: Status = %q, want DONE", tc.name, full.Status)
			}
			if full.Name != op.Name {
				t.Errorf("poll %s: Name = %q, want %q", tc.name, full.Name, op.Name)
			}
		})
	}

	// Clone with a destination name records the destination as the target.
	op, err := svc.Instances.Clone(project, "lifecycle", &sqladmin.InstancesCloneRequest{
		CloneContext: &sqladmin.CloneContext{DestinationInstanceName: "clone-dst"},
	}).Do()
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	assertOperation(t, op, "CLONE", "clone-dst", "/instances/clone-dst")

	// Clone on an unknown instance is 404.
	_, err = svc.Instances.Clone(project, "no-such-instance", &sqladmin.InstancesCloneRequest{}).Do()
	wantAPIError(t, err, http.StatusNotFound, "clone on unknown instance")
}

func TestSqladminResetSslConfig(t *testing.T) {
	_, svc := sqladminWithInstance(t, "resetssl")

	for _, name := range []string{"one", "two"} {
		if _, err := svc.SslCerts.Insert(project, "resetssl", &sqladmin.SslCertsInsertRequest{CommonName: name}).Do(); err != nil {
			t.Fatalf("insert %s: %v", name, err)
		}
	}
	list, err := svc.SslCerts.List(project, "resetssl").Do()
	if err != nil {
		t.Fatalf("list before reset: %v", err)
	}
	if len(list.Items) != 2 {
		t.Fatalf("list before reset has %d items, want 2", len(list.Items))
	}

	op, err := svc.Instances.ResetSslConfig(project, "resetssl").Mode("ALL").Do()
	if err != nil {
		t.Fatalf("resetSslConfig: %v", err)
	}
	assertOperation(t, op, "SQL_OPERATION_TYPE_UNSPECIFIED", "resetssl", "")

	// The operation is readable DONE on first poll.
	full, err := svc.Operations.Get(project, op.Name).Do()
	if err != nil {
		t.Fatalf("poll resetSslConfig: %v", err)
	}
	if full.Status != "DONE" {
		t.Errorf("poll resetSslConfig: Status = %q, want DONE", full.Status)
	}

	// resetSslConfig deletes the stored certs.
	list, err = svc.SslCerts.List(project, "resetssl").Do()
	if err != nil {
		t.Fatalf("list after reset: %v", err)
	}
	if len(list.Items) != 0 {
		t.Errorf("list after reset has %d items, want 0", len(list.Items))
	}

	// Unknown instance is 404.
	_, err = svc.Instances.ResetSslConfig(project, "no-such-instance").Do()
	wantAPIError(t, err, http.StatusNotFound, "resetSslConfig on unknown instance")
}

func TestSqladminCascadeDeleteUsersSslCerts(t *testing.T) {
	em, svc := sqladminWithInstance(t, "cascade-users")

	_, err := svc.Users.Insert(project, "cascade-users", &sqladmin.User{Name: "cascade-user"}).Do()
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	res, err := svc.SslCerts.Insert(project, "cascade-users", &sqladmin.SslCertsInsertRequest{CommonName: "cascade-cert"}).Do()
	if err != nil {
		t.Fatalf("insert sslCert: %v", err)
	}
	fp := res.ClientCert.CertInfo.Sha1Fingerprint

	deleteInstanceRaw(t, em, "cascade-users")

	// Recreate the same instance in the same emulator; the cascaded records
	// must not reappear.
	if _, err := svc.Instances.Insert(project, &sqladmin.DatabaseInstance{
		Name:            "cascade-users",
		DatabaseVersion: "POSTGRES_15",
	}).Do(); err != nil {
		t.Fatalf("recreate instance: %v", err)
	}

	list, err := svc.Users.List(project, "cascade-users").Do()
	if err != nil {
		t.Fatalf("list users after recreate: %v", err)
	}
	if len(list.Items) != 0 {
		t.Errorf("users after recreate = %+v, want empty", list.Items)
	}
	_, err = svc.Users.Get(project, "cascade-users", "cascade-user").Do()
	wantAPIError(t, err, http.StatusNotFound, "get cascaded user")

	certs, err := svc.SslCerts.List(project, "cascade-users").Do()
	if err != nil {
		t.Fatalf("list sslCerts after recreate: %v", err)
	}
	if len(certs.Items) != 0 {
		t.Errorf("sslCerts after recreate = %+v, want empty", certs.Items)
	}
	_, err = svc.SslCerts.Get(project, "cascade-users", fp).Do()
	wantAPIError(t, err, http.StatusNotFound, "get cascaded sslCert")
}
