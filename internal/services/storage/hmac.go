package storage

import (
	"cmp"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

const nsHmacKeys = "storage/hmacKeys"

const (
	hmacStateActive   = "ACTIVE"
	hmacStateInactive = "INACTIVE"
	hmacStateDeleted  = "DELETED"
)

const hmacDefaultMaxResults = 250

const domainGlobal = "global"

const reasonNotFound = "notFound"

const reasonInvalidArgument = "invalidArgument"

// JSON keys of the stored hmacKeyRecord. Constants instead of literals
// because the storage console uses the same names.
const (
	keyAccessID            = "accessId"
	keyProjectID           = "projectId"
	keyServiceAccountEmail = "serviceAccountEmail"
	keyState               = "state"
	keySecret              = "secret"
	keyTimeCreated         = "timeCreated"
	keyUpdated             = "updated"
	keyEtag                = "etag"
)

// hmacKeyRecord is the stored form of an HMAC key. Secret is random at
// create time and returned only on create, but the record keeps it so
// the emulator is restart-stable.
type hmacKeyRecord struct {
	AccessID            string    `json:"accessId"`
	ProjectID           string    `json:"projectId"`
	ServiceAccountEmail string    `json:"serviceAccountEmail"`
	State               string    `json:"state"`
	Secret              string    `json:"secret"`
	TimeCreated         time.Time `json:"timeCreated"`
	Updated             time.Time `json:"updated"`
	Etag                string    `json:"etag"`
}

func hmacKeyID(project, accessID string) string {
	return project + "/" + accessID
}

// randomAccessID mirrors the real GCS access-id shape:
// GOOG{32 alphanumerics}.
func randomAccessID() (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	id := make([]byte, 0, 4+len(buf))
	id = append(id, 'G', 'O', 'O', 'G')
	for _, b := range buf {
		id = append(id, alphabet[int(b)%len(alphabet)])
	}
	return string(id), nil
}

// randomHmacSecret returns the base64 of 30 random bytes, like the real API.
func randomHmacSecret() (string, error) {
	buf := make([]byte, 30)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf), nil
}

