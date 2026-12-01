// Scenario: Bluepeak Robotics runs an order dispatch service.
// The dispatch app publishes order-created events and a worker pulls them.
// Services: Pub/Sub, via PUBSUB_EMULATOR_HOST.

package cirecipe

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/pubsub"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestPubsubOrderCreatedEventRoundTrip(t *testing.T) {
	host := os.Getenv("PUBSUB_EMULATOR_HOST")
	if host == "" {
		t.Fatal("PUBSUB_EMULATOR_HOST not set")
	}
	project := os.Getenv("GOOGLE_CLOUD_PROJECT")
	if project == "" {
		project = "ci-project"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := pubsub.NewClient(ctx, project)
	if err != nil {
		t.Fatalf("pubsub client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	topic, err := client.CreateTopic(ctx, "order-created")
	if err != nil {
		if status.Code(err) != codes.AlreadyExists {
			t.Fatalf("create topic: %v", err)
		}
		topic = client.Topic("order-created")
	}

	sub, err := client.CreateSubscription(ctx, "order-created-worker", pubsub.SubscriptionConfig{
		Topic:       topic,
		AckDeadline: 10 * time.Second,
	})
	if err != nil {
		if status.Code(err) != codes.AlreadyExists {
			t.Fatalf("create subscription: %v", err)
		}
		sub = client.Subscription("order-created-worker")
	}

	payload := "order-created-event-7f3a"
	res := topic.Publish(ctx, &pubsub.Message{Data: []byte(payload)})
	if _, err := res.Get(ctx); err != nil {
		t.Fatalf("publish: %v", err)
	}

	recvCtx, recvCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer recvCancel()
	var mu sync.Mutex
	received := []string{}
	err = sub.Receive(recvCtx, func(_ context.Context, m *pubsub.Message) {
		mu.Lock()
		received = append(received, string(m.Data))
		mu.Unlock()
		m.Ack()
		if string(m.Data) == payload {
			recvCancel()
		}
	})
	if err != nil && err != context.Canceled && err != context.DeadlineExceeded {
		t.Fatalf("receive: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, s := range received {
		if s == payload {
			return
		}
	}
	t.Errorf("payload %q not received (got %v)", payload, received)
}
