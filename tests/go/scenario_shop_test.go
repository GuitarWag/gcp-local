// README — Acme Books, an online bookstore (fictional company).
//
// Acme Books is an online bookstore. Each order flows through five services:
//
//   1. Secret Manager — stores the fake payment API key the app uses to
//      call the payment provider.
//   2. Storage — stores the receipt PDF for each order (receipts/<orderId>.pdf).
//   3. Pub/Sub — notifies the order worker when an order is created
//      (topic "orders", subscription "order-created-sub").
//   4. KMS — encrypts the card token before it is persisted.
//   5. Firestore — stores the processed order document (orders/<orderId>).
//
// One test runs the whole flow against the emulator: it creates the
// fixtures with the real SDK clients, publishes an order-created message,
// lets a worker (this test) receive, ack, encrypt and write the order
// document, then asserts the result round-trips.

package gcplocaltest

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"strconv"
	"sync"
	"testing"
	"time"

	kmspb "cloud.google.com/go/kms/apiv1/kmspb"
	"cloud.google.com/go/pubsub"
	secretmanager "cloud.google.com/go/secretmanager/apiv1"
	secretmanagerpb "cloud.google.com/go/secretmanager/apiv1/secretmanagerpb"
	"google.golang.org/api/option"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// newSecretManagerClient opens the Secret Manager REST client: the service has no
