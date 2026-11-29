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

// seedEntries writes one entry per log name through the SDK.
func seedEntries(t *testing.T, svc *logging.Service, logNames ...string) {
	t.Helper()
	entries := make([]*logging.LogEntry, 0, len(logNames))
	for _, ln := range logNames {
		entries = append(entries, &logging.LogEntry{LogName: ln, TextPayload: "x"})
	}
	_, err := svc.Entries.Write(&logging.WriteLogEntriesRequest{
		LogName: logNames[0],
		Resource: &logging.MonitoredResource{
			Type: "global",
			Labels: map[string]string{
				"project_id": project,
			},
		},
		Entries: entries,
	}).Do()
	if err != nil {
		t.Fatalf("entries.write: %v", err)
	}
}

func apiErr(t *testing.T, err error) *googleapi.Error {
	t.Helper()
	var e *googleapi.Error
	if !errors.As(err, &e) {
		t.Fatalf("want googleapi.Error, got %v", err)
	}
	return e
}

func TestProjectLogsListPaginateAndDelete(t *testing.T) {
	em := testutil.Start(t)
	svc := newLoggingClient(t, em)
	parent := "projects/" + project

	// Sorted seed: names arrive sorted by the emulator.
	seedEntries(t, svc, parent+"/logs/b-log", parent+"/logs/a-log", parent+"/logs/c-log")

	it := svc.Projects.Logs.List(parent).PageSize(2)
	var names []string
	pageCount := 0
	if err := it.Pages(context.Background(), func(p *logging.ListLogsResponse) error {
		pageCount++
		names = append(names, p.LogNames...)
		return nil
	}); err != nil {
		t.Fatalf("logs.list pages: %v", err)
	}
	if pageCount != 2 {
		t.Errorf("page count = %d, want 2", pageCount)
	}
	want := []string{parent + "/logs/a-log", parent + "/logs/b-log", parent + "/logs/c-log"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("logNames = %v, want %v", names, want)
	}

	// Delete removes the log and its entries.
	if _, err := svc.Projects.Logs.Delete(parent + "/logs/b-log").Do(); err != nil {
		t.Fatalf("logs.delete: %v", err)
	}
	resp, err := svc.Projects.Logs.List(parent).Do()
	if err != nil {
		t.Fatalf("logs.list: %v", err)
	}
	for _, n := range resp.LogNames {
		if n == parent+"/logs/b-log" {
			t.Errorf("deleted log still listed: %v", resp.LogNames)
		}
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
	seedEntries(t, svc, parent+"/logs/b-log")
	resp, err = svc.Projects.Logs.List(parent).Do()
	if err != nil {
		t.Fatalf("logs.list recreate: %v", err)
	}
	found := false
	for _, n := range resp.LogNames {
		if n == parent+"/logs/b-log" {
			found = true
		}
	}
	if !found {
		t.Errorf("recreated log missing: %v", resp.LogNames)
	}

	// Delete of a missing log returns a 404 body.
	_, err = svc.Projects.Logs.Delete(parent + "/logs/nope").Do()
	e := apiErr(t, err)
	if e.Code != 404 || !strings.Contains(e.Message, "log not found") {
		t.Errorf("delete missing log: code=%d message=%q", e.Code, e.Message)
	}
}

func TestProjectSinksCRUD(t *testing.T) {
	em := testutil.Start(t)
	svc := newLoggingClient(t, em)
	parent := "projects/" + project

	// Create: required fields plus optionals; server fields appear.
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
	if got.ResourceName != parent+"/sinks/s-a" {
		t.Errorf("resourceName = %q", got.ResourceName)
	}
	if got.CreateTime == "" || got.UpdateTime == "" || got.WriterIdentity == "" {
		t.Errorf("server fields missing: ct=%q ut=%q wi=%q", got.CreateTime, got.UpdateTime, got.WriterIdentity)
	}

	// Duplicate create → 409.
	_, err = svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-a", Destination: "x"}).Do()
	e := apiErr(t, err)
	if e.Code != 409 || !strings.Contains(e.Message, "already exists") {
		t.Errorf("duplicate create: code=%d message=%q", e.Code, e.Message)
	}

	// Missing destination → 400.
	_, err = svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-bad"}).Do()
	e = apiErr(t, err)
	if e.Code != 400 || !strings.Contains(e.Message, "destination") {
		t.Errorf("missing destination: code=%d message=%q", e.Code, e.Message)
	}

	// Get.
	got, err = svc.Projects.Sinks.Get(parent + "/sinks/s-a").Do()
	if err != nil {
		t.Fatalf("sinks.get: %v", err)
	}
	if got.Name != "s-a" || got.ResourceName != parent+"/sinks/s-a" {
		t.Errorf("get: %+v", got)
	}

	// Writer identity rules: default is stable project-level, unique is per-sink.
	def, err := svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-def", Destination: "x"}).Do()
	if err != nil {
		t.Fatalf("sinks.create default: %v", err)
	}
	u1, err := svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-u1", Destination: "x"}).
		UniqueWriterIdentity(true).Do()
	if err != nil {
		t.Fatalf("sinks.create uw1: %v", err)
	}
	u2, err := svc.Projects.Sinks.Create(parent, &logging.LogSink{Name: "s-u2", Destination: "x"}).
		UniqueWriterIdentity(true).Do()
	if err != nil {
		t.Fatalf("sinks.create uw2: %v", err)
	}
	// Identities derive deterministically from the project name: the
	// default is the project-level account, uniqueWriterIdentity adds
	// the -sink suffix.
	wantDefault := "serviceAccount:service-" + project + "@gcp-sa-logging.iam.gserviceaccount.com"
	wantUnique := "serviceAccount:service-" + project + "-sink@gcp-sa-logging.iam.gserviceaccount.com"
	if u1.WriterIdentity != wantUnique || u2.WriterIdentity != wantUnique {
		t.Errorf("unique identities: %q vs %q, want %q", u1.WriterIdentity, u2.WriterIdentity, wantUnique)
	}
	if def.WriterIdentity != wantDefault {
		t.Errorf("default identity = %q, want %q", def.WriterIdentity, wantDefault)
	}
	def2, err := svc.Projects.Sinks.Get(parent + "/sinks/s-def").Do()
	if err != nil {
		t.Fatalf("sinks.get default: %v", err)
	}
	if def2.WriterIdentity != wantDefault {
		t.Errorf("default writerIdentity unstable: %q vs %q", def2.WriterIdentity, wantDefault)
	}

	// Patch with no mask: defaults to destination,filter,includeChildren.
	p, err := svc.Projects.Sinks.Patch(parent+"/sinks/s-a", &logging.LogSink{
		Destination: "pubsub.googleapis.com/topics/t",
	}).Do()
	if err != nil {
		t.Fatalf("sinks.patch no mask: %v", err)
	}
	if p.Destination != "pubsub.googleapis.com/topics/t" {
		t.Errorf("patch no mask destination = %q", p.Destination)
	}
	if p.Filter != "" || p.IncludeChildren {
		t.Errorf("patch no mask must reset filter/includeChildren: filter=%q ic=%v", p.Filter, p.IncludeChildren)
	}
	if p.Description != "desc" {
		t.Errorf("patch no mask must keep description: %q", p.Description)
	}

	// Patch with explicit mask overwrites only masked fields.
	p, err = svc.Projects.Sinks.Patch(parent+"/sinks/s-a", &logging.LogSink{
		Description: "new-desc",
		Disabled:    true,
		Destination: "SHOULD_IGNORE",
	}).UpdateMask("description,disabled").Do()
	if err != nil {
		t.Fatalf("sinks.patch masked: %v", err)
	}
	if p.Description != "new-desc" || !p.Disabled {
		t.Errorf("masked patch round-trip: desc=%q disabled=%v", p.Description, p.Disabled)
	}
	if p.Destination != "pubsub.googleapis.com/topics/t" {
		t.Errorf("masked patch overwrote destination: %q", p.Destination)
	}

	// Update (PUT) with mask.
	p, err = svc.Projects.Sinks.Update(parent+"/sinks/s-a", &logging.LogSink{
		Destination: "bigquery.googleapis.com/projects/x/datasets/d",
	}).UpdateMask("destination").Do()
	if err != nil {
		t.Fatalf("sinks.update: %v", err)
	}
	if p.Destination != "bigquery.googleapis.com/projects/x/datasets/d" {
		t.Errorf("update destination = %q", p.Destination)
	}

	// Unknown mask field → 400.
	_, err = svc.Projects.Sinks.Patch(parent+"/sinks/s-a", &logging.LogSink{}).
		UpdateMask("bogus").Do()
	e = apiErr(t, err)
	if e.Code != 400 || !strings.Contains(e.Message, "bogus") {
		t.Errorf("unknown mask field: code=%d message=%q", e.Code, e.Message)
	}

	// uniqueWriterIdentity true→false flip → 400.
	_, err = svc.Projects.Sinks.Patch(parent+"/sinks/s-u1", &logging.LogSink{}).
		UniqueWriterIdentity(false).Do()
	e = apiErr(t, err)
	if e.Code != 400 || !strings.Contains(e.Message, "uniqueWriterIdentity") {
		t.Errorf("uw flip: code=%d message=%q", e.Code, e.Message)
	}

	// List contains the created sinks.
	lr, err := svc.Projects.Sinks.List(parent).Do()
	if err != nil {
		t.Fatalf("sinks.list: %v", err)
	}
	seen := map[string]bool{}
	for _, s := range lr.Sinks {
		seen[s.Name] = true
	}
	for _, want := range []string{"s-a", "s-def", "s-u1", "s-u2"} {
		if !seen[want] {
			t.Errorf("sinks.list missing %q: %v", want, seen)
		}
	}

	// 404 on every verb against a missing sink.
	_, err = svc.Projects.Sinks.Get(parent + "/sinks/nope").Do()
	e = apiErr(t, err)
	if e.Code != 404 || !strings.Contains(e.Message, "not found") {
		t.Errorf("get missing sink: code=%d message=%q", e.Code, e.Message)
	}
	_, err = svc.Projects.Sinks.Patch(parent+"/sinks/nope", &logging.LogSink{Destination: "x"}).Do()
	e = apiErr(t, err)
	if e.Code != 404 {
		t.Errorf("patch missing sink: code=%d", e.Code)
	}
	_, err = svc.Projects.Sinks.Update(parent+"/sinks/nope", &logging.LogSink{Destination: "x"}).Do()
	e = apiErr(t, err)
	if e.Code != 404 {
		t.Errorf("update missing sink: code=%d", e.Code)
	}
	_, err = svc.Projects.Sinks.Delete(parent + "/sinks/nope").Do()
	e = apiErr(t, err)
	if e.Code != 404 {
		t.Errorf("delete missing sink: code=%d", e.Code)
	}

	// Delete → then the sink is gone.
	if _, err := svc.Projects.Sinks.Delete(parent + "/sinks/s-a").Do(); err != nil {
		t.Fatalf("sinks.delete: %v", err)
	}
	_, err = svc.Projects.Sinks.Get(parent + "/sinks/s-a").Do()
	e = apiErr(t, err)
	if e.Code != 404 {
		t.Errorf("get after delete: code=%d", e.Code)
	}
}

func TestProjectMetricsCRUD(t *testing.T) {
	em := testutil.Start(t)
	svc := newLoggingClient(t, em)
	parent := "projects/" + project

	// Create.
	m, err := svc.Projects.Metrics.Create(parent, &logging.LogMetric{
		Name:   "m-a",
		Filter: "severity>=ERROR",
		LabelExtractors: map[string]string{
			"sev": `EXTRACT(severity)`,
		},
	}).Do()
	if err != nil {
		t.Fatalf("metrics.create: %v", err)
	}
	if m.Name != "m-a" || m.Filter != "severity>=ERROR" || len(m.LabelExtractors) != 1 {
		t.Errorf("create round-trip: %+v", m)
	}
	if m.ResourceName == "" || m.CreateTime == "" {
		t.Errorf("server fields missing: rn=%q ct=%q", m.ResourceName, m.CreateTime)
	}

	// Duplicate → 409.
	_, err = svc.Projects.Metrics.Create(parent, &logging.LogMetric{Name: "m-a", Filter: "x"}).Do()
	e := apiErr(t, err)
	if e.Code != 409 || !strings.Contains(e.Message, "already exists") {
		t.Errorf("duplicate metric: code=%d message=%q", e.Code, e.Message)
	}

	// Missing filter → 400.
	_, err = svc.Projects.Metrics.Create(parent, &logging.LogMetric{Name: "m-bad"}).Do()
	e = apiErr(t, err)
	if e.Code != 400 || !strings.Contains(e.Message, "filter") {
		t.Errorf("missing filter: code=%d message=%q", e.Code, e.Message)
	}

	// Get.
	m, err = svc.Projects.Metrics.Get(parent + "/metrics/m-a").Do()
	if err != nil {
		t.Fatalf("metrics.get: %v", err)
	}
	if m.Name != "m-a" {
		t.Errorf("get name = %q", m.Name)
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
		t.Errorf("update round-trip: %+v", m)
	}

	// Body name != path id → 400.
	_, err = svc.Projects.Metrics.Update(parent+"/metrics/m-a", &logging.LogMetric{
		Name:   "other",
		Filter: "x",
	}).Do()
	e = apiErr(t, err)
	if e.Code != 400 || !strings.Contains(e.Message, "does not match") {
		t.Errorf("name mismatch: code=%d message=%q", e.Code, e.Message)
	}

	// An id containing "/" round-trips over the encoded path.
	const slashName = "nginx/requests"
	if _, err := svc.Projects.Metrics.Create(parent, &logging.LogMetric{
		Name:   slashName,
		Filter: "resource.type=gce_instance",
	}).Do(); err != nil {
		t.Fatalf("metrics.create slash id: %v", err)
	}
	m, err = svc.Projects.Metrics.Get(parent + "/metrics/" + slashName).Do()
	if err != nil {
		t.Fatalf("metrics.get slash id: %v", err)
	}
	if m.Name != slashName {
		t.Errorf("slash id name = %q, want %q", m.Name, slashName)
	}
	m, err = svc.Projects.Metrics.Update(parent+"/metrics/"+slashName, &logging.LogMetric{
		Name:        slashName,
		Filter:      "severity>=WARNING",
		Description: "slash-upd",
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

	// Delete both, then 404.
	for _, n := range []string{"m-a", slashName} {
		if _, err := svc.Projects.Metrics.Delete(parent + "/metrics/" + n).Do(); err != nil {
			t.Fatalf("metrics.delete %q: %v", n, err)
		}
	}
	_, err = svc.Projects.Metrics.Get(parent + "/metrics/m-a").Do()
	e = apiErr(t, err)
	if e.Code != 404 || !strings.Contains(e.Message, "not found") {
		t.Errorf("get deleted metric: code=%d message=%q", e.Code, e.Message)
	}
	_, err = svc.Projects.Metrics.Delete(parent + "/metrics/m-a").Do()
	e = apiErr(t, err)
	if e.Code != 404 {
		t.Errorf("delete missing metric: code=%d", e.Code)
	}
}

func TestProjectExclusionsCRUD(t *testing.T) {
	em := testutil.Start(t)
	svc := newLoggingClient(t, em)
	parent := "projects/" + project

	// Create.
	x, err := svc.Projects.Exclusions.Create(parent, &logging.LogExclusion{
		Name:        "x-a",
		Filter:      "severity<INFO",
		Description: "d",
	}).Do()
	if err != nil {
		t.Fatalf("exclusions.create: %v", err)
	}
	if x.Name != "x-a" || x.Filter != "severity<INFO" || x.Description != "d" {
		t.Errorf("create round-trip: %+v", x)
	}
	if x.CreateTime == "" || x.UpdateTime == "" {
		t.Errorf("server fields missing: ct=%q ut=%q", x.CreateTime, x.UpdateTime)
	}

	// Duplicate → 409.
	_, err = svc.Projects.Exclusions.Create(parent, &logging.LogExclusion{Name: "x-a", Filter: "x"}).Do()
	e := apiErr(t, err)
	if e.Code != 409 || !strings.Contains(e.Message, "already exists") {
		t.Errorf("duplicate exclusion: code=%d message=%q", e.Code, e.Message)
	}

	// Missing filter → 400.
	_, err = svc.Projects.Exclusions.Create(parent, &logging.LogExclusion{Name: "x-bad"}).Do()
	e = apiErr(t, err)
	if e.Code != 400 || !strings.Contains(e.Message, "filter is required") {
		t.Errorf("missing filter: code=%d message=%q", e.Code, e.Message)
	}

	// Get.
	x, err = svc.Projects.Exclusions.Get(parent + "/exclusions/x-a").Do()
	if err != nil {
		t.Fatalf("exclusions.get: %v", err)
	}
	if x.Name != "x-a" || x.Filter != "severity<INFO" {
		t.Errorf("get: %+v", x)
	}

	// Patch requires a non-empty mask → 400.
	_, err = svc.Projects.Exclusions.Patch(parent+"/exclusions/x-a", &logging.LogExclusion{
		Filter: "severity<DEBUG",
	}).Do()
	e = apiErr(t, err)
	if e.Code != 400 || !strings.Contains(e.Message, "updateMask") {
		t.Errorf("patch without mask: code=%d message=%q", e.Code, e.Message)
	}

	// Patch with a mask changes only masked fields.
	x, err = svc.Projects.Exclusions.Patch(parent+"/exclusions/x-a", &logging.LogExclusion{
		Filter:      "severity<DEBUG",
		Description: "d2",
	}).UpdateMask("filter").Do()
	if err != nil {
		t.Fatalf("exclusions.patch masked: %v", err)
	}
	if x.Filter != "severity<DEBUG" {
		t.Errorf("patch filter = %q", x.Filter)
	}
	if x.Description != "d" {
		t.Errorf("patch must keep unmasked description: %q", x.Description)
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
	e = apiErr(t, err)
	if e.Code != 404 || !strings.Contains(e.Message, "not found") {
		t.Errorf("get missing exclusion: code=%d message=%q", e.Code, e.Message)
	}
	_, err = svc.Projects.Exclusions.Patch(parent+"/exclusions/nope", &logging.LogExclusion{Filter: "x"}).
		UpdateMask("filter").Do()
	e = apiErr(t, err)
	if e.Code != 404 {
		t.Errorf("patch missing exclusion: code=%d", e.Code)
	}
	_, err = svc.Projects.Exclusions.Delete(parent + "/exclusions/nope").Do()
	e = apiErr(t, err)
	if e.Code != 404 {
		t.Errorf("delete missing exclusion: code=%d", e.Code)
	}

	// Delete → then 404.
	if _, err := svc.Projects.Exclusions.Delete(parent + "/exclusions/x-a").Do(); err != nil {
		t.Fatalf("exclusions.delete: %v", err)
	}
	_, err = svc.Projects.Exclusions.Get(parent + "/exclusions/x-a").Do()
	e = apiErr(t, err)
	if e.Code != 404 {
		t.Errorf("get after delete: code=%d", e.Code)
	}
}
