package gcplocaltest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/logging/v2"
	"google.golang.org/api/option"
)

// newLoggingClient opens a Logging v2 client against the emulator.
func newLoggingClient(t *testing.T, em *testutil.Emulator) *logging.Service {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	svc, err := logging.NewService(ctx, option.WithEndpoint("http://"+em.Host), option.WithoutAuthentication())
	if err != nil {
		t.Fatalf("logging client: %v", err)
	}
	return svc
}

// seedLogs writes one entry per log name through the SDK.
func seedLogs(t *testing.T, svc *logging.Service, logNames ...string) {
	t.Helper()
	entries := make([]*logging.LogEntry, 0, len(logNames))
	for _, ln := range logNames {
		entries = append(entries, &logging.LogEntry{LogName: ln, TextPayload: "x"})
	}
	_, err := svc.Entries.Write(&logging.WriteLogEntriesRequest{
		LogName:  logNames[0],
		Resource: &logging.MonitoredResource{Type: "global", Labels: map[string]string{"project_id": project}},
		Entries:  entries,
	}).Do()
	if err != nil {
		t.Fatalf("entries.write: %v", err)
	}
}

// wantCode asserts err is a googleapi.Error with the given status code and message substring.
func wantCode(t *testing.T, err error, code int, msgPart string) {
	t.Helper()
	var e *googleapi.Error
	if !errors.As(err, &e) {
		t.Fatalf("want googleapi.Error, got %v", err)
	}
	if e.Code != code {
		t.Fatalf("code = %d, want %d (message=%q)", e.Code, code, e.Message)
	}
	if msgPart != "" && !strings.Contains(e.Message, msgPart) {
		t.Fatalf("message = %q, want substring %q", e.Message, msgPart)
	}
}

// listNames extracts one string per list item.
func listNames[T any](items []T, name func(T) string) []string {
	names := make([]string, 0, len(items))
	for _, x := range items {
		names = append(names, name(x))
	}
	return names
}

func TestProjectLogsListPaginateAndDelete(t *testing.T) {
	em := testutil.Start(t)
	svc := newLoggingClient(t, em)
	parent := "projects/" + project
	seedLogs(t, svc, parent+"/logs/b-log", parent+"/logs/a-log", parent+"/logs/c-log")
	// List is sorted and paginates through .Pages.
	it := svc.Projects.Logs.List(parent).PageSize(2)
	var names []string
	pages := 0
	if err := it.Pages(context.Background(), func(p *logging.ListLogsResponse) error {
		pages++
		names = append(names, p.LogNames...)
		return nil
	}); err != nil {
		t.Fatalf("logs.list pages: %v", err)
	}
	if pages != 2 {
		t.Errorf("pages = %d, want 2", pages)
	}
	want := parent + "/logs/a-log," + parent + "/logs/b-log," + parent + "/logs/c-log"
	if strings.Join(names, ",") != want {
		t.Errorf("logNames = %v, want %s", names, want)
	}
	// Delete removes the log and its entries; a new entry re-creates it.
	if _, err := svc.Projects.Logs.Delete(parent + "/logs/b-log").Do(); err != nil {
		t.Fatalf("logs.delete: %v", err)
	}
	lr, err := svc.Entries.List(&logging.ListLogEntriesRequest{ResourceNames: []string{parent}, Filter: `logName="` + parent + `/logs/b-log"`}).Do()
	if err != nil {
		t.Fatalf("entries.list after delete: %v", err)
	}
	if len(lr.Entries) != 0 {
		t.Errorf("entries survived log delete: %d", len(lr.Entries))
	}
	seedLogs(t, svc, parent+"/logs/b-log")
	resp, err := svc.Projects.Logs.List(parent).Do()
	if err != nil {
		t.Fatalf("logs.list re-create: %v", err)
	}
	if len(resp.LogNames) != 3 {
		t.Errorf("logNames after re-create = %v, want 3", resp.LogNames)
	}
	_, err = svc.Projects.Logs.Delete(parent + "/logs/nope").Do()
	wantCode(t, err, 404, "log not found")
}