// gRPC surface, and the client appends the /v1 prefix to the host-root endpoint itself.
func newSecretManagerClient(t *testing.T, em *testutil.Emulator) *secretmanager.Client {
	t.Helper()
	client, err := secretmanager.NewRESTClient(context.Background(),
		option.WithoutAuthentication(),
		option.WithEndpoint("http://"+em.Host),
	)
	if err != nil {
		t.Fatalf("secretmanager client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// minimalPDF builds a one-page PDF with the given title and a correct xref table,
// so any PDF reader can load it. The receipt the scenario uploads is this blob.
func minimalPDF(title string) []byte {
	stream := "BT /F1 18 Tf 72 720 Td (" + title + ") Tj ET"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		"<< /Length " + strconv.Itoa(len(stream)) + " >>\nstream\n" + stream + "\nendstream",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, len(objects))
	for i, obj := range objects {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return buf.Bytes()
}

func TestScenarioShopOrderFlow(t *testing.T) {
	em := testutil.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Clients: Storage, Pub/Sub and Firestore helpers set their *_EMULATOR_HOST
	// via t.Setenv, the way the existing tests do. Secret Manager and KMS helpers
	// use option.WithEndpoint with the emulator host directly.
	storageClient := newClient(t, em)
	pubsubClient := newPubSubClient(t, em)
	firestoreClient := newFirestore(t, em)
	kmsClient := newKMSClient(t, em)
	secretClient := newSecretManagerClient(t, em)

	// 2. Secret Manager: create the secret, add a fake payment API key, and read
	// the latest version back. The SDK decodes the base64 payload for us.
	const fakePaymentAPIKey = "sk_fake_payment_key_9f8e7d6c5b4a"
	secretName := "projects/" + project + "/secrets/acme-api-key"
	if _, err := secretClient.CreateSecret(ctx, &secretmanagerpb.CreateSecretRequest{
		Parent:   "projects/" + project,
		SecretId: "acme-api-key",
		Secret:   &secretmanagerpb.Secret{},
	}); err != nil {
		t.Fatalf("create secret: %v", err)
	}
	if _, err := secretClient.AddSecretVersion(ctx, &secretmanagerpb.AddSecretVersionRequest{
		Parent:  secretName,
		Payload: &secretmanagerpb.SecretPayload{Data: []byte(fakePaymentAPIKey)},
	}); err != nil {
		t.Fatalf("add secret version: %v", err)
	}
	access, err := secretClient.AccessSecretVersion(ctx, &secretmanagerpb.AccessSecretVersionRequest{
		Name: secretName + "/versions/latest",
	})
	if err != nil {
		t.Fatalf("access secret version: %v", err)
	}
	if access.Payload == nil || string(access.Payload.Data) != fakePaymentAPIKey {
		t.Errorf("secret payload = %v, want %q", access.Payload, fakePaymentAPIKey)
	}

	// 3. Storage: create the receipts bucket and upload a small PDF for the order.
	const orderID = "order-1001"
	const receiptObject = "receipts/" + orderID + ".pdf"
	bucket := storageClient.Bucket("acme-receipts")
	if err := bucket.Create(ctx, project, nil); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	pdf := minimalPDF("Order " + orderID)
	w := bucket.Object(receiptObject).NewWriter(ctx)
	w.ContentType = "application/pdf"
	if _, err := w.Write(pdf); err != nil {
		t.Fatalf("write receipt: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close receipt writer: %v", err)
	}

	// 4. KMS: create the key ring and the symmetric card-token key.
	ring, err := kmsClient.CreateKeyRing(ctx, &kmspb.CreateKeyRingRequest{
		Parent:    kmsParent(kmsClient),
		KeyRingId: "acme-keys",
	})
	if err != nil {
		t.Fatalf("create key ring: %v", err)
	}
	key, err := kmsClient.CreateCryptoKey(ctx, &kmspb.CreateCryptoKeyRequest{
		Parent:      ring.Name,
		CryptoKeyId: "acme-card-token",
		CryptoKey:   &kmspb.CryptoKey{Purpose: kmspb.CryptoKey_ENCRYPT_DECRYPT},
	})
	if err != nil {
		t.Fatalf("create crypto key: %v", err)
	}

	// 5. Pub/Sub: create the orders topic and the pull subscription, then publish
	// one order-created message whose payload carries the order id.
	topic, err := pubsubClient.CreateTopic(ctx, "orders")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	sub, err := pubsubClient.CreateSubscription(ctx, "order-created-sub", pubsub.SubscriptionConfig{
		Topic:       topic,
		AckDeadline: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("create subscription: %v", err)
	}
	const cardToken = "tok_fake_4242424242424242"
	const amount = 1299
	const currency = "USD"

	publishResult := topic.Publish(ctx, &pubsub.Message{Data: []byte(orderID)})
	if _, err := publishResult.Get(ctx); err != nil {
		t.Fatalf("publish: %v", err)
	}

	// 6. Worker: receive the message, ack it, encrypt the card token with the KMS
	// key, and write the Firestore order document.
	var (
		workerMu  sync.Mutex
		workerErr error
	)
	setWorkerErr := func(err error) {
		workerMu.Lock()
		workerErr = err
		workerMu.Unlock()
	}

	recvCtx, recvCancel := context.WithTimeout(ctx, 10*time.Second)
	defer recvCancel()

	err = sub.Receive(recvCtx, func(_ context.Context, m *pubsub.Message) {
		defer recvCancel()
		if got := string(m.Data); got != orderID {
			setWorkerErr(fmt.Errorf("worker: message payload = %q, want %q", got, orderID))
			return
		}
		m.Ack()

		encryptResp, err := kmsClient.Encrypt(ctx, &kmspb.EncryptRequest{
			Name:      key.Name,
			Plaintext: []byte(cardToken),
		})
		if err != nil {
			setWorkerErr(fmt.Errorf("worker: kms encrypt: %w", err))
			return
		}

		_, err = firestoreClient.Collection("orders").Doc(orderID).Set(ctx, map[string]any{
			"orderId":  orderID,
			"amount":   amount,
			"currency": currency,
			"receiptRef": map[string]any{
				"bucket": "acme-receipts",
				"object": receiptObject,
			},
			"tokenCiphertext": base64.StdEncoding.EncodeToString(encryptResp.Ciphertext),
		})
		if err != nil {
			setWorkerErr(fmt.Errorf("worker: firestore set: %w", err))
		}
	})
	if err != nil && err != context.Canceled && err != context.DeadlineExceeded {
		t.Fatalf("receive: %v", err)
	}

	workerMu.Lock()
	err = workerErr
	workerMu.Unlock()
	if err != nil {
		t.Fatalf("worker failed: %v", err)
	}

	// 7a. Fetch the order document back.
	snap, err := firestoreClient.Collection("orders").Doc(orderID).Get(ctx)
	if err != nil {
		t.Fatalf("get order document: %v", err)
	}
	data := snap.Data()
	if data == nil {
		t.Fatal("order document has no data")
	}
	if data["orderId"] != orderID {
		t.Errorf("orderId = %v, want %q", data["orderId"], orderID)
	}
	if data["amount"] != int64(amount) {
		t.Errorf("amount = %v (%T), want int64(%d)", data["amount"], data["amount"], amount)
	}
	if data["currency"] != currency {
		t.Errorf("currency = %v, want %q", data["currency"], currency)
	}
	receiptRef, ok := data["receiptRef"].(map[string]any)
	if !ok {
		t.Fatalf("receiptRef type = %T (%v)", data["receiptRef"], data["receiptRef"])
	}
	if receiptRef["bucket"] != "acme-receipts" {
		t.Errorf("receiptRef.bucket = %v, want %q", receiptRef["bucket"], "acme-receipts")
	}
	if receiptRef["object"] != receiptObject {
		t.Errorf("receiptRef.object = %v, want %q", receiptRef["object"], receiptObject)
	}

	// 7b. Decrypting tokenCiphertext through KMS gives back the card token.
	ciphertextB64, ok := data["tokenCiphertext"].(string)
	if !ok {
		t.Fatalf("tokenCiphertext type = %T (%v)", data["tokenCiphertext"], data["tokenCiphertext"])
	}
	ciphertext, err := base64.StdEncoding.DecodeString(ciphertextB64)
	if err != nil {
		t.Fatalf("decode tokenCiphertext: %v", err)
	}
	decryptResp, err := kmsClient.Decrypt(ctx, &kmspb.DecryptRequest{
		Name:       key.Name,
		Ciphertext: ciphertext,
	})
	if err != nil {
		t.Fatalf("kms decrypt: %v", err)
	}
	if string(decryptResp.Plaintext) != cardToken {
		t.Errorf("decrypted card token = %q, want %q", decryptResp.Plaintext, cardToken)
	}

	// 7c. The Storage object carries the same content type and size, and its
	// reader returns the same bytes.
	attrs, err := bucket.Object(receiptObject).Attrs(ctx)
	if err != nil {
		t.Fatalf("receipt object attrs: %v", err)
	}
	if attrs.ContentType != "application/pdf" {
		t.Errorf("receipt content type = %q, want %q", attrs.ContentType, "application/pdf")
	}
	if attrs.Size != int64(len(pdf)) {
		t.Errorf("receipt size = %d, want %d", attrs.Size, len(pdf))
	}
	r, err := bucket.Object(receiptObject).NewReader(ctx)
	if err != nil {
		t.Fatalf("receipt object reader: %v", err)
	}
	defer r.Close()
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read receipt: %v", err)
	}
	if !bytes.Equal(got, pdf) {
		t.Errorf("receipt bytes differ: got %d bytes, want %d", len(got), len(pdf))
	}

	// 7d. After the ack, a short pull returns nothing.
	var pulled int
	shortCtx, shortCancel := context.WithTimeout(context.Background(), time.Second)
	defer shortCancel()
	_ = sub.Receive(shortCtx, func(_ context.Context, _ *pubsub.Message) {
		pulled++
	})
	if pulled != 0 {
		t.Errorf("short pull received %d messages after ack, want 0", pulled)
	}
}
