package cloudrun

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// jobsExecutions routes the /jobs/{job}/executions subtree and the
// /jobs/{job}/executions/{exec}/tasks subtree.
func (s *Service) jobsExecutions(w http.ResponseWriter, r *http.Request, project, loc string, parts []string) bool {
	jobID := parts[5]
	if len(parts) == 7 {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.jobsExecutionsList(w, r, project, loc, jobID)
		return true
	}
	if len(parts) == 8 {
		head := parts[7]
		if i := strings.Index(head, ":"); i >= 0 {
			id, verb := head[:i], head[i+1:]
			if verb == "cancel" && r.Method == http.MethodPost {
				s.jobsExecutionCancel(w, project, loc, jobID, id)
				return true
			}
			return false
		}
		switch r.Method {
		case http.MethodGet:
			s.jobsExecutionGet(w, project, loc, jobID, parts[7])
		case http.MethodDelete:
			s.jobsExecutionDelete(w, project, loc, jobID, parts[7])
		default:
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		return true
	}
	if len(parts) == 9 && parts[8] == "tasks" {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.jobsTasksList(w, r, project, loc, jobID, parts[7])
		return true
	}
	if len(parts) == 10 && parts[8] == "tasks" {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.jobsTaskGet(w, project, loc, jobID, parts[7], parts[9])
		return true
	}
	return false
}

// jobsExecutionsList serves executions for a job, newest first.
func (s *Service) jobsExecutionsList(w http.ResponseWriter, r *http.Request, project, loc, jobID string) {
	if s.loadJob(jobName(project, loc, jobID)) == nil {
		writeJobsError(w, http.StatusNotFound, 5, fmt.Sprintf("Job %s not found.", jobID))
		return
	}
	prefix := fmt.Sprintf("projects/%s/locations/%s/jobs/%s/executions/", project, loc, jobID)
	raw, _ := s.store.List(nsJobExecutions, prefix)
	items := []executionRecord{}
	for _, v := range raw {
		var rec executionRecord
		if json.Unmarshal(v, &rec) == nil {
			items = append(items, rec)
		}
	}
	sortedExecutionsDesc(items)
	offset := pageOffset(r.URL.Query().Get("pageToken"))
	pageSize := 0
	if v := r.URL.Query().Get("pageSize"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			pageSize = n
		}
	}
	show := items
	if offset >= len(show) {
		show = []executionRecord{}
	} else {
		show = items[offset:]
	}
	next := ""
	if pageSize > 0 && len(show) > pageSize {
		next = nextPage(offset + pageSize)
		show = show[:pageSize]
	}
	page := []map[string]any{}
	for i := range show {
		page = append(page, executionView(&show[i]))
	}
	body := map[string]any{"executions": page}
	if next != "" {
		body["nextPageToken"] = next
	}
	writeJSON(w, http.StatusOK, body)
}

// jobsExecutionGet serves one execution.
func (s *Service) jobsExecutionGet(w http.ResponseWriter, project, loc, jobID, execID string) {
	name := executionName(project, loc, jobID, execID)
	rec := s.loadExecution(name)
	if rec == nil {
		writeJobsError(w, http.StatusNotFound, 5, fmt.Sprintf("Execution %s not found.", execID))
		return
	}
	writeJSON(w, http.StatusOK, executionView(rec))
}

// jobsExecutionDelete stops tasks, deletes the execution's task records and
// the execution itself. Operations on the execution are retained.
func (s *Service) jobsExecutionDelete(w http.ResponseWriter, project, loc, jobID, execID string) {
	name := executionName(project, loc, jobID, execID)
	rec := s.loadExecution(name)
	if rec == nil {
		writeJobsError(w, http.StatusNotFound, 5, fmt.Sprintf("Execution %s not found.", execID))
		return
	}
	tasks := s.loadTasksForExecution(name)
	names := make([]string, 0, len(tasks))
	for _, t := range tasks {
		names = append(names, t.Name)
	}
	if len(names) > 0 {
		s.runner.StopTasks(names...)
	}
	for _, t := range tasks {
		_ = s.store.Delete(nsJobTasks, t.Name)
	}
	if err := s.store.Delete(nsJobExecutions, rec.Name); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	op := jobsOperationFor(project, loc, true, true, executionView(rec), executionView(rec), jobsExecutionResponseType)
	_ = s.putJobsOperation(&op)
	writeJSON(w, http.StatusOK, op)
}

