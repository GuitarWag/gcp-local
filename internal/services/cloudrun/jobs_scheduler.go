package cloudrun

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"syscall"
	"time"
)

// Per-execution scheduler. One goroutine per execution owns every mutation of
// the execution, its tasks and the job reference, so record state is only ever
// rewritten by one writer at a time. Cancel requests set an in-memory flag on
// the scheduler and wake it; all durable state lives in the store.
type executorScheduler struct {
	execName  string
	notify    chan struct{}
	mu        sync.Mutex
	cancelled bool
}

var (
	jobsSchedMu      sync.Mutex
	jobsSched        = map[string]*executorScheduler{}
	jobsRecoveryOnce sync.Once
	jobsJobMu        sync.Mutex
)

func (s *Service) registerExecutorScheduler(sched *executorScheduler) {
	jobsSchedMu.Lock()
	jobsSched[sched.execName] = sched
	jobsSchedMu.Unlock()
}

func (s *Service) unregisterExecutorScheduler(execName string) {
	jobsSchedMu.Lock()
	delete(jobsSched, execName)
	jobsSchedMu.Unlock()
}

func (s *Service) lookupExecutorScheduler(execName string) *executorScheduler {
	jobsSchedMu.Lock()
	defer jobsSchedMu.Unlock()
	return jobsSched[execName]
}

// requestExecutorCancel flips the cancel flag and wakes the scheduler.
func (s *Service) requestExecutorCancel(execName string) {
	sched := s.lookupExecutorScheduler(execName)
	if sched == nil {
		return
	}
	sched.mu.Lock()
	sched.cancelled = true
	sched.mu.Unlock()
	select {
	case sched.notify <- struct{}{}:
	default:
	}
}

func (s *Service) startExecutor(rec *executionRecord) {
	sched := &executorScheduler{
		execName: rec.Name,
		notify:   make(chan struct{}, 1),
	}
	s.registerExecutorScheduler(sched)
	go s.runExecution(rec.Name)
}

// attemptResult carries one finished subprocess back to the scheduler.
type attemptResult struct {
	taskName string
	outcome  TaskOutcome
}

// runExecution drives an execution to its terminal state. The job record is
// only ever mutated here or by the jobs:run handler, serialized through
// jobsJobMu.
func (s *Service) runExecution(execName string) {
	defer s.unregisterExecutorScheduler(execName)

	rec := s.loadExecution(execName)
	if rec == nil {
		return
	}
	taskCount := rec.TaskCount
	if taskCount < 1 {
		taskCount = 1
	}
	results := make(chan attemptResult, taskCount+1)
	inFlight := map[string]*taskChild{}

	for {
		rec := s.loadExecution(execName)
		if rec == nil {
			return
		}
		sched := s.lookupExecutorScheduler(execName)
		cancelled := false
		if sched != nil {
			sched.mu.Lock()
			cancelled = sched.cancelled
			sched.mu.Unlock()
		}
		if cancelled {
			s.cancelExecution(rec, inFlight)
			s.finishExecution(execName, true)
			return
		}

		tasks := s.loadTasksForExecution(execName)

		// start PENDING attempts while under the parallelism cap
		for i := range tasks {
			if len(inFlight) >= rec.Parallelism {
				break
			}
			t := &tasks[i]
			if taskStatus(t) != "pending" {
				continue
			}
			s.spawnAttempt(rec, t, inFlight, results)
		}

		if len(inFlight) > 0 {
			now := time.Now().UTC()
			if rec.StartTime == nil {
				rec.StartTime = &now
				rec.Conditions = []jobCondition{{Type: jobConditionType, State: jobCondReconciling, LastTransitionTime: now}}
			}
			rec.RunningCount = len(inFlight)
			rec.UpdateTime = now
			_ = s.storeExecution(rec)
		}

		if len(inFlight) == 0 {
			// Any PENDING task was just re-queued after a synchronous spawn
			// failure — retry it next iteration. Otherwise the execution is
			// done.
			hasPending := false
			for i := range tasks {
				if taskStatus(&tasks[i]) == "pending" {
					hasPending = true
					break
				}
			}
			if hasPending {
				continue
			}
			s.finishExecution(execName, false)
			return
		}

		select {
		case res := <-results:
			s.handleAttemptResult(rec, res, inFlight)
		case <-sched.notify:
		}
	}
}

// cancelExecution kills in-flight children and marks every non-terminal task
// CANCELLED. Finished tasks are left as they are.
func (s *Service) cancelExecution(rec *executionRecord, inFlight map[string]*taskChild) {
	names := make([]string, 0, len(inFlight))
	for name := range inFlight {
		names = append(names, name)
	}
	if len(names) > 0 {
		s.runner.StopTasks(names...)
	}
	now := time.Now().UTC()
	tasks := s.loadTasksForExecution(rec.Name)
	for i := range tasks {
		t := &tasks[i]
		if isTerminalTask(t) {
			continue
		}
		t.Conditions = nil
		t.CompletionTime = &now
		t.UpdateTime = now
		_ = s.storeTask(t)
	}
}

