package cloudsql

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

const nsBackupRuns = "cloudsql/backupRuns"

// BackupRun is the sqladmin v1beta4 BackupRun resource. The real resource
// has no project field; the project shows up only in the selfLink.
type BackupRun struct {
	Kind            string `json:"kind"`
	ID              string `json:"id"`
	Instance        string `json:"instance"`
	Type            string `json:"type"`
	Status          string `json:"status"`
	Description     string `json:"description,omitempty"`
	DatabaseVersion string `json:"databaseVersion,omitempty"`
	EnqueuedTime    string `json:"enqueuedTime,omitempty"`
	WindowStartTime string `json:"windowStartTime,omitempty"`
	StartTime       string `json:"startTime,omitempty"`
	EndTime         string `json:"endTime,omitempty"`
	SelfLink        string `json:"selfLink,omitempty"`
}

// backupRunInsert is the BackupRun body backupRuns.insert accepts; id is
// output-only, so the struct ignores whatever the client sends.
type backupRunInsert struct {
	Description     string `json:"description"`
	DatabaseVersion string `json:"databaseVersion"`
}

func backupRunKey(project, instance, id string) string {
	return fmt.Sprintf("projects/%s/instances/%s/backupRuns/%s", project, instance, id)
}

func (s *Service) handleBackupRuns(w http.ResponseWriter, r *http.Request, project, instance, tail string) {
	if !s.instanceExists(project, instance) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("instance %q not found", instance))
		return
	}
	if tail == "" {
		switch r.Method {
		case http.MethodPost:
			s.insertBackupRun(w, r, project, instance)
		case http.MethodGet:
			s.listBackupRuns(w, r, project, instance)
		default:
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.getBackupRun(w, project, instance, tail)
	case http.MethodDelete:
		s.deleteBackupRun(w, r, project, instance, tail)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// insertBackupRun ignores a client-supplied id and enqueues a monotonic
// emulator-assigned one. The id counter and the store put share s.mu so two
// concurrent inserts cannot reuse a prefix of the sequence.
func (s *Service) insertBackupRun(w http.ResponseWriter, r *http.Request, project, instance string) {
	var body backupRunInsert
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339)

	s.mu.Lock()
	s.backupRunSeq++
	id := strconv.FormatInt(s.backupRunSeq, 10)
	run := BackupRun{
		Kind:            "sql#backupRun",
		ID:              id,
		Instance:        instance,
		Type:            "ON_DEMAND",
		Status:          "SUCCESSFUL",
		Description:     body.Description,
		DatabaseVersion: body.DatabaseVersion,
		EnqueuedTime:    stamp,
		WindowStartTime: stamp,
		StartTime:       stamp,
		EndTime:         stamp,
		SelfLink:        backupRunSelfLink(r, project, instance, id),
	}
	data, err := json.Marshal(run)
	if err != nil {
		s.mu.Unlock()
		httpresp.Err(w, http.StatusInternalServerError, "marshal backupRun: "+err.Error())
		return
	}
	if err := s.store.Put(nsBackupRuns, backupRunKey(project, instance, id), data); err != nil {
		s.mu.Unlock()
		httpresp.Err(w, http.StatusInternalServerError, "store backupRun: "+err.Error())
		return
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeBackupVolume, instance, id, run.SelfLink, now))
}

// listBackupRuns orders newest first (enqueuedTime descending, id
// descending as the tie-break) and pages with an opaque offset token that
// appears only when maxResults cuts the list.
func (s *Service) listBackupRuns(w http.ResponseWriter, r *http.Request, project, instance string) {
	all, err := s.store.List(nsBackupRuns, fmt.Sprintf("projects/%s/instances/%s/backupRuns/", project, instance))
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "list backupRuns: "+err.Error())
		return
	}
	items := make([]BackupRun, 0, len(all))
	for _, v := range all {
		var run BackupRun
		if json.Unmarshal(v, &run) == nil {
			items = append(items, run)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].EnqueuedTime != items[j].EnqueuedTime {
			return items[i].EnqueuedTime > items[j].EnqueuedTime
		}
		return backupRunIDNum(items[i].ID) > backupRunIDNum(items[j].ID)
	})

	maxResults := 0
	if v := r.URL.Query().Get("maxResults"); v != "" {
		n, convErr := strconv.Atoi(v)
		if convErr != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid maxResults: %q", v))
			return
		}
		maxResults = n
	}
	offset := 0
	if v := r.URL.Query().Get("pageToken"); v != "" {
		n, convErr := strconv.Atoi(v)
		if convErr != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid pageToken: %q", v))
			return
		}
		offset = n
	}
	if offset > len(items) {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid pageToken: %q", r.URL.Query().Get("pageToken")))
		return
	}

	end := len(items)
	if maxResults > 0 && offset+maxResults < len(items) {
		end = offset + maxResults
	}
	page := items[offset:end]
	resp := struct {
		Kind          string      `json:"kind"`
		Items         []BackupRun `json:"items"`
		NextPageToken string      `json:"nextPageToken,omitempty"`
	}{Kind: "sql#backupRunsList", Items: page}
	if end < len(items) {
		resp.NextPageToken = strconv.Itoa(end)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) getBackupRun(w http.ResponseWriter, project, instance, id string) {
	data, err := s.store.Get(nsBackupRuns, backupRunKey(project, instance, id))
	if errors.Is(err, state.ErrNotFound) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("backupRun %q not found", id))
		return
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "get backupRun: "+err.Error())
		return
	}
	var run BackupRun
	if json.Unmarshal(data, &run) != nil {
		httpresp.Err(w, http.StatusInternalServerError, "stored backupRun is corrupt")
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Service) deleteBackupRun(w http.ResponseWriter, r *http.Request, project, instance, id string) {
	now := time.Now().UTC()
	key := backupRunKey(project, instance, id)
	if _, err := s.store.Get(nsBackupRuns, key); errors.Is(err, state.ErrNotFound) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("backupRun %q not found", id))
		return
	} else if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "get backupRun: "+err.Error())
		return
	}
	if err := s.store.Delete(nsBackupRuns, key); err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "delete backupRun: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeDeleteBackup, instance, id, backupRunSelfLink(r, project, instance, id), now))
}

// backupRunIDNum parses an emulator-assigned id; the id always comes from
// the counter, so a parse failure cannot reach here for real records.
func backupRunIDNum(id string) int64 {
	n, _ := strconv.ParseInt(id, 10, 64)
	return n
}

func backupRunSelfLink(r *http.Request, project, instance, id string) string {
	return fmt.Sprintf("%s://%s/sql/v1beta4/projects/%s/instances/%s/backupRuns/%s",
		schemeOf(r), r.Host, project, instance, id)
}
