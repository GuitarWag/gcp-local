package gcplocaltest

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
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

// jwksPublicKey fetches the JWKS the emulator publishes and returns the
// public key for the requested kid, decoded from the n/e base64url fields.
func jwksPublicKey(t *testing.T, em *testutil.Emulator, kid string) *rsa.PublicKey {
	t.Helper()
	resp, err := http.Get(em.URL("/computeMetadata/v1/jwks"))
	if err != nil {
		t.Fatalf("get JWKS: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("JWKS status = %d, want 200", resp.StatusCode)
	}
	var jwks struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&jwks); err != nil {
		t.Fatalf("JWKS not JSON: %v", err)
	}
	for _, k := range jwks.Keys {
		if k.Kty != "RSA" || k.Kid != kid {
			continue
		}
		nBytes, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			t.Fatalf("JWKS modulus not base64url: %v", err)
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil {
			t.Fatalf("JWKS exponent not base64url: %v", err)
		}
		e := int(new(big.Int).SetBytes(eBytes).Int64())
		return &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: e}
	}
	t.Fatalf("JWKS has no RSA key for kid %q", kid)
	return nil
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

	pub := jwksPublicKey(t, em, resp.KeyId)
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("signature segment not RawURL-encoded: %v", err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sigBytes); err != nil {
		t.Errorf("signedJwt does not verify against published JWKS key: %v", err)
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

	pub := jwksPublicKey(t, em, resp.KeyId)
	digest := sha256.Sum256(payloadBytes)
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], resp.SignedBlob); err != nil {
		t.Errorf("signedBlob does not verify against published JWKS key: %v", err)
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

func rawSignRequest(t *testing.T, em *testutil.Emulator, action string, method string, body string) (int, []byte) {
	t.Helper()
	url := "http://" + em.Host + "/v1/projects/-/serviceAccounts/test@local-project.iam.gserviceaccount.com:" + action
	var req *http.Request
	var err error
	if method == http.MethodPost {
		req, err = http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	} else {
		req, err = http.NewRequest(method, url, nil)
	}
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, action, err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, respBody
}

func assertRawErrorBody(t *testing.T, code int, respBody []byte, wantCode int, wantStatus string, wantMessage string) {
	t.Helper()
	if code != wantCode {
		t.Fatalf("status = %d, want %d (body %s)", code, wantCode, respBody)
	}
	var parsed struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		t.Fatalf("body not JSON: %v (%s)", err, respBody)
	}
	if parsed.Error.Status != wantStatus {
		t.Errorf("error.status = %q, want %q", parsed.Error.Status, wantStatus)
	}
	if len(wantMessage) > 0 && parsed.Error.Message != wantMessage {
		t.Errorf("error.message = %q, want %q", parsed.Error.Message, wantMessage)
	}
}

func TestSignJwtSignBlobRawHTTPErrorCases(t *testing.T) {
	em := testutil.Start(t)

	t.Run("malformed JSON body signJwt", func(t *testing.T) {
		code, body := rawSignRequest(t, em, "signJwt", http.MethodPost, "{not json")
		assertRawErrorBody(t, code, body, 400, "INVALID_ARGUMENT", "invalid json")
	})
	t.Run("malformed JSON body signBlob", func(t *testing.T) {
		code, body := rawSignRequest(t, em, "signBlob", http.MethodPost, "{not json")
		assertRawErrorBody(t, code, body, 400, "INVALID_ARGUMENT", "invalid json")
	})
	t.Run("signJwt payload not JSON", func(t *testing.T) {
		code, body := rawSignRequest(t, em, "signJwt", http.MethodPost, `{"payload":"not json"}`)
		assertRawErrorBody(t, code, body, 400, "INVALID_ARGUMENT", "payload must be valid JSON")
	})
	t.Run("signJwt payload null", func(t *testing.T) {
		code, body := rawSignRequest(t, em, "signJwt", http.MethodPost, `{"payload":"null"}`)
		assertRawErrorBody(t, code, body, 400, "INVALID_ARGUMENT", "payload must be a JSON object")
	})
	t.Run("signJwt exp null", func(t *testing.T) {
		code, body := rawSignRequest(t, em, "signJwt", http.MethodPost, `{"payload":"{\"exp\":null}"}`)
		assertRawErrorBody(t, code, body, 400, "INVALID_ARGUMENT", "exp must be an integer timestamp")
	})
	t.Run("signJwt exp string", func(t *testing.T) {
		code, body := rawSignRequest(t, em, "signJwt", http.MethodPost, `{"payload":"{\"exp\":\"soon\"}"}`)
		assertRawErrorBody(t, code, body, 400, "INVALID_ARGUMENT", "exp must be an integer timestamp")
	})
	t.Run("signJwt exp float", func(t *testing.T) {
		code, body := rawSignRequest(t, em, "signJwt", http.MethodPost, `{"payload":"{\"exp\":1.5}"}`)
		assertRawErrorBody(t, code, body, 400, "INVALID_ARGUMENT", "exp must be an integer timestamp")
	})
	t.Run("signJwt GET", func(t *testing.T) {
		code, body := rawSignRequest(t, em, "signJwt", http.MethodGet, "")
		assertRawErrorBody(t, code, body, 405, "METHOD_NOT_ALLOWED", "method not allowed")
	})
	t.Run("signBlob GET", func(t *testing.T) {
		code, body := rawSignRequest(t, em, "signBlob", http.MethodGet, "")
		assertRawErrorBody(t, code, body, 405, "METHOD_NOT_ALLOWED", "method not allowed")
	})
}
