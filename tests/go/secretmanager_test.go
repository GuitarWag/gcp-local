package gcplocaltest

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

func TestSecretManagerCRUDAndAccess(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v1/projects/" + project

	// create
	resp, body := doJSON(t, http.MethodPost, base+"/secrets?secretId=api-key", map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}

	// add version
	payload := base64.StdEncoding.EncodeToString([]byte("super-secret"))
	resp, body = doJSON(t, http.MethodPost, base+"/secrets/api-key:addVersion", map[string]any{
		"payload": map[string]any{"data": payload},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("addVersion: %d %s", resp.StatusCode, body)
	}

	// access latest
	resp, body = doJSON(t, http.MethodGet, base+"/secrets/api-key/versions/latest:access", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("access: %d %s", resp.StatusCode, body)
	}
	var ar struct {
		Payload struct {
			Data string `json:"data"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(body, &ar); err != nil {
		t.Fatalf("decode: %v", err)
	}
	decoded, _ := base64.StdEncoding.DecodeString(ar.Payload.Data)
	if string(decoded) != "super-secret" {
		t.Errorf("payload = %q", string(decoded))
	}

	// list
	resp, body = doJSON(t, http.MethodGet, base+"/secrets", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}

	// delete
	resp, body = doJSON(t, http.MethodDelete, base+"/secrets/api-key", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
}

func TestSecretManagerErrorBodyStatus(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v1/projects/" + project

	var errBody struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}

	resp, body := doJSON(t, http.MethodGet, base+"/secrets/does-not-exist", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("get missing secret: %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if errBody.Error.Code != http.StatusNotFound {
		t.Errorf("error.code = %d, want %d", errBody.Error.Code, http.StatusNotFound)
	}
	if errBody.Error.Message == "" {
		t.Error("error.message is empty")
	}
	if errBody.Error.Status != "NOT_FOUND" {
		t.Errorf("error.status = %q, want NOT_FOUND", errBody.Error.Status)
	}

	resp, body = doJSON(t, http.MethodPost, base+"/secrets?secretId=dup", map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create dup setup: %d %s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodPost, base+"/secrets?secretId=dup", map[string]any{})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("create duplicate: %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if errBody.Error.Code != http.StatusConflict {
		t.Errorf("error.code = %d, want %d", errBody.Error.Code, http.StatusConflict)
	}
	if errBody.Error.Message == "" {
		t.Error("error.message is empty")
	}
	if errBody.Error.Status != "ALREADY_EXISTS" {
		t.Errorf("error.status = %q, want ALREADY_EXISTS", errBody.Error.Status)
	}
}
