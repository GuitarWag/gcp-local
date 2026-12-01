// Scenario: Bluepeak Robotics runs an order dispatch service.
// The dispatch app keeps its order state in a Firestore document.
// Services: Firestore, via FIRESTORE_EMULATOR_HOST.

package cirecipe

import (
	"context"
	"os"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
)

func TestFirestoreOrderDocumentRoundTrip(t *testing.T) {
	host := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if host == "" {
		t.Fatal("FIRESTORE_EMULATOR_HOST not set")
	}
	project := os.Getenv("GOOGLE_CLOUD_PROJECT")
	if project == "" {
		project = "ci-project"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := firestore.NewClient(ctx, project)
	if err != nil {
		t.Fatalf("firestore client: %v", err)
	}
	defer func() { _ = client.Close() }()

	doc := client.Collection("orders").Doc("o-1001")
	_, err = doc.Set(ctx, map[string]any{
		"status": "dispatched",
		"total":  12500,
		"items":  3,
	})
	if err != nil {
		t.Fatalf("set: %v", err)
	}

	snap, err := doc.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	data := snap.Data()
	if data == nil {
		t.Fatal("order document has no data")
	}
	if data["status"] != "dispatched" {
		t.Errorf("status = %v, want %q", data["status"], "dispatched")
	}
	if data["total"] != int64(12500) {
		t.Errorf("total = %v (%T), want int64(12500)", data["total"], data["total"])
	}
	if data["items"] != int64(3) {
		t.Errorf("items = %v (%T), want int64(3)", data["items"], data["items"])
	}
}
