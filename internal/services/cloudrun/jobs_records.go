package cloudrun

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Execution and Task records and their store helpers. Records are keyed by
// full resource name in their respective namespaces.
//
// The real shapes: Execution has flat counts (succeededCount/runningCount/
// failedCount/cancelledCount/retriedCount) and a Conditions list; Task has
// an index, retried count, lastAttemptResult and conditions. CANCELLED reports
// via counts and the execution status, never via a condition.

type jobCondition struct {
	Type               string    `json:"type"`
	State              string    `json:"state"`
	Message            string    `json:"message,omitempty"`
	LastTransitionTime time.Time `json:"lastTransitionTime,omitempty"`
}

type taskAttemptResult struct {
	ExitCode   *int `json:"exitCode,omitempty"`
	TermSignal *int `json:"termSignal,omitempty"`
}

type executionRecord struct {
	Name           string         `json:"name"`
	UID            string         `json:"uid,omitempty"`
	Generation     int64          `json:"generation"`
	Job            string         `json:"job"`
	TaskCount      int            `json:"taskCount"`
	Parallelism    int            `json:"parallelism"`
	Template       *taskTemplate  `json:"template"`
	CreateTime     time.Time      `json:"createTime"`
	StartTime      *time.Time     `json:"startTime,omitempty"`
	CompletionTime *time.Time     `json:"completionTime,omitempty"`
	UpdateTime     time.Time      `json:"updateTime"`
	RunningCount   int            `json:"runningCount,omitempty"`
	SucceededCount int            `json:"succeededCount,omitempty"`
	FailedCount    int            `json:"failedCount,omitempty"`
	CancelledCount int            `json:"cancelledCount,omitempty"`
	RetriedCount   int            `json:"retriedCount,omitempty"`
	Conditions     []jobCondition `json:"conditions,omitempty"`
}

type taskRecord struct {
	Name              string             `json:"name"`
	UID               string             `json:"uid,omitempty"`
	Generation        int64              `json:"generation"`
	Job               string             `json:"job"`
	Execution         string             `json:"execution"`
	Index             int                `json:"index"`
	MaxRetries        int                `json:"maxRetries"`
	Timeout           string             `json:"timeout"`
	Retried           int                `json:"retried"`
	CreateTime        time.Time          `json:"createTime"`
	StartTime         *time.Time         `json:"startTime,omitempty"`
	CompletionTime    *time.Time         `json:"completionTime,omitempty"`
	UpdateTime        time.Time          `json:"updateTime"`
	Conditions        []jobCondition     `json:"conditions,omitempty"`
	LastAttemptResult *taskAttemptResult `json:"lastAttemptResult,omitempty"`
}

func (s *Service) loadJob(name string) *jobRecord {
	data, err := s.store.Get(nsJobs, name)
	if err != nil {
		return nil
	}
	var rec jobRecord
	if json.Unmarshal(data, &rec) != nil {
		return nil
	}
	return &rec
}

func (s *Service) storeJob(rec *jobRecord) error {
	data, _ := json.Marshal(rec)
	return s.store.Put(nsJobs, rec.Name, data)
}

func (s *Service) loadExecution(name string) *executionRecord {
	data, err := s.store.Get(nsJobExecutions, name)
	if err != nil {
		return nil
	}
	var rec executionRecord
	if json.Unmarshal(data, &rec) != nil {
		return nil
	}
	return &rec
}

func (s *Service) storeExecution(rec *executionRecord) error {
	data, _ := json.Marshal(rec)
	return s.store.Put(nsJobExecutions, rec.Name, data)
}

func (s *Service) loadTask(name string) *taskRecord {
	data, err := s.store.Get(nsJobTasks, name)
	if err != nil {
		return nil
	}
	var rec taskRecord
	if json.Unmarshal(data, &rec) != nil {
		return nil
	}
	return &rec
}

func (s *Service) storeTask(rec *taskRecord) error {
	data, _ := json.Marshal(rec)
	return s.store.Put(nsJobTasks, rec.Name, data)
}

