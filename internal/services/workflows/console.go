package workflows

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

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

// workflowRow is the projection the console page renders. Timestamps use
// the same RFC3339 stamp the store writes.
func workflowRow(wf *Workflow) map[string]any {
	id := wf.Name
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	row := map[string]any{
		"id":           id,
		"name":         wf.Name,
		"state":        wf.State,
		"revisionId":   wf.RevisionID,
		"description":  wf.Description,
		"callLogLevel": wf.CallLogLevel,
		"createTime":   wf.CreateTime.Format(time.RFC3339Nano),
		"updateTime":   wf.UpdateTime.Format(time.RFC3339Nano),
	}
	if wf.Labels != nil {
		row["labels"] = wf.Labels
	}
	return row
}

// ConsoleWorkflows lists every workflow, newest first by createTime,
// ties broken by name — the same ordering the REST list uses.
func (s *Service) ConsoleWorkflows() ([]map[string]any, error) {
	all, err := s.store.List(NamespaceWorkflows, "projects/")
	if err != nil {
		return nil, storeErr(err)
	}
	items := make([]Workflow, 0, len(all))
	for _, v := range all {
		var wf Workflow
		if json.Unmarshal(v, &wf) == nil {
			items = append(items, wf)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].CreateTime.Equal(items[j].CreateTime) {
			return items[i].CreateTime.After(items[j].CreateTime)
		}
		return items[i].Name > items[j].Name
	})
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, workflowRow(&items[i]))
	}
	return out, nil
}

// ConsoleWorkflow returns the stored record for full resource name,
// including sourceContents.
func (s *Service) ConsoleWorkflow(name string) (map[string]any, error) {
	data, err := s.store.Get(NamespaceWorkflows, name)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return nil, consoleErr(http.StatusNotFound, "workflow not found")
		}
		return nil, storeErr(err)
	}
	var wf Workflow
	if err := json.Unmarshal(data, &wf); err != nil {
		return nil, storeErr(err)
	}
	row := workflowRow(&wf)
	row["sourceContents"] = wf.SourceContents
	return row, nil
}

// ConsoleDeleteWorkflow removes the record through the same store path
// the REST handler does.
func (s *Service) ConsoleDeleteWorkflow(name string) error {
	if _, err := s.store.Get(NamespaceWorkflows, name); err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return consoleErr(http.StatusNotFound, "workflow not found")
		}
		return storeErr(err)
	}
	if err := s.store.Delete(NamespaceWorkflows, name); err != nil {
		return storeErr(err)
	}
	return nil
}
