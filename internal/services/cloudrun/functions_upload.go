package cloudrun

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Functions v2 upload URL handling. generateUploadURL returns a URL the
// emulator itself accepts; the pending record lets the PUT route answer
// with 404 for unknown tokens. Nothing is built from the archive.

type pendingUpload struct {
	Project     string `json:"project"`
	Location    string `json:"location"`
	KmsKeyName  string `json:"kmsKeyName,omitempty"`
	Environment string `json:"environment,omitempty"`
	Bucket      string `json:"bucket"`
	Object      string `json:"object"`
	Generation  string `json:"generation"`
	CreatedAt   string `json:"createdAt"`
}

func (s *Service) generateUploadURL(w http.ResponseWriter, r *http.Request, project, loc string) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "read body")
		return
	}
	req := struct {
		KmsKeyName  string `json:"kmsKeyName"`
		Environment string `json:"environment"`
	}{}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
	}
	token := randomHexID()
	bucket := defaultUploadBucket
	object := token + "/source.zip"
	generation := "1"
	rec := pendingUpload{
		Project:     project,
		Location:    loc,
		KmsKeyName:  req.KmsKeyName,
		Environment: req.Environment,
		Bucket:      bucket,
		Object:      object,
		Generation:  generation,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	b, _ := json.Marshal(rec)
	if err := s.store.Put(nsFunctionsUploads, token, b); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	uploadURL := fmt.Sprintf("%s://%s/v2/projects/%s/locations/%s/%s?token=%s", scheme, r.Host, project, loc, segFunctionsUpload, token)
	writeJSON(w, http.StatusOK, map[string]any{
		"uploadUrl": uploadURL,
		"storageSource": map[string]any{
			"bucket":      bucket,
			"object":      object,
			keyGeneration: generation,
		},
	})
}

// uploadArchive stores the uploaded archive under the object named in the
// pending upload record.
func (s *Service) uploadArchive(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		writeErr(w, http.StatusBadRequest, "token required")
		return
	}
	data, err := s.store.Get(nsFunctionsUploads, token)
	if err != nil {
		writeGCPError(w, http.StatusNotFound, 5, "unknown upload token")
		return
	}
	var rec pendingUpload
	if err := json.Unmarshal(data, &rec); err != nil {
		writeErr(w, http.StatusInternalServerError, "upload record decode failed")
		return
	}
	ct := r.Header.Get("Content-Type")
	if !strings.Contains(ct, "application/zip") {
		writeErr(w, http.StatusBadRequest, "content-type application/zip required")
		return
	}
	archive, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "read body")
		return
	}
	if err := s.store.Put(nsFunctionsArchives, rec.Object, archive); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bucket":      rec.Bucket,
		"object":      rec.Object,
		keyGeneration: rec.Generation,
		"bytes":       len(archive),
	})
}