// jobsExecutionCancel requests cancellation of a non-terminal execution and
// returns a done=false operation. The scheduler completes it at terminal.
func (s *Service) jobsExecutionCancel(w http.ResponseWriter, project, loc, jobID, execID string) {
	name := executionName(project, loc, jobID, execID)
	rec := s.loadExecution(name)
	if rec == nil {
		writeJobsError(w, http.StatusNotFound, 5, fmt.Sprintf("Execution %s not found.", execID))
		return
	}
	if isTerminalExecution(rec) {
		writeJobsError(w, http.StatusBadRequest, 9, fmt.Sprintf("Execution %s is already in terminal state %s.", execID, terminalExecution(rec)))
		return
	}
	s.requestExecutorCancel(name)
	op := jobsOperationFor(project, loc, false, false, executionView(rec), nil, jobsExecutionResponseType)
	sched := s.lookupExecutorScheduler(name)
	if sched == nil {
		// The scheduler already exited (execution terminal on write). Complete
		// the op right away so it never hangs; the execution itself stays
		// terminal.
		rec := s.loadExecution(name)
		if rec != nil {
			execView := executionView(rec)
			meta := map[string]any{}
			for k, v := range execView {
				meta[k] = v
			}
			meta["@type"] = jobsExecutionResponseType
			op.Metadata = &meta
			resp := map[string]any{}
			for k, v := range execView {
				resp[k] = v
			}
			resp["@type"] = jobsExecutionResponseType
			op.Response = &resp
			op.Done = true
		}
	}
	_ = s.putJobsOperation(&op)
	writeJSON(w, http.StatusOK, op)
}

// jobsTasksList serves the tasks of one execution, in index order.
func (s *Service) jobsTasksList(w http.ResponseWriter, r *http.Request, project, loc, jobID, execID string) {
	execName := executionName(project, loc, jobID, execID)
	if s.loadExecution(execName) == nil {
		writeJobsError(w, http.StatusNotFound, 5, fmt.Sprintf("Execution %s not found.", execID))
		return
	}
	tasks := s.loadTasksForExecution(execName)
	sortedTasksAsc(tasks)
	offset := pageOffset(r.URL.Query().Get("pageToken"))
	pageSize := 0
	if v := r.URL.Query().Get("pageSize"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			pageSize = n
		}
	}
	show := tasks
	if offset >= len(show) {
		show = []taskRecord{}
	} else {
		show = tasks[offset:]
	}
	next := ""
	if pageSize > 0 && len(show) > pageSize {
		next = nextPage(offset + pageSize)
		show = show[:pageSize]
	}
	page := []map[string]any{}
	for i := range show {
		page = append(page, taskView(&show[i]))
	}
	body := map[string]any{"tasks": page}
	if next != "" {
		body["nextPageToken"] = next
	}
	writeJSON(w, http.StatusOK, body)
}

// jobsTaskGet serves one task.
func (s *Service) jobsTaskGet(w http.ResponseWriter, project, loc, jobID, execID, taskID string) {
	name := taskName(project, loc, jobID, execID, taskID)
	rec := s.loadTask(name)
	if rec == nil {
		writeJobsError(w, http.StatusNotFound, 5, fmt.Sprintf("Task %s not found.", taskID))
		return
	}
	writeJSON(w, http.StatusOK, taskView(rec))
}