func TestProjectSinksCRUD(t *testing.T) {
	em := testutil.Start(t)
	svc := newLoggingClient(t, em)
	parent := "projects/" + project
	got, err := svc.Projects.Sinks.Create(parent, &logging.LogSink{
		Name: "s-a", Destination: "storage.googleapis.com/bkt", Filter: "severity>=ERROR", Description: "desc", IncludeChildren: true,
	}).Do()
	if err != nil {
		t.Fatalf("sinks.create: %v", err)
	}
	if got.Name != "s-a" || got.Destination != "storage.googleapis.com/bkt" ||
		got.Filter != "severity>=ERROR" || got.Description != "desc" || !got.IncludeChildren {
		t.Errorf("create round-trip: %+v", got)
	}
	if got.ResourceName != parent+"/sinks/s-a" || got.CreateTime == "" || got.UpdateTime == "" || got.WriterIdentity == "" {
		t.Errorf("server fields: %+v", got)
	}
	_, err = svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-a", Destination: "x"}).Do()
	wantCode(t, err, 409, "already exists")
	_, err = svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-bad"}).Do()
	wantCode(t, err, 400, "destination")
	got, err = svc.Projects.Sinks.Get(parent + "/sinks/s-a").Do()
	if err != nil || got.Name != "s-a" || got.ResourceName != parent+"/sinks/s-a" {
		t.Fatalf("sinks.get: %v %+v", err, got)
	}
	// Writer identities derive from the project: default is the project-level
	// account, uniqueWriterIdentity adds the -sink suffix.
	def, err := svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-def", Destination: "x"}).Do()
	if err != nil {
		t.Fatalf("sinks.create default: %v", err)
	}
	u1, err := svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-u1", Destination: "x"}).UniqueWriterIdentity(true).Do()
	if err != nil {
		t.Fatalf("sinks.create uw1: %v", err)
	}
	if def.WriterIdentity != "serviceAccount:service-"+project+"@gcp-sa-logging.iam.gserviceaccount.com" {
		t.Errorf("default identity = %q", def.WriterIdentity)
	}
	if u1.WriterIdentity != "serviceAccount:service-"+project+"-sink@gcp-sa-logging.iam.gserviceaccount.com" {
		t.Errorf("unique identity = %q", u1.WriterIdentity)
	}
	// Patch with no mask defaults to destination,filter,includeChildren.
	p, err := svc.Projects.Sinks.Patch(parent+"/sinks/s-a", &logging.LogSink{Destination: "pubsub.googleapis.com/topics/t"}).Do()
	if err != nil {
		t.Fatalf("sinks.patch no mask: %v", err)
	}
	if p.Destination != "pubsub.googleapis.com/topics/t" || p.Filter != "" || p.IncludeChildren || p.Description != "desc" {
		t.Errorf("patch no mask: %+v", p)
	}
	// Patch with an explicit mask touches only masked fields.
	p, err = svc.Projects.Sinks.Patch(parent+"/sinks/s-a", &logging.LogSink{
		Description: "new-desc", Disabled: true, Destination: "SHOULD_IGNORE",
	}).UpdateMask("description,disabled").Do()
	if err != nil {
		t.Fatalf("sinks.patch masked: %v", err)
	}
	if p.Description != "new-desc" || !p.Disabled || p.Destination != "pubsub.googleapis.com/topics/t" {
		t.Errorf("masked patch: %+v", p)
	}
	p, err = svc.Projects.Sinks.Update(parent+"/sinks/s-a", &logging.LogSink{Destination: "bigquery.googleapis.com/projects/x/datasets/d"}).UpdateMask("destination").Do()
	if err != nil {
		t.Fatalf("sinks.update: %v", err)
	}
	if p.Destination != "bigquery.googleapis.com/projects/x/datasets/d" {
		t.Errorf("update destination = %q", p.Destination)
	}
	// Unknown mask field and uniqueWriterIdentity true→false flip.
	_, err = svc.Projects.Sinks.Patch(parent+"/sinks/s-a", &logging.LogSink{}).UpdateMask("bogus").Do()
	wantCode(t, err, 400, "bogus")
	_, err = svc.Projects.Sinks.Patch(parent+"/sinks/s-u1", &logging.LogSink{}).UniqueWriterIdentity(false).Do()
	wantCode(t, err, 400, "uniqueWriterIdentity")
	// An omitted uniqueWriterIdentity counts as false, so a patch on a
	// unique sink that omits it is the same forbidden flip.
	_, err = svc.Projects.Sinks.Patch(parent+"/sinks/s-u1", &logging.LogSink{Destination: "pubsub.googleapis.com/topics/t"}).Do()
	wantCode(t, err, 400, "uniqueWriterIdentity cannot be changed from true to false")
	if got, err := svc.Projects.Sinks.Get(parent + "/sinks/s-u1").Do(); err != nil || got.Destination != "x" || got.WriterIdentity == "" {
		t.Fatalf("sink after rejected patch: %v %+v", err, got)
	}
	if p, err := svc.Projects.Sinks.Patch(parent+"/sinks/s-u1", &logging.LogSink{Destination: "pubsub.googleapis.com/topics/t"}).UniqueWriterIdentity(true).Do(); err != nil ||
		p.Destination != "pubsub.googleapis.com/topics/t" || p.WriterIdentity == "" {
		t.Fatalf("patch unique=true: %v %+v", err, p)
	}
	lr, err := svc.Projects.Sinks.List(parent).Do()
	if err != nil {
		t.Fatalf("sinks.list: %v", err)
	}
	if got := strings.Join(listNames(lr.Sinks, func(s *logging.LogSink) string { return s.Name }), ","); got != "s-a,s-def,s-u1" {
		t.Errorf("sinks.list = %q, want s-a,s-def,s-u1", got)
	}
	// 404 on every verb against a missing sink.
	nope := parent + "/sinks/nope"
	_, err = svc.Projects.Sinks.Get(nope).Do()
	wantCode(t, err, 404, "not found")
	_, err = svc.Projects.Sinks.Patch(nope, &logging.LogSink{Destination: "x"}).Do()
	wantCode(t, err, 404, "")
	_, err = svc.Projects.Sinks.Update(nope, &logging.LogSink{Destination: "x"}).Do()
	wantCode(t, err, 404, "")
	_, err = svc.Projects.Sinks.Delete(nope).Do()
	wantCode(t, err, 404, "")
	if _, err := svc.Projects.Sinks.Delete(parent + "/sinks/s-a").Do(); err != nil {
		t.Fatalf("sinks.delete: %v", err)
	}
	_, err = svc.Projects.Sinks.Get(parent + "/sinks/s-a").Do()
	wantCode(t, err, 404, "")
}

