package gcplocaltest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

func TestFakeCreds(t *testing.T) {
	tmp := t.TempDir()
	em := testutil.StartArgsEnv(t, []string{"HOME=" + tmp})

	credsPath := filepath.Join(tmp, ".gcp-local", "fake-creds.json")
	data, err := os.ReadFile(credsPath)
	if err != nil {
		t.Fatalf("read creds: %v", err)
	}
	var creds map[string]any
	if err := json.Unmarshal(data, &creds); err != nil {
		t.Fatalf("unmarshal creds: %v", err)
	}

	if creds["type"] != "service_account" {
		t.Errorf("type = %v, want service_account", creds["type"])
	}
	if creds["project_id"] != project {
		t.Errorf("project_id = %v, want %s", creds["project_id"], project)
	}
	wantTokenURI := fmt.Sprintf("http://localhost:%d/token", em.Port)
	if creds["token_uri"] != wantTokenURI {
		t.Errorf("token_uri = %v, want %s", creds["token_uri"], wantTokenURI)
	}
	clientEmail, _ := creds["client_email"].(string)
	if clientEmail == "" || !strings.Contains(clientEmail, project) {
		t.Errorf("client_email = %v, want substring %s", clientEmail, project)
	}

	privateKey, _ := creds["private_key"].(string)
	block, _ := pem.Decode([]byte(privateKey))
	if block == nil {
		t.Fatalf("private_key is not PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatalf("parse PKCS8 private key: %v", err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		t.Fatalf("parsed private key is %T, want *rsa.PrivateKey", parsed)
	}

	header, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT"})
	now := time.Now()
	claims, _ := json.Marshal(map[string]any{
		"iss":   clientEmail,
		"aud":   wantTokenURI,
		"scope": "https://www.googleapis.com/auth/cloud-platform",
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	})
	jwtHeader := base64.RawURLEncoding.EncodeToString(header)
	jwtClaims := base64.RawURLEncoding.EncodeToString(claims)
	signingInput := jwtHeader + "." + jwtClaims
	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	jwt := signingInput + "." + base64.RawURLEncoding.EncodeToString(signature)

	form := url.Values{}
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
	form.Set("assertion", jwt)
	req, err := http.NewRequest(http.MethodPost, wantTokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post /token: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("token endpoint status = %d, want 200", resp.StatusCode)
	}
	var token struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&token); err != nil {
		t.Fatalf("decode token: %v", err)
	}
	if token.AccessToken == "" {
		t.Errorf("access_token is empty")
	}
	if token.TokenType != "Bearer" {
		t.Errorf("token_type = %q, want Bearer", token.TokenType)
	}
	if token.ExpiresIn <= 0 {
		t.Errorf("expires_in = %d, want > 0", token.ExpiresIn)
	}

	wrongGrant := url.Values{}
	wrongGrant.Set("grant_type", "authorization_code")
	wrongGrant.Set("assertion", jwt)
	negResp, err := http.Post(wantTokenURI, "application/x-www-form-urlencoded", strings.NewReader(wrongGrant.Encode()))
	if err != nil {
		t.Fatalf("post wrong grant: %v", err)
	}
	defer negResp.Body.Close()
	if negResp.StatusCode != http.StatusBadRequest {
		t.Errorf("wrong grant status = %d, want 400", negResp.StatusCode)
	}
	var wrongGrantBody map[string]string
	if err := json.NewDecoder(negResp.Body).Decode(&wrongGrantBody); err != nil {
		t.Fatalf("decode wrong grant body: %v", err)
	}
	if wrongGrantBody["error"] != "unsupported_grant_type" {
		t.Errorf("wrong grant error = %q, want unsupported_grant_type", wrongGrantBody["error"])
	}

	missingAssertion := url.Values{}
	missingAssertion.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
	negResp2, err := http.Post(wantTokenURI, "application/x-www-form-urlencoded", strings.NewReader(missingAssertion.Encode()))
	if err != nil {
		t.Fatalf("post missing assertion: %v", err)
	}
	defer negResp2.Body.Close()
	if negResp2.StatusCode != http.StatusBadRequest {
		t.Errorf("missing assertion status = %d, want 400", negResp2.StatusCode)
	}
	var missingBody map[string]string
	if err := json.NewDecoder(negResp2.Body).Decode(&missingBody); err != nil {
		t.Fatalf("decode missing assertion body: %v", err)
	}
	if missingBody["error"] != "invalid_request" {
		t.Errorf("missing assertion error = %q, want invalid_request", missingBody["error"])
	}
}
