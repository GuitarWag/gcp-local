package cloudrun

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"time"
)

// Cloud Run jobs: state namespaces and record types. Records live in the same
// store the services use, keyed by full resource name.
const (
	nsJobs          = "cloudrun/jobs"
	nsJobExecutions = "cloudrun/jobs/executions"
	nsJobTasks      = "cloudrun/jobs/tasks"
	nsJobOperations = "cloudrun/jobs/operations"

	segJobs = "jobs"

	jobDefaultTaskCount  = 1
	jobDefaultMaxRetries = 3
	jobDefaultTimeout    = "600s"
)

const (
	jobsMetadataType          = "type.googleapis.com/google.cloud.run.v2.OperationMetadata"
	jobsJobResponseType       = "type.googleapis.com/google.cloud.run.v2.Job"
	jobsExecutionResponseType = "type.googleapis.com/google.cloud.run.v2.Execution"
)

const (
	jobStatusRunning   = "EXECUTION_RUNNING"
	jobStatusSucceeded = "EXECUTION_SUCCEEDED"
	jobStatusFailed    = "EXECUTION_FAILED"
	jobStatusCancelled = "EXECUTION_CANCELLED"

	jobCondPending     = "CONDITION_PENDING"
	jobCondReconciling = "CONDITION_RECONCILING"
	jobCondSucceeded   = "CONDITION_SUCCEEDED"
	jobCondFailed      = "CONDITION_FAILED"
	jobConditionType   = "Ready"
)

const (
	jobVerbCreate = "CREATE"
	jobVerbUpdate = "UPDATE"
	jobVerbDelete = "DELETE"
	jobVerbRun    = "RUN"
	jobVerbCancel = "CANCEL"
)

// jobRecord is the stored Job. Output-only fields the emulator does not track
// (terminalCondition, conditions, reconciling, observedGeneration, creator,
// satisfyPzs, etag) are omitted.
type jobRecord struct {
	Name                   string              `json:"name"`
	UID                    string              `json:"uid,omitempty"`
	Generation             int64               `json:"generation"`
	CreateTime             time.Time           `json:"createTime"`
	UpdateTime             time.Time           `json:"updateTime"`
	ExecutionCount         int                 `json:"executionCount"`
	LatestCreatedExecution *executionReference `json:"latestCreatedExecution,omitempty"`
	Template               *jobTemplate        `json:"template"`
}

// executionReference is the Job's latestCreatedExecution reference.
type executionReference struct {
	Name             string     `json:"name"`
	CompletionStatus string     `json:"completionStatus,omitempty"`
	CreateTime       time.Time  `json:"createTime,omitempty"`
	CompletionTime   *time.Time `json:"completionTime,omitempty"`
}

// jobTemplate is the real ExecutionTemplate: taskCount/parallelism plus the
// nested TaskTemplate.
type jobTemplate struct {
	TaskCount      int           `json:"taskCount"`
	Parallelism    int           `json:"parallelism,omitempty"`
	DelayExecution bool          `json:"delayExecution,omitempty"`
	Template       *taskTemplate `json:"template"`
}

// taskTemplate is the real TaskTemplate: timeout (google-duration), maxRetries
// (optional, default 3) and one container carrying the fixture.
type taskTemplate struct {
	Timeout    string         `json:"timeout,omitempty"`
	MaxRetries int            `json:"maxRetries,omitempty"`
	Containers []jobContainer `json:"containers"`
}

// jobContainer carries the fixture. The image is ignored — no container pulls.
type jobContainer struct {
	Name    string      `json:"name,omitempty"`
	Image   string      `json:"image,omitempty"`
	Command []string    `json:"command,omitempty"`
	Args    []string    `json:"args,omitempty"`
	Env     []jobEnvVar `json:"env,omitempty"`
}

type jobEnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// jobTemplateInput is the wire shape of the template from create/patch bodies.
// Pointer fields distinguish "absent" from zero values on create and patch.
type jobTemplateInput struct {
	TaskCount      *int               `json:"taskCount"`
	Parallelism    *int               `json:"parallelism"`
	DelayExecution *bool              `json:"delayExecution"`
	Template       *taskTemplateInput `json:"template"`
}

type taskTemplateInput struct {
	Timeout    *string         `json:"timeout"`
	MaxRetries *int            `json:"maxRetries"`
	Containers *[]jobContainer `json:"containers"`
}