func TestProjectSinksScopeFilterAndIDs(t *testing.T) {
	em := testutil.Start(t)
	svc := newLoggingClient(t, em)
	parent := "projects/" + project
	create := func(name string) error {
		_, err := svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: name, Destination: "storage.googleapis.com/bkt"}).Do()
		return err
	}
	if err := create("s-scope"); err != nil {
		t.Fatalf("sinks.create: %v", err)
	}
	for _, name := range []string{"-foo", "_foo", ".foo"} {
		wantCode(t, create(name), 400, "invalid sink name")
	}
	if err := create("a-b_c.d"); err != nil {
		t.Fatalf("sinks.create punct id: %v", err)
	}
	// in_scope("ANCESTOR") lists ancestor sinks only and this emulator has
	// no ancestor projects. ALL adds ancestor sinks, so it matches DEFAULT
	// here. Bare names and unknown values keep old behavior.
	list := func(filter string) string {
		t.Helper()
		call := svc.Projects.Sinks.List(parent)
		if filter != "" {
			call = call.Filter(filter)
		}
		lr, err := call.Do()
		if err != nil {
			t.Fatalf("sinks.list filter=%q: %v", filter, err)
		}
		return strings.Join(listNames(lr.Sinks, func(s *logging.LogSink) string { return s.Name }), ",")
	}
	for _, f := range []string{`in_scope("ANCESTOR")`, "ANCESTOR"} {
		if got := list(f); got != "" {
			t.Errorf("filter %q: sinks = %q, want empty", f, got)
		}
	}
	for _, f := range []string{`in_scope("DEFAULT")`, `in_scope("ALL")`, "DEFAULT", "ALL", "", "bogus"} {
		if got := list(f); got != "a-b_c.d,s-scope" {
			t.Errorf("filter %q: sinks = %q, want a-b_c.d,s-scope", f, got)
		}
	}
}

