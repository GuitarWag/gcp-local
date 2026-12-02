package gcplocaltest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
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

// numericIDString extracts just the id segment from a resource name.
func numericIDString(t *testing.T, name string) string {
	t.Helper()
	_, id := numericID(t, name)
	return id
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

	secondType := "custom.googleapis.com/go/test-second-descriptor"
	second, err := client.Projects.MetricDescriptors.Create("projects/"+project, &monitoring.MetricDescriptor{
		Type:        secondType,
		MetricKind:  "GAUGE",
		ValueType:   "DOUBLE",
		DisplayName: "Go metric descriptor raw delete",
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create second metric descriptor: %v", err)
	}
	resp, _ := doJSON(t, http.MethodDelete, "http://"+em.Host+"/v3/projects/"+project+"/metricDescriptors/"+url.PathEscape(secondType), nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("raw delete status: %d, want 204", resp.StatusCode)
	}
	_, err = client.Projects.MetricDescriptors.Get(second.Name).Context(ctx).Do()
	if !errorIsCode(err, http.StatusNotFound) {
		t.Errorf("get after raw delete: want 404, got %v", err)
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

// rawBody performs a raw request with the literal string body — used for
// malformed-JSON and method-not-allowed branches that do not round-trip
// through the SDK's marshaling.
func rawBody(t *testing.T, method, url, raw string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(raw))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp, out
}

func TestMonitoringDeletion404s(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v3/projects/" + project

	// DELETE unknown metric descriptor type
	resp, _ := doJSON(t, http.MethodDelete, base+"/metricDescriptors/unknown-type", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("metric descriptor delete: %d, want 404", resp.StatusCode)
	}

	// DELETE unknown alert policy id
	resp, _ = doJSON(t, http.MethodDelete, base+"/alertPolicies/999999999", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("alert policy delete: %d, want 404", resp.StatusCode)
	}

	// DELETE unknown notification channel id
	resp, _ = doJSON(t, http.MethodDelete, base+"/notificationChannels/999999999", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("notification channel delete: %d, want 404", resp.StatusCode)
	}
}

func TestMonitoringCreateValidationErrors(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v3/projects/" + project

	// metricDescriptors: missing type
	resp, body := doJSON(t, http.MethodPost, base+"/metricDescriptors", map[string]any{"displayName": "x"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("missing type: %d, want 400: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "INVALID_ARGUMENT") {
		t.Errorf("missing type: want INVALID_ARGUMENT, got %s", body)
	}

	// metricDescriptors: empty type
	resp, body = doJSON(t, http.MethodPost, base+"/metricDescriptors", map[string]any{"type": ""})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("empty type: %d, want 400: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "INVALID_ARGUMENT") {
		t.Errorf("empty type: want INVALID_ARGUMENT, got %s", body)
	}

	// notificationChannels: missing type
	resp, body = doJSON(t, http.MethodPost, base+"/notificationChannels", map[string]any{
		"labels": map[string]string{"email_address": "alpine@example.com"},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("missing channel type: %d, want 400: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "INVALID_ARGUMENT") {
		t.Errorf("missing channel type: want INVALID_ARGUMENT, got %s", body)
	}
}

func TestMonitoringMalformedJSONReturns400(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v3/projects/" + project

	for _, family := range []string{"metricDescriptors", "alertPolicies", "timeSeries"} {
		resp, body := rawBody(t, http.MethodPost, base+"/"+family, "not-json{")
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400: %s", family, resp.StatusCode, body)
		}
		if !strings.Contains(string(body), "INVALID_ARGUMENT") {
			t.Errorf("%s: want INVALID_ARGUMENT, got %s", family, body)
		}
	}
}

func TestMonitoringMethodNotAllowed(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v3/projects/" + project

	cases := []struct {
		method, path string
	}{
		{http.MethodPost, "metricDescriptors/custom.googleapis.com/ts/405-probe"},
		{http.MethodDelete, "metricDescriptors"},
		{http.MethodPatch, "alertPolicies"},
		{http.MethodPut, "alertPolicies/1"},
		{http.MethodPost, "alerts"},
		{http.MethodDelete, "alerts/1"},
		{http.MethodPost, "monitoredResourceDescriptors"},
		{http.MethodDelete, "notificationChannelDescriptors/email"},
		{http.MethodPost, "notificationChannels/1"},
		{http.MethodPut, "timeSeries"},
	}
	for _, c := range cases {
		resp, body := doJSON(t, c.method, base+"/"+c.path, nil)
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: %d, want 405: %s", c.method, c.path, resp.StatusCode, body)
		}
		if !strings.Contains(string(body), "METHOD_NOT_ALLOWED") {
			t.Errorf("%s %s: want METHOD_NOT_ALLOWED, got %s", c.method, c.path, body)
		}
	}
}

func TestMonitoringAlertPolicyBranches(t *testing.T) {
	em := testutil.Start(t)
	client := newMonitoringClient(t, em)
	ctx := context.Background()

	created, err := client.Projects.AlertPolicies.Create("projects/"+project, &monitoring.AlertPolicy{
		DisplayName: "Alpine probe policy",
		Combiner:    "OR",
		Conditions:  []*monitoring.Condition{{DisplayName: "Go condition"}},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create alert policy: %v", err)
	}

	// PATCH without updateMask: displayName and enabled apply; read-only
	// fields in the body are ignored.
	patched, err := client.Projects.AlertPolicies.Patch(created.Name, &monitoring.AlertPolicy{
		DisplayName:    "renamed probe policy",
		Enabled:        true,
		CreationRecord: &monitoring.MutationRecord{MutateTime: "2099-01-01T00:00:00Z", MutatedBy: "bogus"},
		Validity:       &monitoring.Status{Message: "bogus"},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("patch alert policy without mask: %v", err)
	}
	if patched.DisplayName != "renamed probe policy" {
		t.Errorf("displayName: %q, want renamed probe policy", patched.DisplayName)
	}
	if !patched.Enabled {
		t.Errorf("enabled: %v, want true", patched.Enabled)
	}
	if patched.Validity != nil {
		t.Errorf("validity: %+v, want nil (read-only field ignored)", patched.Validity)
	}
	if patched.CreationRecord != nil && patched.CreationRecord.MutateTime == "2099-01-01T00:00:00Z" {
		t.Errorf("creationRecord.mutateTime: %q, want unchanged from create", patched.CreationRecord.MutateTime)
	}

	// PATCH without updateMask with an empty displayName: the empty field
	// must be skipped, not stored.
	id := numericIDString(t, created.Name)
	resp, body := rawBody(t, http.MethodPatch, "http://"+em.Host+"/v3/projects/"+project+"/alertPolicies/"+id, `{"displayName":""}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch alert policy with empty displayName: %d %s", resp.StatusCode, body)
	}
	var after map[string]any
	if err := json.Unmarshal(body, &after); err != nil {
		t.Fatalf("patch alert policy with empty displayName reply: %v", err)
	}
	if after["displayName"] != "renamed probe policy" {
		t.Errorf("displayName: %v, want renamed probe policy (empty body field skipped)", after["displayName"])
	}
	got, err := client.Projects.AlertPolicies.Get(created.Name).Context(ctx).Do()
	if err != nil {
		t.Fatalf("get after empty-displayName patch: %v", err)
	}
	if got.DisplayName != "renamed probe policy" {
		t.Errorf("persisted displayName: %q, want renamed probe policy", got.DisplayName)
	}

	// PATCH with an unknown updateMask field → 400
	_, err = client.Projects.AlertPolicies.Patch(created.Name, &monitoring.AlertPolicy{
		DisplayName: "x",
	}).UpdateMask("bogus").Context(ctx).Do()
	if !errorIsCode(err, http.StatusBadRequest) {
		t.Errorf("unknown updateMask: want 400, got %v", err)
	}

	// PATCH unknown alert policy id → 404
	_, err = client.Projects.AlertPolicies.Patch("projects/"+project+"/alertPolicies/999999999", &monitoring.AlertPolicy{
		DisplayName: "x",
	}).Context(ctx).Do()
	if !errorIsCode(err, http.StatusNotFound) {
		t.Errorf("patch unknown policy: want 404, got %v", err)
	}
}

func TestMonitoringChannelPatchBranches(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v3/projects/" + project

	client := newMonitoringClient(t, em)
	ctx := context.Background()
	channel, err := client.Projects.NotificationChannels.Create("projects/"+project, &monitoring.NotificationChannel{
		Type:        "email",
		DisplayName: "Alpine probe channel",
		Description: "original description",
		Labels:      map[string]string{"email_address": "alpine@example.com"},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	name := channel.Name
	id := name[strings.LastIndex(name, "/")+1:]

	// PATCH without updateMask: non-empty displayName applies; an
	// empty-string description is skipped (covers isEmptyValue).
	resp, body := rawBody(t, http.MethodPatch, base+"/notificationChannels/"+id, `{"displayName":"renamed probe channel","description":""}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch channel: %d %s", resp.StatusCode, body)
	}
	var patched map[string]any
	if err := json.Unmarshal(body, &patched); err != nil {
		t.Fatalf("patch channel body: %v", err)
	}
	if patched["displayName"] != "renamed probe channel" {
		t.Errorf("displayName: %v, want renamed probe channel", patched["displayName"])
	}
	if patched["description"] != "original description" {
		t.Errorf("description: %v, want original description (empty body field skipped)", patched["description"])
	}

	// PATCH unknown channel id → 404
	_, err = client.Projects.NotificationChannels.Patch("projects/"+project+"/notificationChannels/999999999", &monitoring.NotificationChannel{
		DisplayName: "x",
	}).Context(ctx).Do()
	if !errorIsCode(err, http.StatusNotFound) {
		t.Errorf("patch unknown channel: want 404, got %v", err)
	}

	// PATCH with unknown updateMask field → 400
	_, err = client.Projects.NotificationChannels.Patch(name, &monitoring.NotificationChannel{
		DisplayName: "x",
	}).UpdateMask("bogus").Context(ctx).Do()
	if !errorIsCode(err, http.StatusBadRequest) {
		t.Errorf("unknown updateMask: want 400, got %v", err)
	}
}

func TestMonitoringDescriptorFallbacks(t *testing.T) {
	em := testutil.Start(t)
	client := newMonitoringClient(t, em)
	ctx := context.Background()

	// GET unknown monitoredResourceDescriptors type → 404
	_, err := client.Projects.MonitoredResourceDescriptors.Get("projects/" + project + "/monitoredResourceDescriptors/unknown-type").Context(ctx).Do()
	if !errorIsCode(err, http.StatusNotFound) {
		t.Errorf("unknown monitored resource descriptor: want 404, got %v", err)
	}

	// GET unknown notificationChannelDescriptors type → 404
	_, err = client.Projects.NotificationChannelDescriptors.Get("projects/" + project + "/notificationChannelDescriptors/unknown-type").Context(ctx).Do()
	if !errorIsCode(err, http.StatusNotFound) {
		t.Errorf("unknown notification channel descriptor: want 404, got %v", err)
	}

	// GET /v3/projects/{p}/uptime → 404 fall-through (raw HTTP)
	resp, _ := doJSON(t, http.MethodGet, "http://"+em.Host+"/v3/projects/"+project+"/uptime", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("uptime fall-through: %d, want 404", resp.StatusCode)
	}
}

func TestMonitoringForceDeleteUnreferencedChannel(t *testing.T) {
	em := testutil.Start(t)
	client := newMonitoringClient(t, em)
	ctx := context.Background()

	created, err := client.Projects.NotificationChannels.Create("projects/"+project, &monitoring.NotificationChannel{
		Type:        "email",
		DisplayName: "Alpine probe channel",
		Labels:      map[string]string{"email_address": "alpine@example.com"},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	name := created.Name
	id := name[strings.LastIndex(name, "/")+1:]

	// Force delete with no referencing policies → 204
	resp, _ := doJSON(t, http.MethodDelete, "http://"+em.Host+"/v3/projects/"+project+"/notificationChannels/"+id+"?force=true", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("force delete unreferenced channel: %d, want 204", resp.StatusCode)
	}
}

func TestMonitoringAlertPolicyBranchesV2(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v3/projects/" + project
	client := newMonitoringClient(t, em)
	ctx := context.Background()

	// List with two policies exercises the sort comparator.
	p1, err := client.Projects.AlertPolicies.Create("projects/"+project, &monitoring.AlertPolicy{
		DisplayName: "sort probe one",
		Combiner:    "OR",
		Conditions:  []*monitoring.Condition{{DisplayName: "c1"}},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create sort probe one: %v", err)
	}
	p2, err := client.Projects.AlertPolicies.Create("projects/"+project, &monitoring.AlertPolicy{
		DisplayName: "sort probe two",
		Combiner:    "OR",
		Conditions:  []*monitoring.Condition{{DisplayName: "c2"}},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create sort probe two: %v", err)
	}
	list, err := client.Projects.AlertPolicies.List("projects/" + project).Context(ctx).Do()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list.AlertPolicies) < 2 {
		t.Errorf("list: want ≥2 policies, got %d", len(list.AlertPolicies))
	}

	// Read-only fields in the create body are stripped before storage.
	resp, body := rawBody(t, http.MethodPost, base+"/alertPolicies",
		`{"name":"bogus","creationRecord":{"mutateTime":"bogus","mutatedBy":"bogus"},"validity":{"code":"INVALID_ARGUMENT","message":"x"},"displayName":"strip probe"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create with read-only fields: %d %s", resp.StatusCode, body)
	}
	var created map[string]any
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("create body: %v", err)
	}
	if created["name"] == "bogus" {
		t.Errorf("name: bogus survived, want auto-assigned: %v", created["name"])
	}
	if _, ok := created["creationRecord"].(map[string]any); !ok {
		t.Errorf("creationRecord: want auto-populated map, got %v", created["creationRecord"])
	}

	// Empty-body PATCH succeeds and keeps the stored policy.
	resp, body = rawBody(t, http.MethodPatch, base+"/alertPolicies/"+numericIDString(t, p1.Name), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("empty-body PATCH: %d %s", resp.StatusCode, body)
	}

	// Malformed PATCH JSON → 400.
	resp, body = rawBody(t, http.MethodPatch, base+"/alertPolicies/"+numericIDString(t, p2.Name), "not-json{")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("malformed PATCH: %d, want 400: %s", resp.StatusCode, body)
	}

	// updateMask with an empty segment is tolerated.
	resp, body = rawBody(t, http.MethodPatch, base+"/alertPolicies/"+numericIDString(t, p2.Name)+"?updateMask=displayName,,enabled",
		`{"displayName":"mask probe"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mask with empty segment: %d %s", resp.StatusCode, body)
	}
	var renamed map[string]any
	if err := json.Unmarshal(body, &renamed); err != nil {
		t.Fatalf("mask-patch body: %v", err)
	}
	if renamed["displayName"] != "mask probe" {
		t.Errorf("displayName: %v, want mask probe", renamed["displayName"])
	}

	// Five-segment path falls through → 404.
	resp, _ = doJSON(t, http.MethodGet, base+"/alertPolicies/1/extra", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("five-segment alertPolicies path: %d, want 404", resp.StatusCode)
	}
}

func TestMonitoringChannelEdgeBranches(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v3/projects/" + project
	client := newMonitoringClient(t, em)
	ctx := context.Background()

	// Collection DELETE → 405.
	resp, body := doJSON(t, http.MethodDelete, base+"/notificationChannels", nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("collection DELETE: %d, want 405: %s", resp.StatusCode, body)
	}

	// Five-segment path falls through → 404.
	resp, _ = doJSON(t, http.MethodGet, base+"/notificationChannels/1/extra", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("five-segment channel path: %d, want 404", resp.StatusCode)
	}

	// Bad JSON POST → 400.
	resp, _ = rawBody(t, http.MethodPost, base+"/notificationChannels", "not-json{")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad JSON POST: %d, want 400", resp.StatusCode)
	}

	// Literal null body POST → 400.
	resp, _ = rawBody(t, http.MethodPost, base+"/notificationChannels", "null")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("null body POST: %d, want 400", resp.StatusCode)
	}

	// Two channels in the list exercise the sort comparator.
	c1, err := client.Projects.NotificationChannels.Create("projects/"+project, &monitoring.NotificationChannel{
		Type:        "email",
		DisplayName: "sort probe one",
		Labels:      map[string]string{"email_address": "one@example.com"},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create sort probe one: %v", err)
	}
	if _, err := client.Projects.NotificationChannels.Create("projects/"+project, &monitoring.NotificationChannel{
		Type:        "email",
		DisplayName: "sort probe two",
		Labels:      map[string]string{"email_address": "two@example.com"},
	}).Context(ctx).Do(); err != nil {
		t.Fatalf("create sort probe two: %v", err)
	}
	list, err := client.Projects.NotificationChannels.List("projects/" + project).Context(ctx).Do()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list.NotificationChannels) < 2 {
		t.Errorf("list: want ≥2 channels, got %d", len(list.NotificationChannels))
	}

	// PATCH with a null field → field skipped, channel unchanged.
	resp, body = rawBody(t, http.MethodPatch, base+"/notificationChannels/"+numericIDString(t, c1.Name), `{"displayName":null}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("null-field PATCH: %d %s", resp.StatusCode, body)
	}
	var patched map[string]any
	if err := json.Unmarshal(body, &patched); err != nil {
		t.Fatalf("null-field PATCH body: %v", err)
	}
	if patched["displayName"] != "sort probe one" {
		t.Errorf("displayName: %v, want sort probe one (null field skipped)", patched["displayName"])
	}

	// PATCH with an empty labels map → skipped, channel unchanged.
	resp, body = rawBody(t, http.MethodPatch, base+"/notificationChannels/"+numericIDString(t, c1.Name), `{"labels":{}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("empty-map PATCH: %d %s", resp.StatusCode, body)
	}

	// PATCH with a bool field → applied (default isEmptyValue branch).
	resp, body = rawBody(t, http.MethodPatch, base+"/notificationChannels/"+numericIDString(t, c1.Name), `{"enabled":true}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bool-field PATCH: %d %s", resp.StatusCode, body)
	}
	var enabled map[string]any
	if err := json.Unmarshal(body, &enabled); err != nil {
		t.Fatalf("bool-field PATCH body: %v", err)
	}
	if enabled["enabled"] != true {
		t.Errorf("enabled: %v, want true", enabled["enabled"])
	}

	// PATCH with a valid updateMask → applied via the mask path.
	resp, body = rawBody(t, http.MethodPatch, base+"/notificationChannels/"+numericIDString(t, c1.Name)+"?updateMask=displayName", `{"displayName":"mask-renamed"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid-mask PATCH: %d %s", resp.StatusCode, body)
	}
	var masked map[string]any
	if err := json.Unmarshal(body, &masked); err != nil {
		t.Fatalf("valid-mask PATCH body: %v", err)
	}
	if masked["displayName"] != "mask-renamed" {
		t.Errorf("displayName: %v, want mask-renamed", masked["displayName"])
	}

	// PATCH with an all-empty updateMask → 200, nothing applied.
	resp, _ = rawBody(t, http.MethodPatch, base+"/notificationChannels/"+numericIDString(t, c1.Name)+"?updateMask=,,", `{}`)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("empty-segment mask PATCH: %d, want 200", resp.StatusCode)
	}

	// PATCH with a read-only field in the body → stripped.
	resp, body = rawBody(t, http.MethodPatch, base+"/notificationChannels/"+numericIDString(t, c1.Name), `{"name":"bogus"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("read-only PATCH: %d %s", resp.StatusCode, body)
	}
	var ro map[string]any
	if err := json.Unmarshal(body, &ro); err != nil {
		t.Fatalf("read-only PATCH body: %v", err)
	}
	if ro["name"] == "bogus" {
		t.Errorf("name: bogus survived, want unchanged: %v", ro["name"])
	}

	// Malformed PATCH JSON → 400.
	resp, body = rawBody(t, http.MethodPatch, base+"/notificationChannels/"+numericIDString(t, c1.Name), "not-json{")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("malformed PATCH: %d, want 400: %s", resp.StatusCode, body)
	}
}

func TestMonitoringChannelForceDeleteReferencingPolicy(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v3/projects/" + project
	client := newMonitoringClient(t, em)
	ctx := context.Background()

	// Create the channel to be deleted.
	channel, err := client.Projects.NotificationChannels.Create("projects/"+project, &monitoring.NotificationChannel{
		Type:        "email",
		DisplayName: "force delete referenced channel",
		Labels:      map[string]string{"email_address": "force-delete@example.com"},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	channelName := channel.Name

	// A policy referencing the channel plus a second channel.
	other, err := client.Projects.NotificationChannels.Create("projects/"+project, &monitoring.NotificationChannel{
		Type:        "email",
		DisplayName: "surviving channel",
		Labels:      map[string]string{"email_address": "survivor@example.com"},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create surviving channel: %v", err)
	}
	policy, err := client.Projects.AlertPolicies.Create("projects/"+project, &monitoring.AlertPolicy{
		DisplayName:          "referencing policy",
		Combiner:             "OR",
		NotificationChannels: []string{channelName, other.Name},
		Conditions:           []*monitoring.Condition{{DisplayName: "c"}},
	}).Context(ctx).Do()
	if err != nil {
		t.Fatalf("create referencing policy: %v", err)
	}

	// DELETE without force → 400 FAILED_PRECONDITION.
	id := channelName[strings.LastIndex(channelName, "/")+1:]
	resp, body := doJSON(t, http.MethodDelete, base+"/notificationChannels/"+id, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("delete referenced channel without force: %d, want 400: %s", resp.StatusCode, body)
	}

	// DELETE with force → 204, and the policy survives with only the
	// surviving channel left in notificationChannels.
	resp, _ = doJSON(t, http.MethodDelete, base+"/notificationChannels/"+id+"?force=true", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("force delete referenced channel: %d, want 204", resp.StatusCode)
	}
	policyAfter, err := client.Projects.AlertPolicies.Get(policy.Name).Context(ctx).Do()
	if err != nil {
		t.Fatalf("get referencing policy: %v", err)
	}
	if len(policyAfter.NotificationChannels) != 1 || policyAfter.NotificationChannels[0] != other.Name {
		t.Errorf("notificationChannels after force delete: %v, want [%s]", policyAfter.NotificationChannels, other.Name)
	}

	// Raw-create a policy whose notificationChannels is a string; the
	// referencing-scan loop skips it.
	resp, _ = rawBody(t, http.MethodPost, base+"/alertPolicies", `{"displayName":"string-channel policy","notificationChannels":"not-an-array"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("raw create string-channel policy: %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, http.MethodDelete, base+"/notificationChannels/"+numericIDString(t, other.Name)+"?force=true", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("force delete surviving channel: %d, want 204", resp.StatusCode)
	}
}

func TestMonitoringMetricDescriptorBranches(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v3/projects/" + project
	client := newMonitoringClient(t, em)
	ctx := context.Background()

	// GET metricDescriptors/ (empty type) → 400.
	resp, body := doJSON(t, http.MethodGet, base+"/metricDescriptors/", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("empty metric descriptor type: %d, want 400: %s", resp.StatusCode, body)
	}

	// Two descriptors → list exercises the sort comparator.
	if _, err := client.Projects.MetricDescriptors.Create("projects/"+project, &monitoring.MetricDescriptor{
		Type:        "custom.googleapis.com/edge/sort-two",
		MetricKind:  "GAUGE",
		ValueType:   "DOUBLE",
		DisplayName: "sort two",
	}).Context(ctx).Do(); err != nil {
		t.Fatalf("create sort two: %v", err)
	}
	if _, err := client.Projects.MetricDescriptors.Create("projects/"+project, &monitoring.MetricDescriptor{
		Type:        "custom.googleapis.com/edge/sort-one",
		MetricKind:  "GAUGE",
		ValueType:   "DOUBLE",
		DisplayName: "sort one",
	}).Context(ctx).Do(); err != nil {
		t.Fatalf("create sort one: %v", err)
	}
	list, err := client.Projects.MetricDescriptors.List("projects/" + project).Context(ctx).Do()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list.MetricDescriptors) < 2 {
		t.Errorf("list: want ≥2 descriptors, got %d", len(list.MetricDescriptors))
	}

	// Five-segment alerts path falls through → 404.
	resp, _ = doJSON(t, http.MethodGet, base+"/alerts/1/extra", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("five-segment alerts path: %d, want 404", resp.StatusCode)
	}
}
