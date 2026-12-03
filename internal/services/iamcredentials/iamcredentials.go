// Package iamcredentials emulates the iamcredentials.googleapis.com
// surface SDKs hit when impersonating a service account. Only the
// token endpoints exist; everything else returns 404.
package iamcredentials

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/GuitarWag/gcp-local/internal/config"
	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/services/iamadmin"
	"github.com/GuitarWag/gcp-local/internal/services/metadata"
	"github.com/GuitarWag/gcp-local/internal/state"
)

const (
	statusInvalidArgument  = "INVALID_ARGUMENT"
	statusMethodNotAllowed = "METHOD_NOT_ALLOWED"
	statusInternal         = "INTERNAL"
	statusNotFound         = "NOT_FOUND"
)

type Service struct {
	store state.Store
	meta  *metadata.Service
}

func New(store state.Store, _ *config.Config, meta *metadata.Service) (*Service, error) {
	return &Service{store: store, meta: meta}, nil
}

func (s *Service) Name() string              { return "iamcredentials" }
func (s *Service) Register(_ *http.ServeMux) {}

// HandleV1 matches /v1/projects/-/serviceAccounts/{email}:{method}. The
// project segment is normally "-" (the wildcard real GCP uses) but we
// accept anything to stay compatible with non-standard callers.
func (s *Service) HandleV1(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) != 4 || parts[2] != "serviceAccounts" {
		return false
	}
	email, action := splitAction(parts[3])
	if email == "" || action == "" {
		return false
	}
	switch action {
	case "generateAccessToken":
		s.generateAccessToken(w, r, parts[1], email)
	case "generateIdToken":
		s.generateIDToken(w, r, parts[1], email)
	case "signBlob":
		if !s.requirePost(w, r) {
			return true
		}
		s.signBlob(w, r, parts[1], email)
	case "signJwt":
		if !s.requirePost(w, r) {
			return true
		}
		s.signJwt(w, r, parts[1], email)
	default:
		return false
	}
	return true
}

// requirePost writes 405 METHOD_NOT_ALLOWED for non-POST requests and
// reports whether the request is POST. signBlob and signJwt gate on it
// here so the 405 carries the status-carrying error body.
func (s *Service) requirePost(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodPost {
		return true
	}
	writeErrStatus(w, http.StatusMethodNotAllowed, statusMethodNotAllowed, "method not allowed")
	return false
}

// disabledAccount reports whether the account named by email exists in the
// store and is marked disabled. Unknown accounts and store errors report
// not disabled: the impersonation endpoints stay permissive.
func (s *Service) disabledAccount(project, email string) bool {
	direct := fmt.Sprintf("projects/%s/serviceAccounts/%s", project, email)
	data, err := s.store.Get(iamadmin.NamespaceAccounts, direct)
	if err == nil {
		return disabledRecord(data)
	}
	if !errors.Is(err, state.ErrNotFound) {
		return false
	}
	all, err := s.store.List(iamadmin.NamespaceAccounts, "")
	if err != nil {
		return false
	}
	for k, v := range all {
		if strings.HasSuffix(k, "/serviceAccounts/"+email) {
			return disabledRecord(v)
		}
	}
	return false
}

func disabledRecord(data []byte) bool {
	var rec struct {
		Disabled bool `json:"disabled"`
	}
	if json.Unmarshal(data, &rec) != nil {
		return false
	}
	return rec.Disabled
}

func (s *Service) writeDisabled(w http.ResponseWriter) {
	writeErrStatus(w, http.StatusNotFound, statusNotFound, "Account disabled")
}

type accessTokenResp struct {
	AccessToken string `json:"accessToken"`
	ExpireTime  string `json:"expireTime"`
}

func (s *Service) generateAccessToken(w http.ResponseWriter, r *http.Request, project, email string) {
	if r.Method != http.MethodPost {
		writeErrStatus(w, http.StatusMethodNotAllowed, statusMethodNotAllowed, "method not allowed")
		return
	}
	if s.disabledAccount(project, email) {
		s.writeDisabled(w)
		return
	}
	// Body fields (scope, lifetime, delegates) are accepted and ignored;
	// the emulator's tokens are static.
	tok, ttl := s.meta.SignAccessToken()
	expire := time.Now().Add(time.Duration(ttl) * time.Second).UTC().Format(time.RFC3339)
	httpresp.JSON(w, http.StatusOK, accessTokenResp{AccessToken: tok, ExpireTime: expire})
}

type idTokenReq struct {
	Audience     string   `json:"audience"`
	Delegates    []string `json:"delegates"`
	IncludeEmail bool     `json:"includeEmail"`
}

type idTokenResp struct {
	Token string `json:"token"`
}

func (s *Service) generateIDToken(w http.ResponseWriter, r *http.Request, project, email string) {
	if r.Method != http.MethodPost {
		writeErrStatus(w, http.StatusMethodNotAllowed, statusMethodNotAllowed, "method not allowed")
		return
	}
	var body idTokenReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.Audience == "" {
		writeErr(w, http.StatusBadRequest, "audience required")
		return
	}
	if s.disabledAccount(project, email) {
		s.writeDisabled(w)
		return
	}
	signEmail := ""
	if body.IncludeEmail {
		signEmail = email
	}
	jwt, err := s.meta.SignIDToken(body.Audience, email, signEmail)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpresp.JSON(w, http.StatusOK, idTokenResp{Token: jwt})
}