// finishExecution marks the execution terminal, updates its job and completes
// every in-flight jobs:run / executions:cancel operation for it.
func (s *Service) finishExecution(execName string, cancelled bool) {
	rec := s.loadExecution(execName)
	if rec == nil {
		return
	}
	tasks := s.loadTasksForExecution(execName)
	now := time.Now().UTC()
	_, sc, f, ca, rt := taskCountOf(tasks)

	status := jobStatusSucceeded
	if cancelled {
		status = jobStatusCancelled
	} else if f > 0 {
		status = jobStatusFailed
	}
	rec.UpdateTime = now
	rec.RunningCount = 0
	rec.SucceededCount = sc
	rec.FailedCount = f
	rec.CancelledCount = ca
	rec.RetriedCount = rt
	rec.CompletionTime = &now
	if status == jobStatusCancelled {
		rec.Conditions = nil
	} else if status == jobStatusFailed {
		rec.Conditions = []jobCondition{{Type: jobConditionType, State: jobCondFailed, LastTransitionTime: now}}
	} else {
		rec.Conditions = []jobCondition{{Type: jobConditionType, State: jobCondSucceeded, LastTransitionTime: now}}
	}
	_ = s.storeExecution(rec)

	jobsJobMu.Lock()
	job := s.loadJob(rec.Job)
	if job != nil {
		job.LatestCreatedExecution = &executionReference{
			Name:             rec.Name,
			CompletionStatus: status,
			CreateTime:       rec.CreateTime,
			CompletionTime:   &now,
		}
		job.UpdateTime = now
		_ = s.storeJob(job)
	}
	jobsJobMu.Unlock()

	s.completeExecutionOps(rec)
}

// completeExecutionOps fills every pending jobs-operation record targeting the
// named execution with the execution's terminal view, as both metadata and response.
func (s *Service) completeExecutionOps(rec *executionRecord) {
	execView := executionView(rec)
	meta := map[string]any{}
	for k, v := range execView {
		meta[k] = v
	}
	meta["@type"] = jobsExecutionResponseType
	resp := map[string]any{}
	for k, v := range execView {
		resp[k] = v
	}
	resp["@type"] = jobsExecutionResponseType
	for _, op := range s.findJobsOperationsByTarget(rec.Name) {
		if op.Done {
			continue
		}
		metaCopy := map[string]any{}
		for k, v := range meta {
			metaCopy[k] = v
		}
		op.Metadata = &metaCopy
		respCopy := map[string]any{}
		for k, v := range resp {
			respCopy[k] = v
		}
		op.Response = &respCopy
		op.Done = true
		_ = s.storeJobsOperation(&op)
	}
}

// handleAttemptResult applies one finished subprocess to its task: success,
// failure, or a retry while retries remain. It persists the task and recounts
// the execution.
func (s *Service) handleAttemptResult(rec *executionRecord, res attemptResult, inFlight map[string]*taskChild) {
	delete(inFlight, res.taskName)
	task := s.loadTask(res.taskName)
	if task == nil {
		return
	}
	now := time.Now().UTC()
	out := res.outcome
	signaled := out.TermSignal != nil
	failed := out.TimedOut || signaled || out.ExitCode != 0

	result := &taskAttemptResult{}
	if signaled {
		sig := 9
		if st, ok := out.TermSignal.(syscall.Signal); ok {
			sig = int(st)
		}
		result.TermSignal = &sig
	} else {
		code := out.ExitCode
		result.ExitCode = &code
	}
	task.LastAttemptResult = result

	if failed && task.Retried < task.MaxRetries {
		task.Retried++
		task.Conditions = []jobCondition{{Type: jobConditionType, State: jobCondPending, LastTransitionTime: now}}
		task.StartTime = nil
		task.CompletionTime = nil
		task.UpdateTime = now
		_ = s.storeTask(task)
	} else if failed {
		task.Conditions = []jobCondition{{Type: jobConditionType, State: jobCondFailed, LastTransitionTime: now}}
		task.CompletionTime = &now
		task.UpdateTime = now
		_ = s.storeTask(task)
	} else {
		task.Conditions = []jobCondition{{Type: jobConditionType, State: jobCondSucceeded, LastTransitionTime: now}}
		task.CompletionTime = &now
		task.UpdateTime = now
		_ = s.storeTask(task)
	}

	rec = s.loadExecution(rec.Name)
	if rec == nil {
		return
	}
	tasks := s.loadTasksForExecution(rec.Name)
	r, sc, f, ca, rt := taskCountOf(tasks)
	rec.RunningCount = r
	rec.SucceededCount = sc
	rec.FailedCount = f
	rec.CancelledCount = ca
	rec.RetriedCount = rt
	rec.UpdateTime = now
	_ = s.storeExecution(rec)
}

