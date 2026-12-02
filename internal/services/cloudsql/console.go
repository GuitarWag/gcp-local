package cloudsql

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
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

// ConsoleInstances lists every configured CloudSQL instance with the
// engine, port, and database name. The wire listener itself is owned by
// pgwire and reachable on the returned port.
func (s *Service) ConsoleInstances() ([]map[string]any, error) {
	all, err := s.store.List(nsInstances, "")
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(all))
	for _, v := range all {
		var inst instance
		if json.Unmarshal(v, &inst) != nil {
			continue
		}
		engine := inst.Engine
		if engine == "" {
			engine = inst.DatabaseVersion
		}
		out = append(out, map[string]any{
			"name":     inst.Name,
			"engine":   engine,
			"port":     inst.Port,
			"host":     inst.Host,
			"database": inst.Database,
			"state":    inst.State,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := out[i]["name"].(string)
		b, _ := out[j]["name"].(string)
		return a < b
	})
	return out, nil
}

// ConsoleDatabases lists the databases of one instance, ascending by name,
// for the console page. An unknown instance errors with status 404.
func (s *Service) ConsoleDatabases(instance string) ([]map[string]any, error) {
	if !s.instanceExists(s.project, instance) {
		return nil, consoleErr(http.StatusNotFound, fmt.Sprintf("instance %q not found", instance))
	}
	prefix := fmt.Sprintf("projects/%s/instances/%s/databases/", s.project, instance)
	all, err := s.store.List(nsDatabases, prefix)
	if err != nil {
		return nil, storeErr(err)
	}
	items := make([]Database, 0, len(all))
	for _, v := range all {
		var db Database
		if json.Unmarshal(v, &db) == nil {
			items = append(items, db)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	out := make([]map[string]any, 0, len(items))
	for _, db := range items {
		out = append(out, map[string]any{
			"name":      db.Name,
			"charset":   db.Charset,
			"collation": db.Collation,
		})
	}
	return out, nil
}

// ConsoleBackupRuns lists the backup runs of one instance, newest first
// (enqueuedTime descending, id descending numeric tie-break), for the
// console page. An unknown instance errors with status 404.
func (s *Service) ConsoleBackupRuns(instance string) ([]map[string]any, error) {
	if !s.instanceExists(s.project, instance) {
		return nil, consoleErr(http.StatusNotFound, fmt.Sprintf("instance %q not found", instance))
	}
	prefix := fmt.Sprintf("projects/%s/instances/%s/backupRuns/", s.project, instance)
	all, err := s.store.List(nsBackupRuns, prefix)
	if err != nil {
		return nil, storeErr(err)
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
	out := make([]map[string]any, 0, len(items))
	for _, run := range items {
		out = append(out, map[string]any{
			"id":              run.ID,
			"type":            run.Type,
			"status":          run.Status,
			"description":     run.Description,
			"databaseVersion": run.DatabaseVersion,
			"enqueuedTime":    run.EnqueuedTime,
			"startTime":       run.StartTime,
			"endTime":         run.EndTime,
		})
	}
	return out, nil
}
