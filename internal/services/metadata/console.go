package metadata

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
)

const (
	jsonKeyEmail = "email"
	jsonKeyKid   = "kid"
	jsonKeyAlg   = "alg"
	algRS256     = "RS256"
)

// ConsoleStatus gathers the values the dashboard metadata page shows.
func (s *Service) ConsoleStatus() map[string]any {
	return map[string]any{
		"project":          s.project,
		"numericProjectId": "1234567890",
		jsonKeyEmail:       s.email,
		"aliases":          []string{"default"},
		"scopes":           s.scopes,
		jsonKeyKid:         keyID,
	}
}

// ConsoleAccessToken mirrors the service-account token endpoint.
func (s *Service) ConsoleAccessToken() map[string]any {
	tok, ttl := s.SignAccessToken()
	return map[string]any{
		"accessToken": tok,
		"expiresIn":   ttl,
		"tokenType":   "Bearer",
	}
}

// ConsoleJWKS returns the same key set writeJWKS publishes, so the
// page and the wire surface cannot diverge.
func (s *Service) ConsoleJWKS() map[string]any {
	pub := s.privateKey.PublicKey
	return map[string]any{
		"keys": []map[string]string{{
			"kty":      "RSA",
			"use":      "sig",
			jsonKeyAlg: algRS256,
			jsonKeyKid: keyID,
			"n":        b64url(pub.N.Bytes()),
			"e":        b64url(big.NewInt(int64(pub.E)).Bytes()),
		}},
	}
}

// ConsoleIDToken returns a signed ID token with its decoded claims.
// Audience emptiness is the console handler's concern, not this one.
func (s *Service) ConsoleIDToken(audience, sub, email string) (string, map[string]any, error) {
	token, err := s.SignIDToken(audience, sub, email)
	if err != nil {
		return "", nil, err
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", nil, fmt.Errorf("malformed jwt: %d parts", len(parts))
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", nil, fmt.Errorf("decode jwt payload: %w", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", nil, fmt.Errorf("decode jwt claims: %w", err)
	}
	return token, claims, nil
}