func TestProjectMetricsCRUD(t *testing.T) {
	em := testutil.Start(t)
	svc := newLoggingClient(t, em)
	parent := "projects/" + project
	m, err := svc.Projects.Metrics.Create(parent, &logging.LogMetric{
		Name: "m-a", Filter: "severity>=ERROR", LabelExtractors: map[string]string{"sev": "EXTRACT(severity)"},
	}).Do()
	if err != nil {
		t.Fatalf("metrics.create: %v", err)
	}
	if m.Name != "m-a" || m.Filter != "severity>=ERROR" || len(m.LabelExtractors) != 1 || m.ResourceName == "" || m.CreateTime == "" {
		t.Errorf("create: %+v", m)
	}
	_, err = svc.Projects.Metrics.Create(parent, &logging.LogMetric{Name: "m-a", Filter: "x"}).Do()
	wantCode(t, err, 409, "already exists")
	_, err = svc.Projects.Metrics.Create(parent, &logging.LogMetric{Name: "m-bad"}).Do()
	wantCode(t, err, 400, "filter")
	m, err = svc.Projects.Metrics.Get(parent + "/metrics/m-a").Do()
	if err != nil || m.Name != "m-a" {
		t.Fatalf("metrics.get: %v %+v", err, m)
	}
	// Update creates-or-updates; the body name must match the path id.
	m, err = svc.Projects.Metrics.Update(parent+"/metrics/m-a", &logging.LogMetric{Name: "m-a", Filter: "severity>=CRITICAL", Description: "upd"}).Do()
	if err != nil {
		t.Fatalf("metrics.update: %v", err)
	}
	if m.Filter != "severity>=CRITICAL" || m.Description != "upd" {
		t.Errorf("update: %+v", m)
	}
	_, err = svc.Projects.Metrics.Update(parent+"/metrics/m-a", &logging.LogMetric{Name: "other", Filter: "x"}).Do()
	wantCode(t, err, 400, "does not match")
	// An id containing "/" round-trips over the encoded path.
	const slashName = "nginx/requests"
	if _, err := svc.Projects.Metrics.Create(parent, &logging.LogMetric{Name: slashName, Filter: "resource.type=gce_instance"}).Do(); err != nil {
		t.Fatalf("metrics.create slash id: %v", err)
	}
	m, err = svc.Projects.Metrics.Update(parent+"/metrics/"+slashName, &logging.LogMetric{Name: slashName, Filter: "severity>=WARNING"}).Do()
	if err != nil {
		t.Fatalf("metrics.update slash id: %v", err)
	}
	if m.Filter != "severity>=WARNING" {
		t.Errorf("slash id update filter = %q", m.Filter)
	}
	lr, err := svc.Projects.Metrics.List(parent).Do()
	if err != nil {
		t.Fatalf("metrics.list: %v", err)
	}
	if got := strings.Join(listNames(lr.Metrics, func(x *logging.LogMetric) string { return x.Name }), ","); got != "m-a,nginx/requests" {
		t.Errorf("metrics.list = %q, want m-a,nginx/requests", got)
	}
	for _, n := range []string{"m-a", slashName} {
		if _, err := svc.Projects.Metrics.Delete(parent + "/metrics/" + n).Do(); err != nil {
			t.Fatalf("metrics.delete %q: %v", n, err)
		}
	}
	_, err = svc.Projects.Metrics.Get(parent + "/metrics/m-a").Do()
	wantCode(t, err, 404, "not found")
	_, err = svc.Projects.Metrics.Delete(parent + "/metrics/m-a").Do()
	wantCode(t, err, 404, "")
}