// signRequest is the shared request body for signBlob and signJwt.
type signRequest struct {
	Payload   string   `json:"payload"`
	Delegates []string `json:"delegates"`
}

type signJwtResp struct {
	KeyID     string `json:"keyId"`
	SignedJwt string `json:"signedJwt"`
}

type signBlobResp struct {
	KeyID      string `json:"keyId"`
	SignedBlob string `json:"signedBlob"`
}

// expViolation returns the validation message for a raw exp claim, or ""
// when it is valid. A non-number or non-integer value is invalid.
func expViolation(raw any, now int64) string {
	num, ok := raw.(json.Number)
	if !ok {
		return "exp must be an integer timestamp"
	}
	exp, err := strconv.ParseInt(num.String(), 10, 64)
	if err != nil {
		return "exp must be an integer timestamp"
	}
	if exp < now {
		return "exp must not be in the past"
	}
	if exp > now+12*3600 {
		return "exp must be within 12 hours"
	}
	return ""
}

func (s *Service) signJwt(w http.ResponseWriter, r *http.Request, project, email string) {
	var body signRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, "invalid json")
		return
	}
	if body.Payload == "" {
		writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, "payload is required")
		return
	}
	if !json.Valid([]byte(body.Payload)) {
		writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, "payload must be valid JSON")
		return
	}
	// UseNumber keeps exp as its literal form, so a float or string
	// cannot pass the integer-timestamp check below.
	var claims map[string]any
	dec := json.NewDecoder(strings.NewReader(body.Payload))
	dec.UseNumber()
	if err := dec.Decode(&claims); err != nil {
		writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, "payload must be a JSON object")
		return
	}
	if claims == nil {
		writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, "payload must be a JSON object")
		return
	}
	if rawExp, ok := claims["exp"]; ok {
		if msg := expViolation(rawExp, time.Now().Unix()); msg != "" {
			writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, msg)
			return
		}
	}
	if s.disabledAccount(project, email) {
		s.writeDisabled(w)
		return
	}
	jwt, err := s.meta.SignJWTPayload(body.Payload)
	if err != nil {
		writeErrStatus(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	httpresp.JSON(w, http.StatusOK, signJwtResp{KeyID: s.meta.KeyID(), SignedJwt: jwt})
}

func (s *Service) signBlob(w http.ResponseWriter, r *http.Request, project, email string) {
	var body signRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, "invalid json")
		return
	}
	if body.Payload == "" {
		writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, "payload is required")
		return
	}
	blob, err := base64.StdEncoding.DecodeString(body.Payload)
	if err != nil {
		writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, "payload must be valid base64")
		return
	}
	if s.disabledAccount(project, email) {
		s.writeDisabled(w)
		return
	}
	signed, err := s.meta.SignBlob(blob)
	if err != nil {
		writeErrStatus(w, http.StatusInternalServerError, statusInternal, err.Error())
		return
	}
	httpresp.JSON(w, http.StatusOK, signBlobResp{KeyID: s.meta.KeyID(), SignedBlob: signed})
}

func splitAction(s string) (string, string) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return s, ""
	}
	return s[:i], s[i+1:]
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	httpresp.JSON(w, code, map[string]any{
		"error": map[string]any{"code": code, "message": msg},
	})
}

func writeErrStatus(w http.ResponseWriter, code int, status, msg string) {
	httpresp.JSON(w, code, map[string]any{
		"error": map[string]any{"code": code, "message": msg, "status": status},
	})
}

// consoleError carries the HTTP status the console handler maps into a
// GCP-style error body via errors.As on interface{ StatusCode() int }.
type consoleError struct {
	status int
	msg    string
}

func (e *consoleError) Error() string   { return e.msg }
func (e *consoleError) StatusCode() int { return e.status }

func consoleErr(status int, msg string) error {
	return &consoleError{status: status, msg: msg}
}

// ConsoleAccessToken mints an access token through the same sign path as
// the generateAccessToken REST handler.
func (s *Service) ConsoleAccessToken(email string) (map[string]any, error) {
	if email == "" {
		return nil, consoleErr(http.StatusBadRequest, "email required")
	}
	tok, ttl := s.meta.SignAccessToken()
	expire := time.Now().Add(time.Duration(ttl) * time.Second).UTC().Format(time.RFC3339)
	return map[string]any{"accessToken": tok, "expireTime": expire}, nil
}

// ConsoleIDToken mints an ID token through the same sign path as the
// generateIdToken REST handler and decodes the claims for the console.
func (s *Service) ConsoleIDToken(email, audience string, includeEmail bool) (map[string]any, error) {
	if email == "" {
		return nil, consoleErr(http.StatusBadRequest, "email required")
	}
	if audience == "" {
		return nil, consoleErr(http.StatusBadRequest, "audience required")
	}
	signEmail := ""
	if includeEmail {
		signEmail = email
	}
	jwt, err := s.meta.SignIDToken(audience, email, signEmail)
	if err != nil {
		return nil, consoleErr(http.StatusInternalServerError, err.Error())
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return nil, consoleErr(http.StatusInternalServerError, "malformed JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, consoleErr(http.StatusInternalServerError, err.Error())
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, consoleErr(http.StatusInternalServerError, err.Error())
	}
	return map[string]any{"token": jwt, "claims": claims}, nil
}
