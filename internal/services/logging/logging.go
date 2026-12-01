package logging

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/GuitarWag/gcp-local/internal/config"
	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

const nsEntries = "logging/entries"

type logEntry struct {
	LogName     string         `json:"logName"`
	Resource    map[string]any `json:"resource,omitempty"`
	Timestamp   time.Time      `json:"timestamp"`
	Severity    string         `json:"severity,omitempty"`
	TextPayload string         `json:"textPayload,omitempty"`
	JSONPayload map[string]any `json:"jsonPayload,omitempty"`
	Labels      map[string]any `json:"labels,omitempty"`
	InsertID    string         `json:"insertId,omitempty"`
}

// severityByRank maps the numeric LogSeverity values used by the official
// REST client (enum-encoding=int) back to the string names this emulator
// stores and serves. Derived from severityRank in filter.go.
var severityByRank = func() map[int]string {
	m := make(map[int]string, len(severityRank))
	for name, rank := range severityRank {
		m[rank] = name
	}
	return m
}()

func normalizeSeverity(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case float64:
		if name, ok := severityByRank[int(s)]; ok {
			return name
		}
		return fmt.Sprintf("%d", int(s))
	}
	return ""
}

// UnmarshalJSON keeps the stored entry shape (string severity) the same
// whether the caller writes the string form (as hand-rolled REST callers do)
// or the enum-int form (as the official REST client sends).
func (e *logEntry) UnmarshalJSON(data []byte) error {
	type wire struct {
		LogName     string         `json:"logName"`
		Resource    map[string]any `json:"resource,omitempty"`
		Timestamp   time.Time      `json:"timestamp"`
		Severity    any            `json:"severity,omitempty"`
		TextPayload string         `json:"textPayload,omitempty"`
		JSONPayload map[string]any `json:"jsonPayload,omitempty"`
		Labels      map[string]any `json:"labels,omitempty"`
		InsertID    string         `json:"insertId,omitempty"`
	}
	var w wire
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	*e = logEntry{
		LogName:     w.LogName,
		Resource:    w.Resource,
		Timestamp:   w.Timestamp,
		Severity:    normalizeSeverity(w.Severity),
		TextPayload: w.TextPayload,
		JSONPayload: w.JSONPayload,
		Labels:      w.Labels,
		InsertID:    w.InsertID,
	}
	return nil
}

type writeRequest struct {
	LogName  string         `json:"logName"`
	Resource map[string]any `json:"resource"`
	Entries  []logEntry     `json:"entries"`
}

type listRequest struct {
	ResourceNames []string `json:"resourceNames"`
	Filter        string   `json:"filter"`
	OrderBy       string   `json:"orderBy"`
	PageSize      int      `json:"pageSize"`
}

type listResponse struct {
	Entries []logEntry `json:"entries"`
}

type Service struct {
	store state.Store
	seq   uint64
}

func New(store state.Store, _ *config.Config) (*Service, error) {
	return &Service{store: store}, nil
}

func (s *Service) Name() string { return "logging" }

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("/v2/entries:write", s.handleWrite)
	mux.HandleFunc("/v2/entries:list", s.handleList)
}

// storeEntry assigns the id, time-stamps and persists one entry.
// Shared by the REST and gRPC write paths so both store identically.
func (s *Service) storeEntry(e logEntry) {
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}
	id := fmt.Sprintf("%d-%d", e.Timestamp.UnixNano(), atomic.AddUint64(&s.seq, 1))
	data, _ := json.Marshal(e)
	_ = s.store.Put(nsEntries, id, data)
}

func (s *Service) handleWrite(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body writeRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	for _, e := range body.Entries {
		if e.LogName == "" {
			e.LogName = body.LogName
		}
		if e.Resource == nil {
			e.Resource = body.Resource
		}
		s.storeEntry(e)
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req listRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	entries, err := s.collectEntries(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid filter: "+err.Error())
		return
	}
	sortEntries(entries, false)
	if req.PageSize > 0 && len(entries) > req.PageSize {
		entries = entries[:req.PageSize]
	}
	writeJSON(w, http.StatusOK, listResponse{Entries: entries})
}

// sortEntries orders entries by timestamp (newest first unless asc) with
// the insertId as a tiebreak for equal timestamps. The tiebreak keeps the
// page order deterministic for entries that share a timestamp.
func sortEntries(entries []logEntry, asc bool) {
	sort.Slice(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if !a.Timestamp.Equal(b.Timestamp) {
			if asc {
				return a.Timestamp.Before(b.Timestamp)
			}
			return a.Timestamp.After(b.Timestamp)
		}
		return a.InsertID < b.InsertID
	})
}

// collectEntries applies the filter and resource-name predicates to the
// stored entries. Shared by the REST and gRPC list paths.
func (s *Service) collectEntries(req listRequest) ([]logEntry, error) {
	pred, err := parseFilter(req.Filter)
	if err != nil {
		return nil, err
	}
	all, _ := s.store.List(nsEntries, "")
	out := []logEntry{}
	for _, v := range all {
		var e logEntry
		if json.Unmarshal(v, &e) != nil {
			continue
		}
		if !matchResourceNames(req, e) {
			continue
		}
		if !pred(e) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func matchResourceNames(req listRequest, e logEntry) bool {
	if len(req.ResourceNames) == 0 {
		return true
	}
	for _, rn := range req.ResourceNames {
		if strings.HasPrefix(e.LogName, rn) || rn == "" {
			return true
		}
	}
	return false
}

// ConsoleEntries returns the most-recent log entries that match the
// optional filter, sorted newest-first. Used by the /console UI.
func (s *Service) ConsoleEntries(limit int, filter string) ([]map[string]any, error) {
	pred, err := parseFilter(filter)
	if err != nil {
		return nil, err
	}
	all, _ := s.store.List(nsEntries, "")
	entries := make([]logEntry, 0, len(all))
	for _, v := range all {
		var e logEntry
		if json.Unmarshal(v, &e) != nil {
			continue
		}
		if !pred(e) {
			continue
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Timestamp.After(entries[j].Timestamp)
	})
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	// Project to a stable wire shape for the console — flatten
	// textPayload/jsonPayload to a single `message` string so the JS
	// renderer doesn't have to branch.
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		msg := e.TextPayload
		if msg == "" && e.JSONPayload != nil {
			if b, err := json.Marshal(e.JSONPayload); err == nil {
				msg = string(b)
			}
		}
		out = append(out, map[string]any{
			"timestamp": e.Timestamp.Format(time.RFC3339Nano),
			"severity":  e.Severity,
			"logName":   e.LogName,
			"insertId":  e.InsertID,
			"message":   msg,
		})
	}
	return out, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	httpresp.JSON(w, code, v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": map[string]any{"code": code, "message": msg}})
}
