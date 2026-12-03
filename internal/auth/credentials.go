package auth

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
)

type fakeServiceAccount struct {
	Type                    string `json:"type"`
	ProjectID               string `json:"project_id"`
	PrivateKeyID            string `json:"private_key_id"`
	PrivateKey              string `json:"private_key"`
	ClientEmail             string `json:"client_email"`
	ClientID                string `json:"client_id"`
	AuthURI                 string `json:"auth_uri"`
	TokenURI                string `json:"token_uri"`
	AuthProviderX509CertURL string `json:"auth_provider_x509_cert_url"`
	ClientX509CertURL       string `json:"client_x509_cert_url"`
}

// FakeCredsPathOrFallback returns FakeCredsPath, or the fallback
// path used when the home directory cannot be resolved. The CLI
// and the console both print this path.
func FakeCredsPathOrFallback() string {
	path, err := FakeCredsPath()
	if err != nil {
		return "/tmp/gcp-local-creds.json"
	}
	return path
}

// FakeCredsPath returns the path WriteFakeCreds writes the fake
// service-account JSON to (~/.gcp-local/fake-creds.json). It fails when
// the user home directory cannot be resolved.
func FakeCredsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gcp-local", "fake-creds.json"), nil
}

// WriteFakeCreds writes a fake service-account JSON to ~/.gcp-local/fake-creds.json.
// The private key is reused from an existing file when it parses as an RSA key;
// otherwise a fresh RSA-2048 key is generated. tokenURI is recorded verbatim.
func WriteFakeCreds(project, tokenURI string) (string, error) {
	path, err := FakeCredsPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	privateKey, err := resolvePrivateKey(path)
	if err != nil {
		return "", err
	}
	sa := fakeServiceAccount{
		Type:                    "service_account",
		ProjectID:               project,
		PrivateKeyID:            "gcp-local-fake-key",
		PrivateKey:              privateKey,
		ClientEmail:             fmt.Sprintf("gcp-local@%s.iam.gserviceaccount.com", project),
		ClientID:                "000000000000000000000",
		AuthURI:                 "https://accounts.google.com/o/oauth2/auth",
		TokenURI:                tokenURI,
		AuthProviderX509CertURL: "https://www.googleapis.com/oauth2/v1/certs",
		ClientX509CertURL:       "https://www.googleapis.com/robot/v1/metadata/x509/gcp-local",
	}
	data, err := json.MarshalIndent(sa, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return "", err
	}
	return path, nil
}

func resolvePrivateKey(path string) (string, error) {
	if data, err := os.ReadFile(path); err == nil {
		var existing fakeServiceAccount
		if json.Unmarshal(data, &existing) == nil && isParseableRSAPrivateKey(existing.PrivateKey) {
			return existing.PrivateKey, nil
		}
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), nil
}

func isParseableRSAPrivateKey(key string) bool {
	block, _ := pem.Decode([]byte(key))
	if block == nil {
		return false
	}
	if _, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		return true
	}
	_, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	return err == nil
}