func TestProjectExclusionsCRUD(t *testing.T) {
	em := testutil.Start(t)
	svc := newLoggingClient(t, em)
	parent := "projects/" + project
	x, err := svc.Projects.Exclusions.Create(parent, &logging.LogExclusion{Name: "x-a", Filter: "severity<INFO", Description: "d"}).Do()
	if err != nil {
		t.Fatalf("exclusions.create: %v", err)
	}
	if x.Name != "x-a" || x.Filter != "severity<INFO" || x.Description != "d" || x.CreateTime == "" || x.UpdateTime == "" {
		t.Errorf("create: %+v", x)
	}
	_, err = svc.Projects.Exclusions.Create(parent, &logging.LogExclusion{Name: "x-a", Filter: "x"}).Do()
	wantCode(t, err, 409, "already exists")
	_, err = svc.Projects.Exclusions.Create(parent, &logging.LogExclusion{Name: "x-bad"}).Do()
	wantCode(t, err, 400, "filter is required")
	x, err = svc.Projects.Exclusions.Get(parent + "/exclusions/x-a").Do()
	if err != nil || x.Name != "x-a" || x.Filter != "severity<INFO" {
		t.Fatalf("exclusions.get: %v %+v", err, x)
	}
	// Patch requires a non-empty mask, then changes only masked fields.
	_, err = svc.Projects.Exclusions.Patch(parent+"/exclusions/x-a", &logging.LogExclusion{Filter: "severity<DEBUG"}).Do()
	wantCode(t, err, 400, "updateMask")
	x, err = svc.Projects.Exclusions.Patch(parent+"/exclusions/x-a", &logging.LogExclusion{Filter: "severity<DEBUG", Description: "IGNORED"}).UpdateMask("filter").Do()
	if err != nil {
		t.Fatalf("exclusions.patch masked: %v", err)
	}
	if x.Filter != "severity<DEBUG" || x.Description != "d" {
		t.Errorf("patched exclusion: %+v", x)
	}
	lr, err := svc.Projects.Exclusions.List(parent).Do()
	if err != nil {
		t.Fatalf("exclusions.list: %v", err)
	}
	if got := strings.Join(listNames(lr.Exclusions, func(y *logging.LogExclusion) string { return y.Name }), ","); got != "x-a" {
		t.Errorf("exclusions.list = %q, want x-a", got)
	}
	_, err = svc.Projects.Exclusions.Get(parent + "/exclusions/nope").Do()
	wantCode(t, err, 404, "not found")
	_, err = svc.Projects.Exclusions.Patch(parent+"/exclusions/nope", &logging.LogExclusion{Filter: "x"}).UpdateMask("filter").Do()
	wantCode(t, err, 404, "")
	_, err = svc.Projects.Exclusions.Delete(parent + "/exclusions/nope").Do()
	wantCode(t, err, 404, "")
	if _, err := svc.Projects.Exclusions.Delete(parent + "/exclusions/x-a").Do(); err != nil {
		t.Fatalf("exclusions.delete: %v", err)
	}
	_, err = svc.Projects.Exclusions.Get(parent + "/exclusions/x-a").Do()
	wantCode(t, err, 404, "")
}
