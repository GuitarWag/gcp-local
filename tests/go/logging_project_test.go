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
	svc, err := logging.NewService(ctx,
		option.WithEndpoint("http://"+em.Host),
		option.WithoutAuthentication(),
	)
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
		LogName: logNames[0],
		Resource: &logging.MonitoredResource{
			Type:   "global",
			Labels: map[string]string{"project_id": project},
		},
		Entries: entries,
	}).Do()
	if err != nil {
		t.Fatalf("entries.write: %v", err)
	}
}

// wantCode asserts err is a googleapi.Error with the given status code
// and message substring.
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

	// Delete removes the log and its entries.
	if _, err := svc.Projects.Logs.Delete(parent + "/logs/b-log").Do(); err != nil {
		t.Fatalf("logs.delete: %v", err)
	}
	lr, err := svc.Entries.List(&logging.ListLogEntriesRequest{
		ResourceNames: []string{parent},
		Filter:        `logName="` + parent + `/logs/b-log"`,
	}).Do()
	if err != nil {
		t.Fatalf("entries.list after delete: %v", err)
	}
	if len(lr.Entries) != 0 {
		t.Errorf("entries survived log delete: %d", len(lr.Entries))
	}

	// A new entry re-creates the log in the list.
	seedLogs(t, svc, parent+"/logs/b-log")
	resp, err := svc.Projects.Logs.List(parent).Do()
	if err != nil {
		t.Fatalf("logs.list recreate: %v", err)
	}
	if len(resp.LogNames) != 3 {
		t.Errorf("logNames after re-create = %v, want 3", resp.LogNames)
	}

	// Delete of a missing log returns a 404 body.
	_, err = svc.Projects.Logs.Delete(parent + "/logs/nope").Do()
	wantCode(t, err, 404, "log not found")
}

