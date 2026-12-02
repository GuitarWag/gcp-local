package storage

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"unicode/utf8"

	"github.com/GuitarWag/gcp-local/internal/state"
)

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

func storeErr(err error) error {
	return consoleErr(http.StatusInternalServerError, err.Error())
}

// ConsoleBuckets returns a flat list of buckets ordered by name. The
// shape matches what the /console UI renders; full bucket metadata is
// still available via the standard REST surface.
func (s *Service) ConsoleBuckets() ([]map[string]any, error) {
	all, err := s.store.List(nsBuckets, "")
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(all))
	for _, v := range all {
		var b bucketResource
		if json.Unmarshal(v, &b) != nil {
			continue
		}
		out = append(out, map[string]any{
			"name":     b.Name,
			"location": b.Location,
			"class":    b.StorageClass,
			"created":  b.TimeCreated,
			"updated":  b.Updated,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := out[i]["name"].(string)
		b, _ := out[j]["name"].(string)
		return a < b
	})
	return out, nil
}

// ConsoleObjects lists objects in a bucket. Returns the empty slice (not
// an error) if the bucket exists but is empty.
func (s *Service) ConsoleObjects(bucket string) ([]map[string]any, error) {
	if _, err := s.store.Get(nsBuckets, bucket); err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return nil, fmt.Errorf("bucket not found: %s", bucket)
		}
		return nil, err
	}
	all, err := s.store.List(objectNamespace(bucket), "")
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(all))
	for _, v := range all {
		var o objectResource
		if json.Unmarshal(v, &o) != nil {
			continue
		}
		out = append(out, map[string]any{
			"name":        o.Name,
			"size":        o.Size,
			"contentType": o.ContentType,
			"updated":     o.Updated,
			"md5":         o.MD5Hash,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := out[i]["name"].(string)
		b, _ := out[j]["name"].(string)
		return a < b
	})
	return out, nil
}

// ConsoleObjectPreview returns the first maxBytes of an object's body
// for display in the console, along with the stored object metadata.
// The isText flag is true when the bytes look like valid UTF-8 with no
// NULs; the UI uses it to decide between text and hex rendering.
func (s *Service) ConsoleObjectPreview(bucket, object string, maxBytes int) (map[string]any, error) {
	if _, err := s.store.Get(nsBuckets, bucket); err != nil {
		return nil, fmt.Errorf("bucket not found: %s", bucket)
	}
	recRaw, err := s.store.Get(objectNamespace(bucket), object)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return nil, errors.New("not found")
		}
		return nil, err
	}
	var rec objectResource
	if err := json.Unmarshal(recRaw, &rec); err != nil {
		return nil, err
	}
	body, err := s.store.Get(objectDataNamespace(bucket), object)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return nil, errors.New("not found")
		}
		return nil, err
	}
	if maxBytes > 0 && len(body) > maxBytes {
		body = body[:maxBytes]
	}
	isText := utf8.Valid(body)
	for _, b := range body {
		if b == 0 {
			isText = false
			break
		}
	}
	out := string(body)
	if !isText {
		out = hex.Dump(body)
	}
	return map[string]any{
		"body":        out,
		"isText":      isText,
		"contentType": rec.ContentType,
		"size":        rec.Size,
		"updated":     rec.Updated,
		"md5":         rec.MD5Hash,
	}, nil
}

// ConsoleUpload writes a small object via the same path the XML PUT
// handler uses (storeObject). Caller is expected to enforce its own
// size limit before reaching here.
func (s *Service) ConsoleUpload(bucket, object, contentType string, data []byte) error {
	if object == "" {
		return errors.New("object name is required")
	}
	if _, err := s.store.Get(nsBuckets, bucket); err != nil {
		return fmt.Errorf("bucket not found: %s", bucket)
	}
	if contentType == "" {
		contentType = detectContentType(object, data)
	}
	s.storeObject(bucket, object, contentType, data)
	return nil
}

// ConsoleDelete removes the object's metadata and body records, mirroring
// the wire deleteObject path. Deletion is best-effort for the body record.
func (s *Service) ConsoleDelete(bucket, object string) error {
	if _, err := s.store.Get(nsBuckets, bucket); err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return fmt.Errorf("bucket not found: %s", bucket)
		}
		return err
	}
	if _, err := s.store.Get(objectNamespace(bucket), object); err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return fmt.Errorf("object not found: %s", object)
		}
		return err
	}
	if err := s.store.Delete(objectNamespace(bucket), object); err != nil {
		return err
	}
	_ = s.store.Delete(objectDataNamespace(bucket), object)
	return nil
}

// ConsoleDownload returns the full object body and the stored content type,
// never truncated. A missing bucket, metadata record or body record errors
// with the status the console handler maps into a GCP-style error body.
func (s *Service) ConsoleDownload(bucket, object string) ([]byte, string, error) {
	if _, err := s.store.Get(nsBuckets, bucket); err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return nil, "", consoleErr(http.StatusBadRequest, fmt.Sprintf("bucket not found: %s", bucket))
		}
		return nil, "", storeErr(err)
	}
	recRaw, err := s.store.Get(objectNamespace(bucket), object)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return nil, "", consoleErr(http.StatusNotFound, fmt.Sprintf("object not found: %s", object))
		}
		return nil, "", storeErr(err)
	}
	var rec objectResource
	if err := json.Unmarshal(recRaw, &rec); err != nil {
		return nil, "", storeErr(err)
	}
	body, err := s.store.Get(objectDataNamespace(bucket), object)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return nil, "", consoleErr(http.StatusNotFound, fmt.Sprintf("object not found: %s", object))
		}
		return nil, "", storeErr(err)
	}
	return body, rec.ContentType, nil
}
