package cloudrun

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Routes the jobs collection under /v2/projects/{p}/locations/{loc}/jobs.
// The operations path is claimed by the caller before this is consulted.
func (s *Service) jobsHandleV2(w http.ResponseWriter, r *http.Request, parts []string) bool {
	s.recoverJobs()
	if len(parts) == 5 {
		switch r.Method {
		case http.MethodPost:
			s.jobsCreate(w, r, parts[1], parts[3])
		case http.MethodGet:
			s.jobsList(w, r, parts[1], parts[3])
		default:
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return true
	}
	head := parts[5]
	if i := strings.Index(head, ":"); i >= 0 {
		id, verb := head[:i], head[i+1:]
		if verb == "run" && r.Method == http.MethodPost && len(parts) == 6 {
			s.jobsRun(w, r, parts[1], parts[3], id)
			return true
		}
		return false
	}
	if len(parts) == 6 {
		s.jobsItem(w, r, parts)
		return true
	}
	if len(parts) >= 7 && parts[6] == "executions" {
		return s.jobsExecutions(w, r, parts[1], parts[3], parts)
	}
	return false
}

// jobsItem routes the /jobs/{job} item path.
func (s *Service) jobsItem(w http.ResponseWriter, r *http.Request, parts []string) {
	switch r.Method {
	case http.MethodGet:
		s.jobsGet(w, r, parts)
	case http.MethodPatch:
		s.jobsPatch(w, r, parts)
	case http.MethodDelete:
		s.jobsDelete(w, r, parts)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// jobInput is the wire shape of a Job as sent by the client. The template is
// validated separately so taskCount and parallelism can surface as 400s.
type jobInput struct {
	Name                   string              `json:"name"`
	UID                    string              `json:"uid,omitempty"`
	Generation             int64               `json:"generation,omitempty"`
	CreateTime             time.Time           `json:"createTime,omitempty"`
	UpdateTime             time.Time           `json:"updateTime,omitempty"`
	ExecutionCount         int                 `json:"executionCount,omitempty"`
	LatestCreatedExecution *executionReference `json:"latestCreatedExecution,omitempty"`
	Template               *jobTemplateInput   `json:"template"`
}

func (s *Service) loadJobByParts(parts []string) *jobRecord {
	return s.loadJob(jobName(parts[1], parts[3], parts[5]))
}

// jobsCreate records a new Job (body is the Job itself) and returns an
// immediately-done operation.
func (s *Service) jobsCreate(w http.ResponseWriter, r *http.Request, project, loc string) {
	var body jobInput
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeGCPError(w, http.StatusBadRequest, 3, "invalid json")
		return
	}
	id := r.URL.Query().Get("jobId")
	if id == "" {
		id = body.Name
		if idx := strings.LastIndex(id, "/"); idx >= 0 {
			id = id[idx+1:]
		}
	}
	if id == "" {
		writeGCPError(w, http.StatusBadRequest, 3, "jobId is required")
		return
	}
	if !validJobID(id) {
		writeGCPError(w, http.StatusBadRequest, 3, "invalid jobId %q")
		return
	}
	tmpl, errMsg := normalizeTemplate(body.Template)
	if errMsg != "" {
		writeGCPError(w, http.StatusBadRequest, 3, errMsg)
		return
	}
	name := jobName(project, loc, id)
	if _, err := s.store.Get(nsJobs, name); err == nil {
		writeGCPError(w, http.StatusConflict, 6, fmt.Sprintf("Job %s already exists.", id))
		return
	}
	now := time.Now().UTC()
	rec := &jobRecord{
		Name:       name,
		UID:        jobUID(),
		Generation: 1,
		CreateTime: now,
		UpdateTime: now,
		Template:   tmpl,
	}
	if err := s.storeJob(rec); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	op := jobsOperationFor(project, loc, name, jobVerbCreate, true, true, jobView(rec), &now, jobsJobResponseType)
	_ = s.putJobsOperation(&op)
	writeJSON(w, http.StatusOK, op)
}

// jobsList serves jobs sorted by createTime descending.
func (s *Service) jobsList(w http.ResponseWriter, r *http.Request, project, loc string) {
	prefix := fmt.Sprintf("projects/%s/locations/%s/jobs/", project, loc)
	raw, _ := s.store.List(nsJobs, prefix)
	items := []jobRecord{}
	for _, v := range raw {
		var rec jobRecord
		if json.Unmarshal(v, &rec) == nil {
			items = append(items, rec)
		}
	}
	sortedJobsDesc(items)
	offset := pageOffset(r.URL.Query().Get("pageToken"))
	pageSize := 0
	if v := r.URL.Query().Get("pageSize"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			pageSize = n
		}
	}
	show := items
	if offset >= len(show) {
		show = []jobRecord{}
	} else {
		show = items[offset:]
	}
	next := ""
	if pageSize > 0 && len(show) > pageSize {
		next = nextPage(offset + pageSize)
		show = show[:pageSize]
	}
	items = show
	page := []map[string]any{}
	for i := range items {
		page = append(page, jobView(&items[i]))
	}
	body := map[string]any{"jobs": page}
	if next != "" {
		body["nextPageToken"] = next
	}
	writeJSON(w, http.StatusOK, body)
}

// jobsGet serves one job.
func (s *Service) jobsGet(w http.ResponseWriter, r *http.Request, parts []string) {
	rec := s.loadJobByParts(parts)
	if rec == nil {
		writeGCPError(w, http.StatusNotFound, 5, fmt.Sprintf("Job %s not found.", parts[5]))
		return
	}
	writeJSON(w, http.StatusOK, jobView(rec))
}

// jobsPatch updates the mutable template and bumps generation.
func (s *Service) jobsPatch(w http.ResponseWriter, r *http.Request, parts []string) {
	name := jobName(parts[1], parts[3], parts[5])
	rec := s.loadJob(name)
	if rec == nil {
		writeGCPError(w, http.StatusNotFound, 5, fmt.Sprintf("Job %s not found.", parts[5]))
		return
	}
	var body jobInput
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeGCPError(w, http.StatusBadRequest, 3, "invalid json")
		return
	}
	tmpl, errMsg := normalizeTemplate(body.Template)
	if errMsg != "" {
		writeGCPError(w, http.StatusBadRequest, 3, errMsg)
		return
	}
	now := time.Now().UTC()
	rec.Template = tmpl
	rec.Generation++
	rec.UpdateTime = now
	if err := s.storeJob(rec); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	op := jobsOperationFor(parts[1], parts[3], name, jobVerbUpdate, true, true, jobView(rec), &now, jobsJobResponseType)
	_ = s.putJobsOperation(&op)
	writeJSON(w, http.StatusOK, op)
}