func TestProjectSinksCRUD(t *testing.T) {
	em := testutil.Start(t)
	svc := newLoggingClient(t, em)
	parent := "projects/" + project

	// Create round-trips fields and adds server fields.
	got, err := svc.Projects.Sinks.Create(parent, &logging.LogSink{
		Name:            "s-a",
		Destination:     "storage.googleapis.com/bkt",
		Filter:          "severity>=ERROR",
		Description:     "desc",
		IncludeChildren: true,
	}).Do()
	if err != nil {
		t.Fatalf("sinks.create: %v", err)
	}
	if got.Name != "s-a" || got.Destination != "storage.googleapis.com/bkt" ||
		got.Filter != "severity>=ERROR" || got.Description != "desc" || !got.IncludeChildren {
		t.Errorf("create round-trip: %+v", got)
	}
	if got.ResourceName != parent+"/sinks/s-a" || got.CreateTime == "" ||
		got.UpdateTime == "" || got.WriterIdentity == "" {
		t.Errorf("server fields: %+v", got)
	}

	// Duplicate create and missing destination.
	_, err = svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-a", Destination: "x"}).Do()
	wantCode(t, err, 409, "already exists")
	_, err = svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-bad"}).Do()
	wantCode(t, err, 400, "destination")

	// Get returns the same resource.
	got, err = svc.Projects.Sinks.Get(parent + "/sinks/s-a").Do()
	if err != nil || got.Name != "s-a" || got.ResourceName != parent+"/sinks/s-a" {
		t.Fatalf("sinks.get: %v %+v", err, got)
	}

	// Writer identities derive from the project: default is the
	// project-level account, uniqueWriterIdentity adds the -sink suffix.
	def, err := svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-def", Destination: "x"}).Do()
	if err != nil {
		t.Fatalf("sinks.create default: %v", err)
	}
	u1, err := svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-u1", Destination: "x"}).
		UniqueWriterIdentity(true).Do()
	if err != nil {
		t.Fatalf("sinks.create uw1: %v", err)
	}
	wantDefault := "serviceAccount:service-" + project + "@gcp-sa-logging.iam.gserviceaccount.com"
	wantUnique := "serviceAccount:service-" + project + "-sink@gcp-sa-logging.iam.gserviceaccount.com"
	if def.WriterIdentity != wantDefault {
		t.Errorf("default identity = %q, want %q", def.WriterIdentity, wantDefault)
	}
	if u1.WriterIdentity != wantUnique {
		t.Errorf("unique identity = %q, want %q", u1.WriterIdentity, wantUnique)
	}

	// Patch with no mask defaults to destination,filter,includeChildren.
	p, err := svc.Projects.Sinks.Patch(parent+"/sinks/s-a", &logging.LogSink{
		Destination: "pubsub.googleapis.com/topics/t",
	}).Do()
	if err != nil {
		t.Fatalf("sinks.patch no mask: %v", err)
	}
	if p.Destination != "pubsub.googleapis.com/topics/t" || p.Filter != "" || p.IncludeChildren {
		t.Errorf("patch no mask: %+v", p)
	}
	if p.Description != "desc" {
		t.Errorf("patch no mask kept description %q, want desc", p.Description)
	}

	// Patch with an explicit mask touches only masked fields.
	p, err = svc.Projects.Sinks.Patch(parent+"/sinks/s-a", &logging.LogSink{
		Description: "new-desc",
		Disabled:    true,
		Destination: "SHOULD_IGNORE",
	}).UpdateMask("description,disabled").Do()
	if err != nil {
		t.Fatalf("sinks.patch masked: %v", err)
	}
	if p.Description != "new-desc" || !p.Disabled || p.Destination != "pubsub.googleapis.com/topics/t" {
		t.Errorf("masked patch: %+v", p)
	}

	// PUT update with a mask.
	p, err = svc.Projects.Sinks.Update(parent+"/sinks/s-a", &logging.LogSink{
		Destination: "bigquery.googleapis.com/projects/x/datasets/d",
	}).UpdateMask("destination").Do()
	if err != nil {
		t.Fatalf("sinks.update: %v", err)
	}
	if p.Destination != "bigquery.googleapis.com/projects/x/datasets/d" {
		t.Errorf("update destination = %q", p.Destination)
	}

	// Unknown mask field and uniqueWriterIdentity true→false flip.
	_, err = svc.Projects.Sinks.Patch(parent+"/sinks/s-a", &logging.LogSink{}).UpdateMask("bogus").Do()
	wantCode(t, err, 400, "bogus")
	_, err = svc.Projects.Sinks.Patch(parent+"/sinks/s-u1", &logging.LogSink{}).
		UniqueWriterIdentity(false).Do()
	wantCode(t, err, 400, "uniqueWriterIdentity")

	// List contains all created sinks.
	lr, err := svc.Projects.Sinks.List(parent).Do()
	if err != nil {
		t.Fatalf("sinks.list: %v", err)
	}
	seen := map[string]bool{}
	for _, s := range lr.Sinks {
		seen[s.Name] = true
	}
	for _, n := range []string{"s-a", "s-def", "s-u1"} {
		if !seen[n] {
			t.Errorf("sinks.list missing %q: %v", n, seen)
		}
	}

	// 404 on every verb against a missing sink.
	get := func() (*logging.LogSink, error) { return svc.Projects.Sinks.Get(parent + "/sinks/nope").Do() }
	patch := func() (*logging.LogSink, error) {
		return svc.Projects.Sinks.Patch(parent+"/sinks/nope", &logging.LogSink{Destination: "x"}).Do()
	}
	update := func() (*logging.LogSink, error) {
		return svc.Projects.Sinks.Update(parent+"/sinks/nope", &logging.LogSink{Destination: "x"}).Do()
	}
	del := func() (*logging.Empty, error) { return svc.Projects.Sinks.Delete(parent + "/sinks/nope").Do() }
	_, err = get()
	wantCode(t, err, 404, "not found")
	_, err = patch()
	wantCode(t, err, 404, "")
	_, err = update()
	wantCode(t, err, 404, "")
	_, err = del()
	wantCode(t, err, 404, "")

	// Delete removes the sink.
	if _, err := svc.Projects.Sinks.Delete(parent + "/sinks/s-a").Do(); err != nil {
		t.Fatalf("sinks.delete: %v", err)
	}
	_, err = get()
	wantCode(t, err, 404, "")
}