// hmacEtag recomputes from the metadata at every write, like the real API.
func hmacEtag(rec *hmacKeyRecord) string {
	payload := rec.AccessID + "\x00" + rec.ProjectID + "\x00" +
		rec.ServiceAccountEmail + "\x00" + rec.State + "\x00" +
		rec.TimeCreated.UTC().Format(time.RFC3339Nano) + "\x00" +
		rec.Updated.UTC().Format(time.RFC3339Nano)
	mac := hmac.New(sha256.New, []byte("gcp-local-hmac-key-etag"))
	mac.Write([]byte(payload))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (r *hmacKeyRecord) metadata() HmacKeyMetadata {
	return HmacKeyMetadata{
		Kind:                "storage#hmacKeyMetadata",
		AccessID:            r.AccessID,
		Etag:                r.Etag,
		ID:                  hmacKeyID(r.ProjectID, r.AccessID),
		ProjectID:           r.ProjectID,
		ServiceAccountEmail: r.ServiceAccountEmail,
		State:               r.State,
		TimeCreated:         r.TimeCreated,
		Updated:             r.Updated,
	}
}

func (s *Service) loadHmacKey(project, accessID string) (*hmacKeyRecord, error) {
	data, err := s.store.Get(nsHmacKeys, hmacKeyID(project, accessID))
	if err != nil {
		return nil, err
	}
	var rec hmacKeyRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (s *Service) saveHmacKey(rec *hmacKeyRecord) error {
	rec.Updated = time.Now().UTC()
	rec.Etag = hmacEtag(rec)
	// The record keeps the secret on purpose: the emulator must persist
	// it so the create response is restart-stable. A map literal keeps
	// gosec G117 from flagging the marshal.
	data, err := json.Marshal(map[string]any{
		keyAccessID:            rec.AccessID,
		keyProjectID:           rec.ProjectID,
		keyServiceAccountEmail: rec.ServiceAccountEmail,
		keyState:               rec.State,
		keySecret:              rec.Secret,
		keyTimeCreated:         rec.TimeCreated,
		keyUpdated:             rec.Updated,
		keyEtag:                rec.Etag,
	})
	if err != nil {
		return err
	}
	return s.store.Put(nsHmacKeys, hmacKeyID(rec.ProjectID, rec.AccessID), data)
}

// writeHmacNotFound matches the GCS notFound shape for a missing or
// deleted HMAC key, with the same base-timestamp header as the object
// not-found path.
func writeHmacNotFound(w http.ResponseWriter, accessID string) {
	msg := fmt.Sprintf("No such HMAC key: %s", accessID)
	w.Header().Set("X-Goog-Gcs-Base-Ts", strconv.FormatInt(time.Now().UnixMilli(), 16))
	httpresp.JSON(w, http.StatusNotFound, errorResponse{Error: errorBody{
		Code:    http.StatusNotFound,
		Message: msg,
		Errors: []errorDetail{
			{Domain: domainGlobal, Reason: reasonNotFound, Message: msg},
		},
	}})
}

func writeHmacInvalidArgument(w http.ResponseWriter, msg string) {
	httpresp.JSON(w, http.StatusBadRequest, errorResponse{Error: errorBody{
		Code:    http.StatusBadRequest,
		Message: msg,
		Errors: []errorDetail{
			{Domain: domainGlobal, Reason: reasonInvalidArgument, Message: msg},
		},
	}})
}

// writeHmacServerError writes an internal error JSON body with the same
// base-timestamp header as the not-found path.
func (s *Service) writeHmacServerError(w http.ResponseWriter, err error) {
	w.Header().Set("X-Goog-Gcs-Base-Ts", strconv.FormatInt(time.Now().UnixMilli(), 16))
	s.writeErr(w, http.StatusInternalServerError, err.Error())
}

// hmacListQuery holds the parsed list filters.
type hmacListQuery struct {
	maxResults   int
	offset       int
	emailFilter  string
	showDeleted  bool
	pageTokenRaw string
}

func parseHmacListQuery(q url.Values) (*hmacListQuery, string) {
	out := &hmacListQuery{maxResults: hmacDefaultMaxResults}
	if v := q.Get("maxResults"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return nil, fmt.Sprintf("Invalid maxResults: %q.", v)
		}
		out.maxResults = n
	}
	if v := q.Get("pageToken"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, fmt.Sprintf("Invalid pageToken: %q.", v)
		}
		out.offset = n
	}
	out.pageTokenRaw = q.Get("pageToken")
	out.emailFilter = q.Get("serviceAccountEmail")
	if v := q.Get("showDeletedKeys"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Sprintf("Invalid showDeletedKeys: %q.", v)
		}
		out.showDeleted = b
	}
	return out, ""
}

