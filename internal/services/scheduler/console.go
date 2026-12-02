package scheduler

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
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

// ConsoleJobs returns every job with its schedule and a computed
// next-fire time. Last-fire isn't currently tracked, so it's omitted.
func (s *Service) ConsoleJobs() ([]map[string]any, error) {
	all, err := s.store.List(nsJobs, "")
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	out := make([]map[string]any, 0, len(all))
	for _, v := range all {
		var j jobResource
		if json.Unmarshal(v, &j) != nil {
			continue
		}
		row := map[string]any{
			"name":     j.Name,
			"schedule": j.Schedule,
			"state":    j.State,
		}
		if j.HTTPTarget != nil {
			row["uri"] = j.HTTPTarget.URI
			row["method"] = j.HTTPTarget.HTTPMethod
		}
		if sched, err := parseSchedule(j.Schedule); err == nil {
			row["nextFire"] = sched.Next(now)
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := out[i]["name"].(string)
		b, _ := out[j]["name"].(string)
		return a < b
	})
	return out, nil
}

// ConsoleRunJob fires one job synchronously through the same fire path the
// scheduler uses, and returns the job's fire details plus the outcome.
func (s *Service) ConsoleRunJob(name string) (map[string]any, error) {
	data, err := s.store.Get(nsJobs, name)
	if errors.Is(err, state.ErrNotFound) {
		return nil, consoleErr(http.StatusNotFound, "job not found: "+name)
	}
	if err != nil {
		return nil, consoleErr(http.StatusInternalServerError, err.Error())
	}
	var j jobResource
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, consoleErr(http.StatusInternalServerError, err.Error())
	}
	if j.HTTPTarget == nil {
		return nil, consoleErr(http.StatusBadRequest, "job has no HTTP target")
	}
	firedAt := time.Now().UTC().Format(time.RFC3339)
	outcome := s.fire(j)
	return map[string]any{
		"name":    j.Name,
		"firedAt": firedAt,
		"uri":     j.HTTPTarget.URI,
		"outcome": outcome,
	}, nil
}