// jobsDelete stops children, deletes executions and tasks, then the job.
func (s *Service) jobsDelete(w http.ResponseWriter, r *http.Request, parts []string) {
	name := jobName(parts[1], parts[3], parts[5])
	rec := s.loadJob(name)
	if rec == nil {
		writeGCPError(w, http.StatusNotFound, 5, fmt.Sprintf("Job %s not found.", parts[5]))
		return
	}
	jobsJobMu.Lock()
	_ = s.deleteJobLocked(rec)
	jobsJobMu.Unlock()
	now := time.Now().UTC()
	op := jobsOperationFor(parts[1], parts[3], name, jobVerbDelete, true, true, jobView(rec), &now, jobsJobResponseType)
	_ = s.putJobsOperation(&op)
	writeJSON(w, http.StatusOK, op)
}

// deleteJobLocked performs the delete under jobsJobMu.
func (s *Service) deleteJobLocked(rec *jobRecord) error {
	prefix := rec.Name + "/executions/"
	raw, _ := s.store.List(nsJobExecutions, prefix)
	var taskNames []string
	for _, v := range raw {
		var exec executionRecord
		if json.Unmarshal(v, &exec) != nil {
			continue
		}
		tasks := s.loadTasksForExecution(exec.Name)
		for _, t := range tasks {
			taskNames = append(taskNames, t.Name)
		}
	}
	if len(taskNames) > 0 {
		s.runner.StopTasks(taskNames...)
	}
	for _, v := range raw {
		var exec executionRecord
		if json.Unmarshal(v, &exec) != nil {
			continue
		}
		tasks := s.loadTasksForExecution(exec.Name)
		for _, t := range tasks {
			_ = s.store.Delete(nsJobTasks, t.Name)
		}
		_ = s.store.Delete(nsJobExecutions, exec.Name)
	}
	return s.store.Delete(nsJobs, rec.Name)
}