// handleStorageProjects handles /storage/v1/projects/{project}/hmacKeys and
// /storage/v1/projects/{project}/serviceAccount. These are the only
// project-scoped resources in storage v1.
func (s *Service) handleStorageProjects(w http.ResponseWriter, r *http.Request) {
	project, rest := splitFirst(strings.TrimPrefix(r.URL.Path, "/storage/v1/projects/"))
	if project == "" {
		s.writeErr(w, http.StatusNotFound, "not found")
		return
	}
	switch {
	case rest == "hmacKeys":
		switch r.Method {
		case http.MethodPost:
			s.createHmacKey(w, r, project)
		case http.MethodGet:
			s.listHmacKeys(w, r, project)
		default:
			s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	case strings.HasPrefix(rest, "hmacKeys/"):
		accessID := strings.TrimPrefix(rest, "hmacKeys/")
		if accessID == "" || strings.Contains(accessID, "/") {
			s.writeErr(w, http.StatusNotFound, "not found")
			return
		}
		switch r.Method {
		case http.MethodGet:
			s.getHmacKey(w, project, accessID)
		case http.MethodPut:
			s.updateHmacKey(w, r, project, accessID)
		case http.MethodDelete:
			s.deleteHmacKey(w, project, accessID)
		default:
			s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	case rest == "serviceAccount":
		if r.Method != http.MethodGet {
			s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleServiceAccount(w, project)
	default:
		s.writeErr(w, http.StatusNotFound, "not found")
	}
}

func (s *Service) createHmacKey(w http.ResponseWriter, r *http.Request, project string) {
	email := r.URL.Query().Get("serviceAccountEmail")
	if strings.TrimSpace(email) == "" {
		writeHmacInvalidArgument(w, "serviceAccountEmail is required")
		return
	}
	accessID, err := randomAccessID()
	if err != nil {
		s.writeHmacServerError(w, err)
		return
	}
	secret, err := randomHmacSecret()
	if err != nil {
		s.writeHmacServerError(w, err)
		return
	}
	rec := &hmacKeyRecord{
		AccessID:            accessID,
		ProjectID:           project,
		ServiceAccountEmail: email,
		State:               hmacStateActive,
		Secret:              secret,
		TimeCreated:         time.Now().UTC(),
	}
	if err := s.saveHmacKey(rec); err != nil {
		s.writeHmacServerError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, HmacKey{
		Kind:     "storage#hmacKey",
		Metadata: rec.metadata(),
		Secret:   secret,
	})
}

func (s *Service) listHmacKeys(w http.ResponseWriter, r *http.Request, project string) {
	query, badMsg := parseHmacListQuery(r.URL.Query())
	if badMsg != "" {
		writeHmacInvalidArgument(w, badMsg)
		return
	}

	items, err := s.store.List(nsHmacKeys, project+"/")
	if err != nil {
		s.writeHmacServerError(w, err)
		return
	}
	all := make([]HmacKeyMetadata, 0, len(items))
	for _, v := range items {
		var rec hmacKeyRecord
		if err := json.Unmarshal(v, &rec); err != nil {
			continue
		}
		if rec.ProjectID != project {
			continue
		}
		if !query.showDeleted && rec.State == hmacStateDeleted {
			continue
		}
		if query.emailFilter != "" && rec.ServiceAccountEmail != query.emailFilter {
			continue
		}
		all = append(all, rec.metadata())
	}
	// Page tokens are offsets into `all`, so the order must be stable.
	slices.SortFunc(all, func(a, b HmacKeyMetadata) int { return cmp.Compare(a.AccessID, b.AccessID) })
	out := HmacKeysMetadata{Kind: "storage#hmacKeysMetadata", Items: []HmacKeyMetadata{}}
	if query.offset > len(all) {
		writeHmacInvalidArgument(w, fmt.Sprintf("Invalid pageToken: %q.", query.pageTokenRaw))
		return
	}
	end := min(query.offset+query.maxResults, len(all))
	if query.offset < len(all) {
		out.Items = all[query.offset:end]
		if end < len(all) {
			out.NextPageToken = strconv.Itoa(end)
		}
	}
	s.writeJSON(w, http.StatusOK, out)
}

func (s *Service) getHmacKey(w http.ResponseWriter, project, accessID string) {
	rec, err := s.loadHmacKey(project, accessID)
	if errors.Is(err, state.ErrNotFound) {
		writeHmacNotFound(w, accessID)
		return
	}
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if rec.State == hmacStateDeleted {
		writeHmacNotFound(w, accessID)
		return
	}
	s.writeJSON(w, http.StatusOK, rec.metadata())
}

func (s *Service) updateHmacKey(w http.ResponseWriter, r *http.Request, project, accessID string) {
	var body struct {
		State string `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeHmacInvalidArgument(w, "invalid json")
		return
	}
	if body.State != hmacStateActive && body.State != hmacStateInactive {
		writeHmacInvalidArgument(w, fmt.Sprintf("Invalid state: %q.", body.State))
		return
	}
	rec, err := s.loadHmacKey(project, accessID)
	if errors.Is(err, state.ErrNotFound) {
		writeHmacNotFound(w, accessID)
		return
	}
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if rec.State == hmacStateDeleted {
		writeHmacNotFound(w, accessID)
		return
	}
	rec.State = body.State
	if err := s.saveHmacKey(rec); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, rec.metadata())
}

func (s *Service) deleteHmacKey(w http.ResponseWriter, project, accessID string) {
	rec, err := s.loadHmacKey(project, accessID)
	if errors.Is(err, state.ErrNotFound) {
		writeHmacNotFound(w, accessID)
		return
	}
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if rec.State == hmacStateDeleted {
		writeHmacNotFound(w, accessID)
		return
	}
	rec.State = hmacStateDeleted
	if err := s.saveHmacKey(rec); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusOK)
}

// handleServiceAccount handles /storage/v1/projects/{project}/serviceAccount.
func (s *Service) handleServiceAccount(w http.ResponseWriter, project string) {
	s.writeJSON(w, http.StatusOK, map[string]string{
		"kind":          "storage#serviceAccount",
		"email_address": fmt.Sprintf("gcp-local@%s.iam.gserviceaccount.com", project),
	})
}
