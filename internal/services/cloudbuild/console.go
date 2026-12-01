package cloudbuild

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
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

// buildRow projects a stored build record into the console row shape:
// id, status, createTime and timeout (3600s when absent), plus startTime
// and finishTime only while set.
func buildRow(rec map[string]any) map[string]any {
	timeout := str(rec["timeout"])
	if timeout == "" {
		timeout = defaultTimeout
	}
	row := map[string]any{
		"id":         str(rec["id"]),
		"status":     str(rec["status"]),
		"createTime": str(rec["createTime"]),
		"timeout":    timeout,
	}
	if v := str(rec["startTime"]); v != "" {
		row["startTime"] = v
	}
	if v := str(rec["finishTime"]); v != "" {
		row["finishTime"] = v
	}
	return row
}

// ConsoleBuilds lists every build, newest first (createTime descending, id
// descending tie-break), one row per build. An empty emulator returns [].
func (s *Service) ConsoleBuilds() ([]map[string]any, error) {
	all, err := s.store.List(nsBuilds, "")
	if err != nil {
		return nil, storeErr(err)
	}
	rows := make([]map[string]any, 0, len(all))
	for _, v := range all {
		var rec map[string]any
		if err := json.Unmarshal(v, &rec); err != nil {
			return nil, storeErr(err)
		}
		rows = append(rows, buildRow(rec))
	}
	sortRecords(rows)
	return rows, nil
}

// ConsoleCancelBuild moves a QUEUED or WORKING build to CANCELLED and
// returns the refreshed row. A terminal build fails with 400; an unknown id
// fails with 404. The full name in the 400 message is the same
// projects/<p>/locations/<l>/builds/<id> the REST surface builds, taken from
// the stored key.
func (s *Service) ConsoleCancelBuild(id string) (map[string]any, error) {
	all, err := s.store.List(nsBuilds, "")
	if err != nil {
		return nil, storeErr(err)
	}
	var key string
	for k := range all {
		if strings.HasSuffix(k, "/builds/"+id) {
			key = k
			break
		}
	}
	if key == "" {
		return nil, consoleErr(http.StatusNotFound, fmt.Sprintf("build %s not found", id))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.store.Get(nsBuilds, key)
	if err != nil {
		return nil, storeErr(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, storeErr(err)
	}
	if status := str(rec["status"]); status == statusSuccess || status == statusCancelled {
		return nil, consoleErr(http.StatusBadRequest,
			fmt.Sprintf("build %s is already finished and cannot be cancelled", key))
	}
	rec["status"] = statusCancelled
	rec["finishTime"] = time.Now().UTC().Format(time.RFC3339Nano)
	data, err = json.Marshal(rec)
	if err != nil {
		return nil, storeErr(err)
	}
	if err := s.store.Put(nsBuilds, key, data); err != nil {
		return nil, storeErr(err)
	}
	return buildRow(rec), nil
}
