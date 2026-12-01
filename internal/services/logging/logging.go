package logging

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/GuitarWag/gcp-local/internal/config"
	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

const (
	nsEntries = "logging/entries"

	// Field names shared by the sink and exclusion update masks.
	fieldFilter      = "filter"
	fieldDescription = "description"
	fieldDisabled    = "disabled"
)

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

// rawLogEntry decodes an entry body with an untyped severity so a raw
// integer value can be normalized to the stored form.
type rawLogEntry struct {
	LogName     string         `json:"logName"`
	Resource    map[string]any `json:"resource,omitempty"`
	Timestamp   time.Time      `json:"timestamp"`
	Severity    any            `json:"severity"`
	TextPayload string         `json:"textPayload,omitempty"`
	JSONPayload map[string]any `json:"jsonPayload,omitempty"`
	Labels      map[string]any `json:"labels,omitempty"`
	InsertID    string         `json:"insertId,omitempty"`
}

// severityByRank maps a proto LogSeverity value to its enum name. Built
// from severityRank so the two stay in sync.
var severityByRank = func() map[int]string {
	m := make(map[int]string, len(severityRank))
	for name, rank := range severityRank {
		m[rank] = name
	}
	return m
}()

// normalizeSeverity maps the decoded severity value to the stored form:
// the enum name for a known value, or the decimal string for an unknown
// number. Any other JSON type is an error.
func normalizeSeverity(v any) (string, error) {
	switch s := v.(type) {
	case nil:
		return "", nil
	case string:
		return s, nil
	case float64:
		if s != math.Trunc(s) {
			return "", errors.New("severity must be an integer")
		}
		n := int(s)
		if name, ok := severityByRank[n]; ok {
			return name, nil
		}
		return strconv.Itoa(n), nil
	default:
		return "", errors.New("severity must be a string or an integer")
	}
}

// UnmarshalJSON decodes severity as a string or a number and normalizes
// it to the stored form. Wrong JSON types fail the decode.
func (e *logEntry) UnmarshalJSON(data []byte) error {
	var raw rawLogEntry
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	name, err := normalizeSeverity(raw.Severity)
	if err != nil {
		return err
	}
	e.LogName = raw.LogName
	e.Resource = raw.Resource
	e.Timestamp = raw.Timestamp
	e.Severity = name
	e.TextPayload = raw.TextPayload
	e.JSONPayload = raw.JSONPayload
	e.Labels = raw.Labels
	e.InsertID = raw.InsertID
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
	Entries []wireEntry `json:"entries"`
}

// wireEntry is the response form of a log entry: the enum name by
// default, the integer value when the request asks for int enum
// encoding, and the number for a stored unknown numeric string in both
// modes.
type wireEntry struct {
	LogName     string         `json:"logName"`
	Resource    map[string]any `json:"resource,omitempty"`
	Timestamp   time.Time      `json:"timestamp"`
	Severity    any            `json:"severity,omitempty"`
	TextPayload string         `json:"textPayload,omitempty"`
	JSONPayload map[string]any `json:"jsonPayload,omitempty"`
	Labels      map[string]any `json:"labels,omitempty"`
	InsertID    string         `json:"insertId,omitempty"`
}

// severityWire returns the wire form of a stored severity. DEFAULT and an
// empty severity are omitted (proto3 omits 0).
func severityWire(stored string, intEncoding bool) any {
	if stored == "" {
		return nil
	}
	if rank, ok := severityRank[stored]; ok {
		if rank == 0 {
			return nil
		}
		if intEncoding {
			return rank
		}
		return stored
	}
	if n, err := strconv.Atoi(stored); err == nil {
		// Unknown numeric string: emitted as a number in both modes.
		if n == 0 {
			return nil
		}
		return n
	}
	return stored
}