// normalizeTemplate resolves defaults, validates, and copies the template.
// It returns the normalized template or a message describing the problem.
func normalizeTemplate(raw *jobTemplateInput) (*jobTemplate, string) {
	if raw == nil {
		return nil, "template is required"
	}
	if raw.Template == nil {
		return nil, "task template is required"
	}
	taskCount := jobDefaultTaskCount
	if raw.TaskCount != nil {
		taskCount = *raw.TaskCount
		if taskCount < 1 {
			return nil, "taskCount must be at least 1"
		}
	}
	parallelism := taskCount
	if raw.Parallelism != nil && *raw.Parallelism > 0 {
		parallelism = *raw.Parallelism
	}
	if parallelism < 1 {
		return nil, "parallelism must be at least 1"
	}
	in := raw.Template
	tmpl := &taskTemplate{Containers: make([]jobContainer, 0)}
	if in.Timeout != nil && *in.Timeout != "" {
		tmpl.Timeout = *in.Timeout
	} else {
		tmpl.Timeout = jobDefaultTimeout
	}
	if _, err := time.ParseDuration(tmpl.Timeout); err != nil {
		return nil, fmt.Sprintf("invalid timeout %q", tmpl.Timeout)
	}
	if in.MaxRetries != nil {
		tmpl.MaxRetries = *in.MaxRetries
	} else {
		tmpl.MaxRetries = jobDefaultMaxRetries
	}
	if tmpl.MaxRetries < 0 {
		return nil, "maxRetries must be non-negative"
	}
	if in.Containers == nil || len(*in.Containers) == 0 {
		return nil, "at least one container is required"
	}
	if len(*in.Containers) > 1 {
		return nil, "at most one container is supported"
	}
	tmpl.Containers = make([]jobContainer, 1)
	src := (*in.Containers)[0]
	tmpl.Containers[0] = jobContainer{
		Name:    src.Name,
		Image:   src.Image,
		Command: append([]string(nil), src.Command...),
		Args:    append([]string(nil), src.Args...),
		Env:     append([]jobEnvVar(nil), src.Env...),
	}
	delayExecution := false
	if raw.DelayExecution != nil {
		delayExecution = *raw.DelayExecution
	}
	return &jobTemplate{
		TaskCount:      taskCount,
		Parallelism:    parallelism,
		DelayExecution: delayExecution,
		Template:       tmpl,
	}, ""
}

// resolveEffectiveTemplate copies the template with an optional timeout
// override. The effective timeout is used per attempt.
func resolveEffectiveTemplate(tmpl *taskTemplate, timeoutOverride string) (*taskTemplate, string) {
	out := *tmpl
	out.Containers = make([]jobContainer, len(tmpl.Containers))
	copy(out.Containers, tmpl.Containers)
	if timeoutOverride != "" {
		if _, err := time.ParseDuration(timeoutOverride); err != nil {
			return nil, fmt.Sprintf("invalid override timeout %q", timeoutOverride)
		}
		out.Timeout = timeoutOverride
	}
	return &out, ""
}

func taskContainer(tmpl *taskTemplate) (jobContainer, bool) {
	if tmpl == nil || len(tmpl.Containers) == 0 {
		return jobContainer{}, false
	}
	return tmpl.Containers[0], true
}

func containerEnv(c jobContainer) map[string]string {
	env := map[string]string{}
	for _, v := range c.Env {
		env[v.Name] = v.Value
	}
	return env
}

func containerArgv(c jobContainer) []string {
	argv := make([]string, 0, len(c.Command)+len(c.Args))
	argv = append(argv, c.Command...)
	argv = append(argv, c.Args...)
	return argv
}

var jobIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}$`)

func validJobID(id string) bool {
	return jobIDPattern.MatchString(id)
}

func jobName(project, loc, id string) string {
	return fmt.Sprintf("projects/%s/locations/%s/jobs/%s", project, loc, id)
}

func executionName(project, loc, jobID, execID string) string {
	return fmt.Sprintf("projects/%s/locations/%s/jobs/%s/executions/%s", project, loc, jobID, execID)
}

func taskName(project, loc, jobID, execID, taskID string) string {
	return fmt.Sprintf("projects/%s/locations/%s/jobs/%s/executions/%s/tasks/%s", project, loc, jobID, execID, taskID)
}

func jobUID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return randomHexID()
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(buf[0:4]), hex.EncodeToString(buf[4:6]),
		hex.EncodeToString(buf[6:8]), hex.EncodeToString(buf[8:10]),
		hex.EncodeToString(buf[10:]))
}

// jobView marshals the job record for the API.
func jobView(rec *jobRecord) map[string]any {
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
