package spanner

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// consoleError carries the HTTP status the console handler maps into a
// GCP-style error body via errors.As on interface{ StatusCode() int }.
// Console paths must not reuse the gRPC error helpers, which prefix
// messages with "spanner: ".
type consoleError struct {
	status int
	msg    string
}

func (e *consoleError) Error() string   { return e.msg }
func (e *consoleError) StatusCode() int { return e.status }

func consoleErr(status int, msg string) error {
	return &consoleError{status: status, msg: msg}
}

// dbNotFound is the console 404 for an unknown database path.
func dbNotFound(database string) error {
	return consoleErr(http.StatusNotFound, fmt.Sprintf("Database not found: %s", database))
}

// nameKey is the shared JSON key for row names in the console projections.
const nameKey = "name"

// ConsoleStatus returns the status surfaced on the /console UI. Spanner has
// a data path backed by SQLite: sessions, ExecuteSql, Read, Commit, and the
// DatabaseAdmin DDL calls all work.
func (s *Service) ConsoleStatus() map[string]any {
	return map[string]any{
		"project": s.project,
		"surface": "gRPC: google.spanner.v1.Spanner + google.spanner.database.v1.DatabaseAdmin",
		"state":   "ready",
		"note":    "Sessions, ExecuteSql (SELECT + DML), Read (key sets), Commit/Rollback, and CREATE/ALTER/DROP TABLE are implemented. Partitioned queries, interleaved tables, and indexes are not.",
	}
}

// leafSegment returns the text after the last '/' in a database path.
func leafSegment(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[i+1:]
	}
	return path
}

// ConsoleDatabases lists every database with its table and DDL statement
// counts, sorted by full path. Returns an empty slice when none exist.
func (s *Service) ConsoleDatabases() ([]map[string]any, error) {
	infos := s.engine.listDatabases()
	out := make([]map[string]any, 0, len(infos))
	for _, info := range infos {
		out = append(out, map[string]any{
			nameKey:         info.name,
			"id":            leafSegment(info.name),
			"tables":        info.tables,
			"ddlStatements": info.ddlStatements,
		})
	}
	return out, nil
}

// ConsoleTables lists each user table with its row count, sorted by name.
// Unknown databases are a 404 console error.
func (s *Service) ConsoleTables(database string) ([]map[string]any, error) {
	if !s.engine.hasDatabase(database) {
		return nil, dbNotFound(database)
	}
	tables := s.engine.tables(database)
	out := make([]map[string]any, 0, len(tables))
	for _, t := range tables {
		out = append(out, map[string]any{
			nameKey: t.name,
			"rows":  t.rows,
		})
	}
	return out, nil
}

// ConsoleDDLLog returns the recorded DDL statements in order, the same log
// GetDatabaseDdl serves. Unknown databases are a 404 console error.
func (s *Service) ConsoleDDLLog(database string) ([]string, error) {
	if !s.engine.hasDatabase(database) {
		return nil, dbNotFound(database)
	}
	return s.engine.ddlLog(database), nil
}

// ConsoleSessions lists live sessions, sorted by name. Sessions older than
// sessionTTL are expired and excluded.
func (s *Service) ConsoleSessions() ([]map[string]any, error) {
	s.mu.Lock()
	out := make([]map[string]any, 0, len(s.sessions))
	for _, sess := range s.sessions {
		if time.Since(sess.created) > sessionTTL {
			continue
		}
		out = append(out, map[string]any{
			nameKey:       sess.name,
			"database":    sess.database,
			"multiplexed": sess.multiplexed,
			"created":     sess.created.Format(time.RFC3339),
			"lastUsed":    sess.lastUsed.Format(time.RFC3339),
		})
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		a, _ := out[i][nameKey].(string)
		b, _ := out[j][nameKey].(string)
		return a < b
	})
	return out, nil
}