func (e logEntry) wire(intEncoding bool) wireEntry {
	return wireEntry{
		LogName:     e.LogName,
		Resource:    e.Resource,
		Timestamp:   e.Timestamp,
		Severity:    severityWire(e.Severity, intEncoding),
		TextPayload: e.TextPayload,
		JSONPayload: e.JSONPayload,
		Labels:      e.Labels,
		InsertID:    e.InsertID,
	}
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
	mux.HandleFunc("/v2/projects/{p}/logs", s.handleLogsList)
	mux.HandleFunc("/v2/projects/{p}/logs/", s.handleLogsPath)
	mux.HandleFunc("/v2/projects/{p}/sinks", s.handleSinks)
	mux.HandleFunc("/v2/projects/{p}/sinks/", s.handleSinkPath)
	mux.HandleFunc("/v2/projects/{p}/metrics", s.handleMetrics)
	mux.HandleFunc("/v2/projects/{p}/metrics/", s.handleMetricPath)
	mux.HandleFunc("/v2/projects/{p}/exclusions", s.handleExclusions)
	mux.HandleFunc("/v2/projects/{p}/exclusions/", s.handleExclusionPath)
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
		if e.Timestamp.IsZero() {
			e.Timestamp = time.Now().UTC()
		}
		id := fmt.Sprintf("%d-%d", e.Timestamp.UnixNano(), atomic.AddUint64(&s.seq, 1))
		data, _ := json.Marshal(e)
		_ = s.store.Put(nsEntries, id, data)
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
	intEncoding := strings.Contains(r.URL.Query().Get("$alt"), "enum-encoding=int")
	pred, err := parseFilter(req.Filter)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid filter: "+err.Error())
		return
	}
	all, _ := s.store.List(nsEntries, "")
	out := listResponse{Entries: []wireEntry{}}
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
		out.Entries = append(out.Entries, e.wire(intEncoding))
	}
	if req.PageSize > 0 && len(out.Entries) > req.PageSize {
		out.Entries = out.Entries[:req.PageSize]
	}
	writeJSON(w, http.StatusOK, out)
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

// decodeSegment percent-decodes one escaped path segment. It returns
// the input unchanged when the segment is not valid percent-encoding.
func decodeSegment(seg string) string {
	decoded, err := url.PathUnescape(seg)
	if err != nil {
		return seg
	}
	return decoded
}

// encodePageToken encodes a zero-based list offset as a page token.
func encodePageToken(offset int) string {
	return strconv.Itoa(offset)
}

// decodePageToken decodes a page token into a zero-based list offset.
// An empty token means the first page.
func decodePageToken(token string) (int, error) {
	if token == "" {
		return 0, nil
	}
	offset, err := strconv.Atoi(token)
	if err != nil || offset < 0 {
		return 0, fmt.Errorf("invalid pageToken %q", token)
	}
	return offset, nil
}

// pageOffset decodes the pageToken query parameter into a zero-based
// offset.
func pageOffset(r *http.Request) (int, error) {
	return decodePageToken(r.URL.Query().Get("pageToken"))
}

// pageKeys lists, filters, sorts and pages one project resource
// collection. It writes the GCP error itself and returns false on
// failure; otherwise it returns the full key map, the page's keys and
// the next page token (empty when this is the last page).
func (s *Service) pageKeys(w http.ResponseWriter, r *http.Request, ns, kind string) (map[string][]byte, []string, string, bool) {
	all, err := s.store.List(ns, "")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return nil, nil, "", false
	}
	prefix := "projects/" + r.PathValue("p") + "/" + kind + "/"
	keys := make([]string, 0, len(all))
	for k := range all {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	offset, err := pageOffset(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid pageToken")
		return nil, nil, "", false
	}
	pageSize := 0
	if v := r.URL.Query().Get("pageSize"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			pageSize = n
		}
	}
	start := min(offset, len(keys))
	end := len(keys)
	if pageSize > 0 {
		end = min(start+pageSize, len(keys))
	}
	token := ""
	if end < len(keys) {
		token = encodePageToken(end)
	}
	return all, keys[start:end], token, true
}

// parseUpdateMask returns the comma-separated field names of the
// updateMask query parameter. An absent or empty mask returns nil.
func parseUpdateMask(r *http.Request) ([]string, error) {
	raw := r.URL.Query().Get("updateMask")
	if raw == "" {
		return nil, nil
	}
	var fields []string
	for _, f := range strings.Split(raw, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			return nil, fmt.Errorf("empty field in updateMask")
		}
		fields = append(fields, f)
	}
	return fields, nil
}
