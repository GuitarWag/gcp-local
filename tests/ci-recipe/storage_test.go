// Scenario: Bluepeak Robotics runs an order dispatch service.
// The dispatch app stores each order's receipt in GCS as an object.
// Services: Storage, via STORAGE_EMULATOR_HOST.
package cirecipe

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"cloud.google.com/go/storage"
	"google.golang.org/api/googleapi"
)

func TestStorageReceiptRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	host := os.Getenv("STORAGE_EMULATOR_HOST")
	if host == "" {
		t.Fatal("STORAGE_EMULATOR_HOST not set")
	}
	project := os.Getenv("GOOGLE_CLOUD_PROJECT")
	if project == "" {
		project = "ci-project"
	}

	client, err := storage.NewClient(ctx)
	if err != nil {
		t.Fatalf("storage client: %v", err)
	}
	defer client.Close()

	const bucket = "bluepeak-order-receipts"
	if err := client.Bucket(bucket).Create(ctx, project, nil); err != nil {
		var gerr *googleapi.Error
		if !errors.As(err, &gerr) || gerr.Code != 409 {
			t.Fatalf("create bucket: %v", err)
		}
	}

	const object = "orders/o-1001/receipt.txt"
	const want = "receipt for order 1001"

	w := client.Bucket(bucket).Object(object).NewWriter(ctx)
	w.ContentType = "text/plain"
	if _, err := w.Write([]byte(want)); err != nil {
		t.Fatalf("write object: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	r, err := client.Bucket(bucket).Object(object).NewReader(ctx)
	if err != nil {
		t.Fatalf("new reader: %v", err)
	}
	defer r.Close()
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read object: %v", err)
	}
	if string(got) != want {
		t.Errorf("unexpected object body: %q", string(got))
	}
}
