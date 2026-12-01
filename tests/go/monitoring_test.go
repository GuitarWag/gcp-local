package gcplocaltest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"google.golang.org/api/googleapi"
	monitoring "google.golang.org/api/monitoring/v3"
	"google.golang.org/api/option"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

func TestMonitoringCreateAndListTimeSeries(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v3/projects/" + project + "/timeSeries"

	resp, body := doJSON(t, http.MethodPost, base, map[string]any{
		"timeSeries": []map[string]any{
			{
				"metric":   map[string]any{"type": "custom.googleapis.com/test"},
				"resource": map[string]any{"type": "global"},
				"points": []map[string]any{
					{"interval": map[string]any{"endTime": "2026-01-01T00:00:00Z"}, "value": map[string]any{"doubleValue": 1.5}},
				},
			},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}

	resp, body = doJSON(t, http.MethodGet, base, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	var lr struct {
		TimeSeries []map[string]any `json:"timeSeries"`
	}
	_ = json.Unmarshal(body, &lr)
	if len(lr.TimeSeries) < 1 {
		t.Errorf("expected ≥1 series, got %d", len(lr.TimeSeries))
	}
}

// newMonitoringClient opens a REST monitoring client against the emulator.
func newMonitoringClient(t *testing.T, em *testutil.Emulator) *monitoring.Service {
	t.Helper()
	client, err := monitoring.NewService(context.Background(),
		option.WithEndpoint("http://"+em.Host),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("monitoring client: %v", err)
	}
	return client
}

// numericID extracts and parses the numeric id at the end of a resource name.
func numericID(t *testing.T, name string) (int64, string) {
	t.Helper()
	idx := strings.LastIndex(name, "/")
	if idx < 0 || idx+1 >= len(name) {
		t.Fatalf("name %q has no id segment", name)
	}
	id := name[idx+1:]
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("name %q: id %q is not numeric: %v", name, id, err)
	}
	return n, id
}

func errorIsCode(err error, code int) bool {
	var apiErr *googleapi.Error
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.Code == code
}

func TestMonitoringMetricDescriptors(t *testing.T) {
	em := testutil.Start(t)
	client := newMonitoringClient(t, em)
	ctx := context.Background()

	typeName := "custom.googleapis.com/go/test-descriptors"
	created, err := client.Projects.MetricDescriptors.Create("projects/"+project, &monitoring.MetricDescriptor{
		Type:        typeName,
		MetricKind:  "GAUGE",
		ValueType:   "DOUBLE",
		DisplayName: "Go metric descriptor lifecycle",
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create metric descriptor: %v", err)
	}
	if created.Name != "projects/"+project+"/metricDescriptors/"+typeName {
		t.Errorf("name: %q, want projects/%s/metricDescriptors/%s", created.Name, project, typeName)
	}
	if created.Type != typeName || created.MetricKind != "GAUGE" || created.ValueType != "DOUBLE" || created.DisplayName != "Go metric descriptor lifecycle" {
		t.Errorf("descriptor: %+v", created)
	}

	got, err := client.Projects.MetricDescriptors.Get(created.Name).Context(ctx).Do()
	if err != nil {
		t.Fatalf("get metric descriptor: %v", err)
	}
	if got.Type != typeName {
		t.Errorf("get type: %q, want %q", got.Type, typeName)
	}

	list, err := client.Projects.MetricDescriptors.List("projects/" + project).Context(ctx).Do()
	if err != nil {
		t.Fatalf("list metric descriptors: %v", err)
	}
	found := false
	for _, d := range list.MetricDescriptors {
		if d.Type == typeName {
			found = true
		}
	}
	if !found {
		t.Errorf("list missing %s", typeName)
	}

	_, err = client.Projects.MetricDescriptors.Create("projects/"+project, &monitoring.MetricDescriptor{Type: typeName}).Context(ctx).Do()
	if !errorIsCode(err, http.StatusConflict) {
		t.Fatalf("duplicate create: want 409, got %v", err)
	}

	_, err = client.Projects.MetricDescriptors.Delete(created.Name).Context(ctx).Do()
	if err != nil {
		t.Fatalf("delete metric descriptor: %v", err)
	}
	_, err = client.Projects.MetricDescriptors.Get(created.Name).Context(ctx).Do()
	if !errorIsCode(err, http.StatusNotFound) {
		t.Errorf("get after delete: want 404, got %v", err)
	}
}

func TestMonitoringAlertPolicies(t *testing.T) {
	em := testutil.Start(t)
	client := newMonitoringClient(t, em)
	ctx := context.Background()

	condition := &monitoring.Condition{DisplayName: "Go condition"}
	created, err := client.Projects.AlertPolicies.Create("projects/"+project, &monitoring.AlertPolicy{
		DisplayName:          "Go alert policy",
		Combiner:             "OR",
		Conditions:           []*monitoring.Condition{condition},
		NotificationChannels: []string{},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create alert policy: %v", err)
	}
	if !strings.HasPrefix(created.Name, "projects/"+project+"/alertPolicies/") {
		t.Fatalf("name: %q", created.Name)
	}
	numericID(t, created.Name)
	if created.CreationRecord == nil || created.CreationRecord.MutatedBy == "" {
		t.Errorf("creationRecord: %+v", created.CreationRecord)
	}
	if created.MutationRecord == nil {
		t.Errorf("mutationRecord: %+v", created.MutationRecord)
	}
	if created.Combiner != "OR" {
		t.Errorf("combiner: %q, want OR", created.Combiner)
	}
	if len(created.Conditions) != 1 {
		t.Errorf("conditions: %d, want 1", len(created.Conditions))
	}

	got, err := client.Projects.AlertPolicies.Get(created.Name).Context(ctx).Do()
	if err != nil {
		t.Fatalf("get alert policy: %v", err)
	}
	if got.DisplayName != "Go alert policy" {
		t.Errorf("get displayName: %q", got.DisplayName)
	}

	list, err := client.Projects.AlertPolicies.List("projects/" + project).Context(ctx).Do()
	if err != nil {
		t.Fatalf("list alert policies: %v", err)
	}
	found := false
	for _, p := range list.AlertPolicies {
		if p.Name == created.Name {
			found = true
		}
	}
	if !found {
		t.Errorf("list missing %s", created.Name)
	}

	patched, err := client.Projects.AlertPolicies.Patch(created.Name, &monitoring.AlertPolicy{
		DisplayName: "renamed go alert policy",
	}).UpdateMask("displayName").Context(ctx).Do()
	if err != nil {
		t.Fatalf("patch alert policy: %v", err)
	}
	if patched.DisplayName != "renamed go alert policy" {
		t.Errorf("patched displayName: %q", patched.DisplayName)
	}
	if patched.Combiner != "OR" {
		t.Errorf("patched combiner: %q, want OR", patched.Combiner)
	}
	if len(patched.Conditions) != 1 {
		t.Errorf("patched conditions: %d, want 1", len(patched.Conditions))
	}

	got, err = client.Projects.AlertPolicies.Get(created.Name).Context(ctx).Do()
	if err != nil {
		t.Fatalf("get after patch: %v", err)
	}
	if got.DisplayName != "renamed go alert policy" {
		t.Errorf("persisted displayName: %q", got.DisplayName)
	}

	_, err = client.Projects.AlertPolicies.Delete(created.Name).Context(ctx).Do()
	if err != nil {
		t.Fatalf("delete alert policy: %v", err)
	}
	_, err = client.Projects.AlertPolicies.Get(created.Name).Context(ctx).Do()
	if !errorIsCode(err, http.StatusNotFound) {
		t.Errorf("get after delete: want 404, got %v", err)
	}
}

func TestMonitoringAlerts(t *testing.T) {
	em := testutil.Start(t)
	client := newMonitoringClient(t, em)
	ctx := context.Background()

	list, err := client.Projects.Alerts.List("projects/" + project).Context(ctx).Do()
	if err != nil {
		t.Fatalf("list alerts: %v", err)
	}
	if len(list.Alerts) != 0 {
		t.Errorf("expected empty alerts, got %d", len(list.Alerts))
	}

	_, err = client.Projects.Alerts.Get("projects/" + project + "/alerts/unknown").Context(ctx).Do()
	if !errorIsCode(err, http.StatusNotFound) {
		t.Errorf("get unknown alert: want 404, got %v", err)
	}
}

func TestMonitoringNotificationChannels(t *testing.T) {
	em := testutil.Start(t)
	client := newMonitoringClient(t, em)
	ctx := context.Background()

	created, err := client.Projects.NotificationChannels.Create("projects/"+project, &monitoring.NotificationChannel{
		Type:        "email",
		DisplayName: "Go email test channel",
		Labels:      map[string]string{"email_address": "go.alerts.test@example.com"},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	if !strings.HasPrefix(created.Name, "projects/"+project+"/notificationChannels/") {
		t.Fatalf("name: %q", created.Name)
	}
	_, channelID := numericID(t, created.Name)
	if created.CreationRecord == nil || created.CreationRecord.MutateTime == "" {
		t.Errorf("creationRecord: %+v", created.CreationRecord)
	}
	if len(created.MutationRecords) != 1 {
		t.Errorf("mutationRecords: %d, want 1", len(created.MutationRecords))
	}
	if created.VerificationStatus != "" {
		t.Errorf("verificationStatus: %q, want empty", created.VerificationStatus)
	}

	got, err := client.Projects.NotificationChannels.Get(created.Name).Context(ctx).Do()
	if err != nil {
		t.Fatalf("get channel: %v", err)
	}
	if got.DisplayName != "Go email test channel" {
		t.Errorf("get displayName: %q", got.DisplayName)
	}
	if got.Type != "email" {
		t.Errorf("get type: %q, want email", got.Type)
	}

	list, err := client.Projects.NotificationChannels.List("projects/" + project).Context(ctx).Do()
	if err != nil {
		t.Fatalf("list channels: %v", err)
	}
	found := false
	for _, c := range list.NotificationChannels {
		if c.Name == created.Name {
			found = true
		}
	}
	if !found {
		t.Errorf("list missing channel %s", created.Name)
	}

	patched, err := client.Projects.NotificationChannels.Patch(created.Name, &monitoring.NotificationChannel{
		DisplayName: "renamed go email channel",
	}).UpdateMask("displayName").Context(ctx).Do()
	if err != nil {
		t.Fatalf("patch channel: %v", err)
	}
	if patched.DisplayName != "renamed go email channel" {
		t.Errorf("patched displayName: %q", patched.DisplayName)
	}
	if patched.Type != "email" {
		t.Errorf("patched type: %q, want email", patched.Type)
	}
	if len(patched.MutationRecords) != 2 {
		t.Errorf("mutationRecords after patch: %d, want 2", len(patched.MutationRecords))
	}

	// Referencing alert policy: deleting the channel while the policy
	// references it must fail with FAILED_PRECONDITION.
	policy, err := client.Projects.AlertPolicies.Create("projects/"+project, &monitoring.AlertPolicy{
		DisplayName:          "Go policy referencing channel",
		Combiner:             "OR",
		Conditions:           []*monitoring.Condition{{DisplayName: "Go condition"}},
		NotificationChannels: []string{created.Name},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create referencing policy: %v", err)
	}

	_, err = client.Projects.NotificationChannels.Delete(created.Name).Context(ctx).Do()
	if !errorIsCode(err, http.StatusBadRequest) {
		t.Fatalf("delete without force: want 400, got %v", err)
	}

	// The SDK hides the error body, so assert the FAILED_PRECONDITION
	// status over raw HTTP (a rejected delete, no state change).
	base := "http://" + em.Host + "/v3/projects/" + project + "/notificationChannels/" + channelID
	resp, body := doJSON(t, http.MethodDelete, base, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("raw delete: %d, want 400: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "FAILED_PRECONDITION") {
		t.Errorf("raw delete body: %s, want FAILED_PRECONDITION", body)
	}

	_, err = client.Projects.NotificationChannels.Delete(created.Name).Force(true).Context(ctx).Do()
	if err != nil {
		t.Fatalf("force delete: %v", err)
	}

	_, err = client.Projects.NotificationChannels.Get(created.Name).Context(ctx).Do()
	if !errorIsCode(err, http.StatusNotFound) {
		t.Errorf("get after force delete: want 404, got %v", err)
	}

	policyAfter, err := client.Projects.AlertPolicies.Get(policy.Name).Context(ctx).Do()
	if err != nil {
		t.Fatalf("get referencing policy: %v", err)
	}
	if len(policyAfter.NotificationChannels) != 0 {
		t.Errorf("policy notificationChannels: %v, want empty", policyAfter.NotificationChannels)
	}
}

func TestMonitoringDescriptorGetAndList(t *testing.T) {
	em := testutil.Start(t)
	client := newMonitoringClient(t, em)
	ctx := context.Background()

	ch := "projects/" + project + "/notificationChannelDescriptors/email"
	desc, err := client.Projects.NotificationChannelDescriptors.Get(ch).Context(ctx).Do()
	if err != nil {
		t.Fatalf("get email descriptor: %v", err)
	}
	if desc.Type != "email" {
		t.Errorf("type: %q, want email", desc.Type)
	}
	if len(desc.Labels) == 0 {
		t.Errorf("labels: %+v, want at least one", desc.Labels)
	}

	chList, err := client.Projects.NotificationChannelDescriptors.List("projects/" + project).Context(ctx).Do()
	if err != nil {
		t.Fatalf("list channel descriptors: %v", err)
	}
	foundEmail := false
	for _, d := range chList.ChannelDescriptors {
		if d.Type == "email" {
			foundEmail = true
		}
	}
	if !foundEmail {
		t.Errorf("channel descriptor list missing email")
	}

	res := "projects/" + project + "/monitoredResourceDescriptors/global"
	rd, err := client.Projects.MonitoredResourceDescriptors.Get(res).Context(ctx).Do()
	if err != nil {
		t.Fatalf("get global monitored resource descriptor: %v", err)
	}
	if rd.Type != "global" {
		t.Errorf("type: %q, want global", rd.Type)
	}

	rdList, err := client.Projects.MonitoredResourceDescriptors.List("projects/" + project).Context(ctx).Do()
	if err != nil {
		t.Fatalf("list monitored resource descriptors: %v", err)
	}
	foundGlobal := false
	for _, d := range rdList.ResourceDescriptors {
		if d.Type == "global" {
			foundGlobal = true
		}
	}
	if !foundGlobal {
		t.Errorf("monitored resource descriptor list missing global")
	}
}