func TestProjectMetricsCRUD(t *testing.T) {
	em := testutil.Start(t)
	svc := newLoggingClient(t, em)
	parent := "projects/" + project

	// Create round-trips and adds server fields.
	m, err := svc.Projects.Metrics.Create(parent, &logging.LogMetric{
		Name:   "m-a",
		Filter: "severity>=ERROR",
		LabelExtractors: map[string]string{
			"sev": "EXTRACT(severity)",
		},
	}).Do()
	if err != nil {
		t.Fatalf("metrics.create: %v", err)
	}
	if m.Name != "m-a" || m.Filter != "severity>=ERROR" || len(m.LabelExtractors) != 1 ||
		m.ResourceName == "" || m.CreateTime == "" {
		t.Errorf("create: %+v", m)
	}

	// Duplicate create and missing filter.
	_, err = svc.Projects.Metrics.Create(parent, &logging.LogMetric{Name: "m-a", Filter: "x"}).Do()
	wantCode(t, err, 409, "already exists")
	_, err = svc.Projects.Metrics.Create(parent, &logging.LogMetric{Name: "m-bad"}).Do()
	wantCode(t, err, 400, "filter")

	// Get.
	m, err = svc.Projects.Metrics.Get(parent + "/metrics/m-a").Do()
	if err != nil || m.Name != "m-a" {
		t.Fatalf("metrics.get: %v %+v", err, m)
	}

	// Update creates-or-updates; body name must match the path id.
	m, err = svc.Projects.Metrics.Update(parent+"/metrics/m-a", &logging.LogMetric{
		Name:        "m-a",
		Filter:      "severity>=CRITICAL",
		Description: "upd",
	}).Do()
	if err != nil {
		t.Fatalf("metrics.update: %v", err)
	}
	if m.Filter != "severity>=CRITICAL" || m.Description != "upd" {
		t.Errorf("update: %+v", m)
	}
	_, err = svc.Projects.Metrics.Update(parent+"/metrics/m-a", &logging.LogMetric{
		Name:   "other",
		Filter: "x",
	}).Do()
	wantCode(t, err, 400, "does not match")

	// An id containing "/" round-trips over the encoded path.
	const slashName = "nginx/requests"
	if _, err := svc.Projects.Metrics.Create(parent, &logging.LogMetric{
		Name:   slashName,
		Filter: "resource.type=gce_instance",
	}).Do(); err != nil {
		t.Fatalf("metrics.create slash id: %v", err)
	}
	m, err = svc.Projects.Metrics.Update(parent+"/metrics/"+slashName, &logging.LogMetric{
		Name:   slashName,
		Filter: "severity>=WARNING",
	}).Do()
	if err != nil {
		t.Fatalf("metrics.update slash id: %v", err)
	}
	if m.Filter != "severity>=WARNING" {
		t.Errorf("slash id update filter = %q", m.Filter)
	}

	// List contains both metrics.
	lr, err := svc.Projects.Metrics.List(parent).Do()
	if err != nil {
		t.Fatalf("metrics.list: %v", err)
	}
	seen := map[string]bool{}
	for _, x := range lr.Metrics {
		seen[x.Name] = true
	}
	if !seen["m-a"] || !seen[slashName] {
		t.Errorf("metrics.list missing names: %v", seen)
	}

	// Delete both, then 404 on get and delete.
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

	// Create round-trips and adds timestamps.
	x, err := svc.Projects.Exclusions.Create(parent, &logging.LogExclusion{
		Name:        "x-a",
		Filter:      "severity<INFO",
		Description: "d",
	}).Do()
	if err != nil {
		t.Fatalf("exclusions.create: %v", err)
	}
	if x.Name != "x-a" || x.Filter != "severity<INFO" || x.Description != "d" ||
		x.CreateTime == "" || x.UpdateTime == "" {
		t.Errorf("create: %+v", x)
	}

	// Duplicate create and missing filter.
	_, err = svc.Projects.Exclusions.Create(parent, &logging.LogExclusion{Name: "x-a", Filter: "x"}).Do()
	wantCode(t, err, 409, "already exists")
	_, err = svc.Projects.Exclusions.Create(parent, &logging.LogExclusion{Name: "x-bad"}).Do()
	wantCode(t, err, 400, "filter is required")

	// Get.
	x, err = svc.Projects.Exclusions.Get(parent + "/exclusions/x-a").Do()
	if err != nil || x.Name != "x-a" || x.Filter != "severity<INFO" {
		t.Fatalf("exclusions.get: %v %+v", err, x)
	}

	// Patch requires a non-empty mask, then changes only masked fields.
	_, err = svc.Projects.Exclusions.Patch(parent+"/exclusions/x-a", &logging.LogExclusion{
		Filter: "severity<DEBUG",
	}).Do()
	wantCode(t, err, 400, "updateMask")
	x, err = svc.Projects.Exclusions.Patch(parent+"/exclusions/x-a", &logging.LogExclusion{
		Filter:      "severity<DEBUG",
		Description: "IGNORED",
	}).UpdateMask("filter").Do()
	if err != nil {
		t.Fatalf("exclusions.patch masked: %v", err)
	}
	if x.Filter != "severity<DEBUG" || x.Description != "d" {
		t.Errorf("patched exclusion: %+v", x)
	}

	// List contains the exclusion.
	lr, err := svc.Projects.Exclusions.List(parent).Do()
	if err != nil {
		t.Fatalf("exclusions.list: %v", err)
	}
	found := false
	for _, y := range lr.Exclusions {
		if y.Name == "x-a" {
			found = true
		}
	}
	if !found {
		t.Errorf("exclusions.list missing x-a: %v", lr.Exclusions)
	}

	// 404 on get, patch and delete of a missing exclusion.
	_, err = svc.Projects.Exclusions.Get(parent + "/exclusions/nope").Do()
	wantCode(t, err, 404, "not found")
	_, err = svc.Projects.Exclusions.Patch(parent+"/exclusions/nope", &logging.LogExclusion{Filter: "x"}).
		UpdateMask("filter").Do()
	wantCode(t, err, 404, "")
	_, err = svc.Projects.Exclusions.Delete(parent + "/exclusions/nope").Do()
	wantCode(t, err, 404, "")

	// Delete removes the exclusion.
	if _, err := svc.Projects.Exclusions.Delete(parent + "/exclusions/x-a").Do(); err != nil {
		t.Fatalf("exclusions.delete: %v", err)
	}
	_, err = svc.Projects.Exclusions.Get(parent + "/exclusions/x-a").Do()
	wantCode(t, err, 404, "")
}
