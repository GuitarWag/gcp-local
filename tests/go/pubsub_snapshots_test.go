package gcplocaltest

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"cloud.google.com/go/pubsub"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

func TestPubSubRESTListsFullResources(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/v1/projects/" + project)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := newPubSubClient(t, em)
	topic, err := client.CreateTopic(ctx, "gorest-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	if _, err := client.CreateSubscription(ctx, "gorest-s", pubsub.SubscriptionConfig{
		Topic: topic, AckDeadline: 25 * time.Second,
	}); err != nil {
		t.Fatalf("create sub: %v", err)
	}

	resp, body := doJSON(t, http.MethodGet, base+"/topics", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("topics list: %d %s", resp.StatusCode, body)
	}
	var topics struct {
		Topics []struct {
			Name string `json:"name"`
		} `json:"topics"`
	}
	if err := json.Unmarshal(body, &topics); err != nil {
		t.Fatalf("decode topics: %v", err)
	}
	if len(topics.Topics) != 1 {
		t.Fatalf("topics = %d entries, want 1", len(topics.Topics))
	}
	tp := topics.Topics[0]
	if tp.Name != "projects/"+project+"/topics/gorest-t" {
		t.Errorf("topic name = %q, want full path", tp.Name)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/subscriptions", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("subscriptions list: %d %s", resp.StatusCode, body)
	}
	var subs struct {
		Subscriptions []struct {
			Name               string            `json:"name"`
			Topic              string            `json:"topic"`
			AckDeadlineSeconds int               `json:"ackDeadlineSeconds"`
			PushConfig         map[string]any    `json:"pushConfig"`
			Labels             map[string]string `json:"labels"`
		} `json:"subscriptions"`
	}
	if err := json.Unmarshal(body, &subs); err != nil {
		t.Fatalf("decode subscriptions: %v", err)
	}
	if len(subs.Subscriptions) != 1 {
		t.Fatalf("subscriptions = %d entries, want 1", len(subs.Subscriptions))
	}
	sp := subs.Subscriptions[0]
	if sp.Name != "projects/"+project+"/subscriptions/gorest-s" {
		t.Errorf("sub name = %q, want full path", sp.Name)
	}
	if sp.Topic != "projects/"+project+"/topics/gorest-t" {
		t.Errorf("sub topic = %q, want full path", sp.Topic)
	}
	if sp.AckDeadlineSeconds != 25 {
		t.Errorf("ackDeadlineSeconds = %d, want 25", sp.AckDeadlineSeconds)
	}
	if sp.PushConfig != nil {
		t.Errorf("pushConfig = %v, want absent", sp.PushConfig)
	}
}

func TestPubSubRESTListsPaging(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/v1/projects/" + project)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := newPubSubClient(t, em)
	for _, name := range []string{"p0", "p1", "p2"} {
		if _, err := client.CreateTopic(ctx, name); err != nil {
			t.Fatalf("create topic %s: %v", name, err)
		}
	}

	type topicsPage struct {
		Topics []struct {
			Name string `json:"name"`
		} `json:"topics"`
		NextPageToken string `json:"nextPageToken"`
	}

	resp, body := doJSON(t, http.MethodGet, base+"/topics?pageSize=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("topics page 1: %d %s", resp.StatusCode, body)
	}
	var p1 topicsPage
	if err := json.Unmarshal(body, &p1); err != nil {
		t.Fatalf("decode topics page 1: %v", err)
	}
	if len(p1.Topics) != 2 {
		t.Fatalf("page 1 = %d entries, want 2", len(p1.Topics))
	}
	if p1.Topics[0].Name != "projects/"+project+"/topics/p0" {
		t.Errorf("page 1 entry 0 = %q, want p0", p1.Topics[0].Name)
	}
	if p1.Topics[1].Name != "projects/"+project+"/topics/p1" {
		t.Errorf("page 1 entry 1 = %q, want p1", p1.Topics[1].Name)
	}
	if p1.NextPageToken != "2" {
		t.Errorf("nextPageToken = %q, want \"2\"", p1.NextPageToken)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/topics?pageToken=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("topics page 2: %d %s", resp.StatusCode, body)
	}
	var p2 topicsPage
	if err := json.Unmarshal(body, &p2); err != nil {
		t.Fatalf("decode topics page 2: %v", err)
	}
	if len(p2.Topics) != 1 {
		t.Fatalf("page 2 = %d entries, want 1", len(p2.Topics))
	}
	if p2.Topics[0].Name != "projects/"+project+"/topics/p2" {
		t.Errorf("page 2 entry = %q, want p2", p2.Topics[0].Name)
	}
	if p2.NextPageToken != "" {
		t.Errorf("nextPageToken = %q, want absent", p2.NextPageToken)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/topics?pageToken=3", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("topics after end: %d %s", resp.StatusCode, body)
	}
	var p3 topicsPage
	if err := json.Unmarshal(body, &p3); err != nil {
		t.Fatalf("decode topics after end: %v", err)
	}
	if len(p3.Topics) != 0 {
		t.Errorf("topics after end = %d entries, want 0", len(p3.Topics))
	}
	if p3.NextPageToken != "" {
		t.Errorf("nextPageToken = %q, want absent", p3.NextPageToken)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/topics?pageToken=4", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("topics pageToken=4 = %d, want 400: %s", resp.StatusCode, body)
	}
}