// spawnAttempt spawns one subprocess for the task and registers it. On any
// spawn failure the task is marked failed (retried if retries remain).
func (s *Service) spawnAttempt(rec *executionRecord, t *taskRecord, inFlight map[string]*taskChild, results chan<- attemptResult) {
	container, ok := taskContainer(rec.Template)
	if !ok {
		s.failTaskRecord(t, fmt.Sprintf("job %s has no container", t.Name))
		return
	}
	command := containerArgv(container)
	if len(command) == 0 {
		s.failTaskRecord(t, "container has no command")
		return
	}
	env := containerEnv(container)
	jobID := displayJobID(rec.Job)
	child, err := s.runner.SpawnTaskAttempt(t.Name, jobID, command, env)
	if err != nil {
		s.failTaskRecord(t, err.Error())
		return
	}
	timeout, err := time.ParseDuration(t.Timeout)
	if err != nil || timeout <= 0 {
		timeout = 600 * time.Second
	}
	now := time.Now().UTC()
	t.Conditions = []jobCondition{{Type: jobConditionType, State: jobCondReconciling, LastTransitionTime: now}}
	t.StartTime = &now
	t.UpdateTime = now
	inFlight[t.Name] = child
	_ = s.storeTask(t)
	go func() {
		out := s.runner.WaitTaskAttempt(child, timeout)
		results <- attemptResult{taskName: t.Name, outcome: out}
	}()
}

// failTaskRecord marks a task failed without an attempt outcome. It is used
// when the task cannot be spawned at all.
func (s *Service) failTaskRecord(t *taskRecord, reason string) {
	now := time.Now().UTC()
	if t.Retried < t.MaxRetries {
		t.Retried++
		t.Conditions = []jobCondition{{Type: jobConditionType, State: jobCondPending, LastTransitionTime: now}}
		t.StartTime = nil
		t.CompletionTime = nil
		t.LastAttemptResult = nil
		t.UpdateTime = now
		_ = s.storeTask(t)
		return
	}
	t.Conditions = []jobCondition{{Type: jobConditionType, State: jobCondFailed, Message: reason, LastTransitionTime: now}}
	t.CompletionTime = &now
	t.UpdateTime = now
	t.LastAttemptResult = nil
	_ = s.storeTask(t)
}

// recoverJobs marks any non-terminal execution FAILED, completes its ops and
// updates the job — the restart path. It is idempotent and runs once per
// process on the first jobs/operations request.
func (s *Service) recoverJobs() {
	jobsRecoveryOnce.Do(func() {
		raw, _ := s.store.List(nsJobExecutions, "projects/")
		orphans := []executionRecord{}
		for _, v := range raw {
			var rec executionRecord
			if json.Unmarshal(v, &rec) != nil {
				continue
			}
			if isTerminalExecution(&rec) {
				continue
			}
			orphans = append(orphans, rec)
		}
		// Oldest first: the newest orphan for a job is processed last and wins
		// the job's latestCreatedExecution slot.
		sort.Slice(orphans, func(i, j int) bool {
			return orphans[i].CreateTime.Before(orphans[j].CreateTime)
		})
		for i := range orphans {
			rec := orphans[i]
			s.recoverOrphanExecution(&rec)
		}
	})
}

func (s *Service) recoverOrphanExecution(rec *executionRecord) {
	tasks := s.loadTasksForExecution(rec.Name)
	now := time.Now().UTC()
	for i := range tasks {
		t := &tasks[i]
		if isTerminalTask(t) {
			continue
		}
		t.Conditions = []jobCondition{{Type: jobConditionType, State: jobCondFailed, LastTransitionTime: now}}
		t.CompletionTime = &now
		t.UpdateTime = now
		_ = s.storeTask(t)
	}

	rec = s.loadExecution(rec.Name)
	if rec == nil {
		return
	}
	tasks = s.loadTasksForExecution(rec.Name)
	_, sc, f, ca, rt := taskCountOf(tasks)
	rec.RunningCount = 0
	rec.SucceededCount = sc
	rec.FailedCount = f
	rec.CancelledCount = ca
	rec.RetriedCount = rt
	rec.UpdateTime = now
	rec.CompletionTime = &now
	rec.Conditions = []jobCondition{{Type: jobConditionType, State: jobCondFailed, LastTransitionTime: now}}
	_ = s.storeExecution(rec)

	s.completeExecutionOps(rec)

	jobsJobMu.Lock()
	job := s.loadJob(rec.Job)
	if job != nil {
		job.LatestCreatedExecution = &executionReference{
			Name:             rec.Name,
			CompletionStatus: jobStatusFailed,
			CreateTime:       rec.CreateTime,
			CompletionTime:   &now,
		}
		job.UpdateTime = now
		_ = s.storeJob(job)
	}
	jobsJobMu.Unlock()
}
