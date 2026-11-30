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