// jobsRun creates the execution and its tasks, and returns a done=false op.
func (s *Service) jobsRun(w http.ResponseWriter, r *http.Request, project, loc, id string) {
	name := jobName(project, loc, id)
	rec := s.loadJob(name)
	if rec == nil {
		writeGCPError(w, http.StatusNotFound, 5, fmt.Sprintf("Job %s not found.", id))
		return
	}
	var body runJobInput
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeGCPError(w, http.StatusBadRequest, 3, "invalid json")
		return
	}
	timeoutOverride := ""
	taskCountOverride := 0
	if body.Overrides != nil {
		if body.Overrides.Timeout != nil && *body.Overrides.Timeout != "" {
			timeoutOverride = *body.Overrides.Timeout
		}
		if body.Overrides.TaskCount != nil {
			taskCountOverride = *body.Overrides.TaskCount
			if taskCountOverride < 1 {
				writeGCPError(w, http.StatusBadRequest, 3, "taskCount must be at least 1")
				return
			}
		}
	}
	if timeoutOverride != "" {
		if _, err := time.ParseDuration(timeoutOverride); err != nil {
			writeGCPError(w, http.StatusBadRequest, 3, fmt.Sprintf("invalid override timeout %q", timeoutOverride))
			return
		}
	}
	if body.ValidateOnly {
		now := time.Now().UTC()
		op := jobsOperationFor(project, loc, name, jobVerbRun, true, true, jobView(rec), &now, jobsJobResponseType)
		_ = s.putJobsOperation(&op)
		writeJSON(w, http.StatusOK, op)
		return
	}
	taskCount := rec.Template.TaskCount
	if taskCountOverride > 0 {
		taskCount = taskCountOverride
	}
	effective, errMsg := resolveEffectiveTemplate(rec.Template.Template, timeoutOverride)
	if errMsg != "" {
		writeGCPError(w, http.StatusBadRequest, 3, errMsg)
		return
	}
	now := time.Now().UTC()
	execID := randomHexID()
	execName := executionName(project, loc, id, execID)
	exec := &executionRecord{
		Name:        execName,
		UID:         jobUID(),
		Generation:  1,
		Job:         rec.Name,
		TaskCount:   taskCount,
		Parallelism: rec.Template.Parallelism,
		Template:    effective,
		CreateTime:  now,
		UpdateTime:  now,
		Conditions:  []jobCondition{{Type: jobConditionType, State: jobCondPending, LastTransitionTime: now}},
	}
	for i := 0; i < taskCount; i++ {
		taskID := strconv.Itoa(i)
		task := &taskRecord{
			Name:       taskName(project, loc, id, execID, taskID),
			UID:        jobUID(),
			Generation: 1,
			Job:        rec.Name,
			Execution:  execName,
			Index:      i,
			MaxRetries: effective.MaxRetries,
			Timeout:    effective.Timeout,
			CreateTime: now,
			UpdateTime: now,
			Conditions: []jobCondition{{Type: jobConditionType, State: jobCondPending, LastTransitionTime: now}},
		}
		if err := s.storeTask(task); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := s.storeExecution(exec); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	jobsJobMu.Lock()
	rec.ExecutionCount++
	rec.LatestCreatedExecution = &executionReference{
		Name:             execName,
		CompletionStatus: jobStatusRunning,
		CreateTime:       now,
	}
	rec.UpdateTime = now
	_ = s.storeJob(rec)
	jobsJobMu.Unlock()

	op := jobsOperationFor(project, loc, execName, jobVerbRun, false, false, nil, nil, "")
	_ = s.putJobsOperation(&op)
	s.startExecutor(exec)
	writeJSON(w, http.StatusOK, op)
}

// runJobInput mirrors the RunJobRequest body.
type runJobInput struct {
	ValidateOnly bool             `json:"validateOnly"`
	Etag         string           `json:"etag"`
	Overrides    *runJobOverrides `json:"overrides"`
}

type runJobOverrides struct {
	TaskCount          *int    `json:"taskCount"`
	Timeout            *string `json:"timeout"`
	DelayExecution     *bool   `json:"delayExecution"`
	ContainerOverrides []any   `json:"containerOverrides"`
}
