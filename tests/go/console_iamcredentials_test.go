package gcplocaltest

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

const consoleIAMCredentialsEmail = "console-sa@local-project.iam.gserviceaccount.com"

func rawPost(t *testing.T, url string, body []byte) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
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

func TestConsoleIAMCredentialsAPI(t *testing.T) {
	em := testutil.Start(t)
	api := em.URL("/console/api/iamcredentials")

	// Access token: 200 with a non-empty token and a google-datetime
	// expireTime.
	resp, body := doJSON(t, http.MethodPost, api+"/access-token", map[string]any{
		"email": consoleIAMCredentialsEmail,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("access-token status = %d body=%s", resp.StatusCode, body)
	}
	var access struct {
		AccessToken string `json:"accessToken"`
		ExpireTime  string `json:"expireTime"`
	}
	if err := json.Unmarshal(body, &access); err != nil {
		t.Fatalf("decode access-token body: %v body=%s", err, body)
	}
	if access.AccessToken == "" {
		t.Errorf("accessToken empty: %s", body)
	}
	if access.ExpireTime == "" {
		t.Errorf("expireTime empty: %s", body)
	} else if _, err := time.Parse(time.RFC3339, access.ExpireTime); err != nil {
		t.Errorf("expireTime %q is not a google-datetime string: %v", access.ExpireTime, err)
	}

	// ID token: 200; the returned token decodes with the embedded claims
	// agreeing on iss/aud/sub.
	resp, body = doJSON(t, http.MethodPost, api+"/id-token", map[string]any{
		"email":        consoleIAMCredentialsEmail,
		"audience":     "https://target/",
		"includeEmail": true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("id-token status = %d body=%s", resp.StatusCode, body)
	}
	var idToken struct {
		Token  string         `json:"token"`
		Claims map[string]any `json:"claims"`
	}
	if err := json.Unmarshal(body, &idToken); err != nil {
		t.Fatalf("decode id-token body: %v body=%s", err, body)
	}
	if idToken.Token == "" {
		t.Fatalf("token empty: %s", body)
	}
	claims := decodeJWTClaims(t, idToken.Token)
	if claims["aud"] != "https://target/" {
		t.Errorf("claims aud = %v, want https://target/", claims["aud"])
	}
	if claims["sub"] != consoleIAMCredentialsEmail {
		t.Errorf("claims sub = %v, want %s", claims["sub"], consoleIAMCredentialsEmail)
	}
	if claims["iss"] != "gcp-local" {
		t.Errorf("claims iss = %v, want gcp-local", claims["iss"])
	}
	if idToken.Claims == nil {
		t.Fatalf("embedded claims missing: %s", body)
	}
	for _, field := range []string{"iss", "aud", "sub"} {
		if idToken.Claims[field] != claims[field] {
			t.Errorf("embedded claims %s = %v, want %v", field, idToken.Claims[field], claims[field])
		}
	}

	// The page renders the status card chrome and the two action forms.
	page, err := http.Get(em.URL("/console/iamcredentials"))
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", page.StatusCode)
	}
	if ct := page.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("page content-type = %q", ct)
	}
	html := string(pageBody)
	for _, chrome := range []string{
		"/v1/projects/-/serviceAccounts/*:generateAccessToken",
		"/v1/projects/-/serviceAccounts/*:generateIdToken",
		"RS256",
		"static",
		"access-form",
		"id-form",
	} {
		if !strings.Contains(html, chrome) {
			t.Errorf("page missing chrome %q", chrome)
		}
	}

	// Error surfaces. Empty email on both endpoints -> 400.
	resp, body = doJSON(t, http.MethodPost, api+"/access-token", map[string]any{"email": ""})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("access-token empty email status = %d want 400 body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "email required") {
		t.Errorf("access-token empty email body does not name the missing email: %s", body)
	}
	resp, body = doJSON(t, http.MethodPost, api+"/id-token", map[string]any{
		"email":    "",
		"audience": "https://target/",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("id-token empty email status = %d want 400 body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "email required") {
		t.Errorf("id-token empty email body does not name the missing email: %s", body)
	}
	// Missing audience on the id-token endpoint -> 400.
	resp, body = doJSON(t, http.MethodPost, api+"/id-token", map[string]any{
		"email":    consoleIAMCredentialsEmail,
		"audience": "",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("id-token empty audience status = %d want 400 body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "audience required") {
		t.Errorf("id-token empty audience body does not name the missing audience: %s", body)
	}
	// Malformed JSON body on both endpoints -> 400.
	for _, path := range []string{"access-token", "id-token"} {
		func() {
			resp, body := rawPost(t, api+"/"+path, []byte("{not json"))
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("%s malformed body status = %d want 400 body=%s", path, resp.StatusCode, body)
			}
			if !strings.Contains(string(body), "invalid json") {
				t.Errorf("%s malformed body response does not say invalid json: %s", path, body)
			}
		}()
	}
	// GET on both endpoints -> 405.
	for _, path := range []string{"access-token", "id-token"} {
		resp, body := doJSON(t, http.MethodGet, api+"/"+path, nil)
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s GET status = %d want 405 body=%s", path, resp.StatusCode, body)
		}
		if !strings.Contains(string(body), "POST required") {
			t.Errorf("%s GET body does not say POST required: %s", path, body)
		}
	}
	// Unknown sub-path -> 404 with a GCP-style JSON error body.
	resp, _ = http.Get(api + "/nope")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown sub-path status = %d want 404", resp.StatusCode)
	}
	nopeBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(nopeBody), "\"error\"") {
		t.Errorf("unknown sub-path body does not contain an error object: %s", nopeBody)
	}
	if !strings.Contains(string(nopeBody), "\"code\":404") {
		t.Errorf("unknown sub-path body does not contain code 404: %s", nopeBody)
	}
}