func (s *Service) loadTasksForExecution(executionName string) []taskRecord {
	prefix := executionName + "/tasks/"
	data, _ := s.store.List(nsJobTasks, prefix)
	out := []taskRecord{}
	for _, v := range data {
		var rec taskRecord
		if json.Unmarshal(v, &rec) == nil {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out
}

// sortedJobsDesc sorts a slice of job records by createTime descending.
func sortedJobsDesc(items []jobRecord) {
	sort.Slice(items, func(i, j int) bool {
		if !items[i].CreateTime.Equal(items[j].CreateTime) {
			return items[i].CreateTime.After(items[j].CreateTime)
		}
		return items[i].Name < items[j].Name
	})
}

func sortedExecutionsDesc(items []executionRecord) {
	sort.Slice(items, func(i, j int) bool {
		if !items[i].CreateTime.Equal(items[j].CreateTime) {
			return items[i].CreateTime.After(items[j].CreateTime)
		}
		return items[i].Name < items[j].Name
	})
}

func sortedTasksAsc(items []taskRecord) {
	sort.Slice(items, func(i, j int) bool {
		return items[i].Index < items[j].Index
	})
}

// pageOffset parses an opaque page token ("offset:N").
func pageOffset(token string) int {
	if token == "" {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimPrefix(token, "offset:"))
	if err != nil {
		return 0
	}
	return n
}

// nextPage encodes the next page token; empty means no more pages.
func nextPage(offset int) string {
	if offset <= 0 {
		return ""
	}
	return "offset:" + strconv.Itoa(offset)
}

// executionView marshals the execution record for the API.
func executionView(rec *executionRecord) map[string]any {
	data, err := json.Marshal(rec)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return map[string]any{}
	}
	return out
}

// taskView marshals the task record for the API.
func taskView(rec *taskRecord) map[string]any {
	data, err := json.Marshal(rec)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return map[string]any{}
	}
	return out
}

// isTerminalTask reports whether the task is in a terminal state.
func isTerminalTask(t *taskRecord) bool {
	if t == nil {
		return false
	}
	if len(t.Conditions) == 0 {
		return true // CANCELLED
	}
	for _, c := range t.Conditions {
		if c.State == jobCondSucceeded || c.State == jobCondFailed {
			return true
		}
	}
	return false
}

// taskStatus returns "succeeded"/"failed"/"cancelled"/"running"/"pending".
func taskStatus(t *taskRecord) string {
	if t == nil {
		return "pending"
	}
	if len(t.Conditions) == 0 {
		return "cancelled"
	}
	for _, c := range t.Conditions {
		if c.State == jobCondSucceeded {
			return "succeeded"
		}
		if c.State == jobCondFailed {
			return "failed"
		}
		if c.State == jobCondReconciling {
			return "running"
		}
		if c.State == jobCondPending {
			return "pending"
		}
	}
	return "pending"
}

// terminalExecution returns the terminal status string, or "" if not terminal.
func terminalExecution(rec *executionRecord) string {
	if rec == nil {
		return ""
	}
	if rec.CompletionTime == nil {
		return ""
	}
	if len(rec.Conditions) == 0 {
		return jobStatusCancelled
	}
	for _, c := range rec.Conditions {
		if c.State == jobCondSucceeded {
			return jobStatusSucceeded
		}
		if c.State == jobCondFailed {
			return jobStatusFailed
		}
	}
	return ""
}

// isTerminalExecution reports whether the execution is finished.
func isTerminalExecution(rec *executionRecord) bool {
	return terminalExecution(rec) != ""
}

// taskCount re-derives the execution's counts from its task list.
func taskCountOf(tasks []taskRecord) (running, succeeded, failed, cancelled, retried int) {
	for _, t := range tasks {
		switch taskStatus(&t) {
		case "succeeded":
			succeeded++
		case "failed":
			failed++
		case "cancelled":
			cancelled++
		case "running":
			running++
		}
		if t.Retried > 0 {
			retried++
		}
	}
	return running, succeeded, failed, cancelled, retried
}

// displayJobID renders the id-portion of a job record name.
func displayJobID(name string) string {
	if idx := strings.LastIndex(name, "/"); idx >= 0 {
		return name[idx+1:]
	}
	return name
}
