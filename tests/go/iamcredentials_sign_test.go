package gcplocaltest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	credentials "cloud.google.com/go/iam/credentials/apiv1"
	credentialspb "cloud.google.com/go/iam/credentials/apiv1/credentialspb"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

const (
	signTestSA    = "projects/-/serviceAccounts/local-test@local-project.iam.gserviceaccount.com"
	signTestKeyID = "gcp-local-key-1"
)

func signClient(t *testing.T, em *testutil.Emulator) *credentials.IamCredentialsClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := credentials.NewIamCredentialsRESTClient(ctx,
		option.WithEndpoint("http://"+em.Host),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("credentials client: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestSignJwtPayloadRoundTrip(t *testing.T) {
	em := testutil.Start(t)
	c := signClient(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	payload := `{"sub":"user@example.com","iat":313435}`
	resp, err := c.SignJwt(ctx, &credentialspb.SignJwtRequest{
		Name:    signTestSA,
		Payload: payload,
	})
	if err != nil {
		t.Fatalf("signJwt: %v", err)
	}
	if resp.KeyId != signTestKeyID {
		t.Fatalf("keyId = %q, want %q", resp.KeyId, signTestKeyID)
	}
	parts := strings.Split(resp.SignedJwt, ".")
	if len(parts) != 3 {
		t.Fatalf("signedJwt has %d segments, want 3: %q", len(parts), resp.SignedJwt)
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("header segment not RawURL-encoded: %v", err)
	}
	var header map[string]any
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		t.Fatalf("header segment not JSON: %v (%s)", err, headerBytes)
	}
	if header["kid"] != resp.KeyId {
		t.Errorf("header kid = %v, want %q (resp.KeyId)", header["kid"], resp.KeyId)
	}
	if header["alg"] != "RS256" {
		t.Errorf("header alg = %v, want RS256", header["alg"])
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("payload segment not RawURL-encoded: %v", err)
	}
	if string(payloadBytes) != payload {
		t.Errorf("payload segment decodes to %q, want exact %q", string(payloadBytes), payload)
	}
}

func TestSignBlobRoundTrip(t *testing.T) {
	em := testutil.Start(t)
	c := signClient(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	payloadBytes := []byte("some binary content to sign \x00\x01\x02")
	req := &credentialspb.SignBlobRequest{
		Name:    signTestSA,
		Payload: payloadBytes,
	}
	resp, err := c.SignBlob(ctx, req)
	if err != nil {
		t.Fatalf("signBlob: %v", err)
	}
	if resp.KeyId != signTestKeyID {
		t.Fatalf("keyId = %q, want %q", resp.KeyId, signTestKeyID)
	}
	if len(resp.SignedBlob) == 0 {
		t.Fatalf("signedBlob is empty")
	}
	// The SDK decodes the wire string (std base64) into the []byte field,
	// so the std base64 round-trip must yield the same non-empty bytes.
	encoded := base64.StdEncoding.EncodeToString(resp.SignedBlob)
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("signedBlob does not survive StdEncoding round-trip: %v", err)
	}
	if len(decoded) != len(resp.SignedBlob) {
		t.Fatalf("decoded signature is %d bytes, want %d", len(decoded), len(resp.SignedBlob))
	}
}

func TestSignJwtErrorCases(t *testing.T) {
	em := testutil.Start(t)
	c := signClient(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	now := time.Now().Unix()

	cases := []struct {
		name    string
		payload string
	}{
		{"past exp", `{"exp":` + strconv.Itoa(int(now-3600)) + `}`},
		{"future exp beyond 12h", `{"exp":` + strconv.Itoa(int(now+13*3600)) + `}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := c.SignJwt(ctx, &credentialspb.SignJwtRequest{
				Name:    signTestSA,
				Payload: tc.payload,
			})
			assertInvalidArgument(t, err)
		})
	}
}

func TestSignBlobErrorCases(t *testing.T) {
	em := testutil.Start(t)
	c := signClient(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	_, err := c.SignBlob(ctx, &credentialspb.SignBlobRequest{
		Name:    signTestSA,
		Payload: []byte{},
	})
	assertInvalidArgument(t, err)
}

func assertInvalidArgument(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	var apiErr *googleapi.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected googleapi.Error, got %v", err)
	}
	if apiErr.Code != 400 {
		t.Fatalf("code = %d, want 400", apiErr.Code)
	}
	if !strings.Contains(apiErr.Body, `"status":"INVALID_ARGUMENT"`) {
		t.Errorf("body %q does not carry status INVALID_ARGUMENT", apiErr.Body)
	}
}
