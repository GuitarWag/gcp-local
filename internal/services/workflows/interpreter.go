package workflows

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"gopkg.in/yaml.v3"
)

// maxStepExecutions caps total step executions per run. The failure message
// names the cap so the runner can surface it verbatim.
const maxStepExecutions = 100000

// stepError is the error type the interpreter returns to the runner. The
// runner serialises it into error.payload: tags, message, and an optional
// HTTP status code. The code is set only for non-2xx responses.
type stepError struct {
	tags    []string
	message string
	code    *int
}

func (e *stepError) Error() string { return e.message }

// executionError builds the ExecutionError shape: an unsupported construct,
// an expression error, the step cap, a connection failure or a timeout.
func executionError(message string) *stepError {
	return &stepError{tags: []string{"ExecutionError"}, message: message}
}

// httpError builds the HttpError shape for a non-2xx final response.
func httpError(connector string, status int) *stepError {
	return &stepError{
		tags:    []string{"HttpError"},
		message: fmt.Sprintf("call: %s: non-2xx response: %d", connector, status),
		code:    intPtr(status),
	}
}

func intPtr(n int) *int { return &n }

// returnSignal carries a workflow result out of a nested block. It is not an
// error; the top-level driver unwraps it.
type returnSignal struct{ result any }

func (e *returnSignal) Error() string { return "workflow return" }

// runWorkflow evaluates the workflow source snapshot against argument with
// the shared client. It returns the workflow result (nil when no return step
// ran) and the stepError describing a failure. The wave-2 runner owns the
// client and serialises the error's tags, message and code into error.payload.
// The argument must be valid JSON; the runner validates it before calling.
func runWorkflow(source, argument string, client *http.Client) (any, error) {
	var params any
	if err := json.Unmarshal([]byte(argument), &params); err != nil {
		return nil, executionError(fmt.Sprintf("invalid argument JSON: %s", err))
	}
	steps, paramsDecl, err := parseWorkflowSteps(source)
	if err != nil {
		return nil, err
	}
	var declaredName string
	if paramsDecl != nil {
		list, ok := paramsDecl.([]any)
		if !ok || len(list) != 1 {
			return nil, executionError("invalid workflow source: 'main.params' must name one parameter")
		}
		name, ok := list[0].(string)
		if !ok || strings.TrimSpace(name) == "" {
			return nil, executionError("invalid workflow source: 'main.params' must name one parameter")
		}
		declaredName = name
	}
	if client == nil {
		client = &http.Client{}
	}
	vars := map[string]any{"main": map[string]any{"params": params}}
	if declaredName != "" {
		vars[declaredName] = params
	}
	st := &runState{
		env:    &env{vars: vars},
		client: client,
	}
	err = st.runSteps(steps)
	var sig *returnSignal
	if errors.As(err, &sig) {
		return sig.result, nil
	}
	if err != nil {
		return nil, err
	}
	return nil, nil
}

// parseWorkflowSteps validates the source and returns the top-level steps
// plus the raw 'main.params' declaration (nil when absent). Anchor rejection
// walks the raw node tree because the typed unmarshal loses the anchor
// information.
func parseWorkflowSteps(source string) ([]any, any, error) {
	var tree yaml.Node
	if err := yaml.Unmarshal([]byte(source), &tree); err != nil {
		return nil, nil, executionError(fmt.Sprintf("invalid workflow source: %s", err))
	}
	if err := rejectAnchors(&tree); err != nil {
		return nil, nil, err
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(source), &doc); err != nil {
		return nil, nil, executionError(fmt.Sprintf("invalid workflow source: %s", err))
	}
	main, ok := doc["main"]
	if !ok {
		return nil, nil, executionError("invalid workflow source: missing 'main'")
	}
	mainMap, ok := main.(map[string]any)
	if !ok {
		return nil, nil, executionError("invalid workflow source: 'main' must be a map")
	}
	steps, ok := mainMap["steps"]
	if !ok {
		return nil, nil, executionError("invalid workflow source: 'main' must have 'steps'")
	}
	list, ok := steps.([]any)
	if !ok {
		return nil, nil, executionError("invalid workflow source: 'main.steps' must be a list")
	}
	if len(list) == 0 {
		return nil, nil, executionError("invalid workflow source: 'main.steps' must not be empty")
	}
	return list, mainMap["params"], nil
}

// rejectAnchors fails the execution when the document uses YAML anchors or
// aliases, which the interpreter does not support.
func rejectAnchors(node *yaml.Node) error {
	if node.Anchor != "" || node.Alias != nil {
		return executionError("unsupported construct: YAML anchors")
	}
	for _, child := range node.Content {
		if err := rejectAnchors(child); err != nil {
			return err
		}
	}
	return nil
}

type runState struct {
	env       *env
	client    *http.Client
	stepCount int
}

func (st *runState) runSteps(steps []any) error {
	for _, raw := range steps {
		if err := st.execStep(raw); err != nil {
			return err
		}
	}
	return nil
}

func (st *runState) execStep(raw any) error {
	st.stepCount++
	if st.stepCount > maxStepExecutions {
		return executionError(fmt.Sprintf("step execution cap exceeded (%d)", maxStepExecutions))
	}
	step, ok := raw.(map[string]any)
	if !ok || len(step) != 1 {
		return executionError("step must be a one-key map")
	}
	name := ""
	var body any
	for k, v := range step {
		name, body = k, v
	}
	bodyMap, ok := body.(map[string]any)
	if !ok || len(bodyMap) == 0 {
		return executionError(fmt.Sprintf("step %s: expected a construct body", name))
	}
	construct := ""
	var payload any
	auxs := map[string]bool{}
	for k, v := range bodyMap {
		switch k {
		case keyAssign, keySwitch, keyFor, keyCall, keyReturn, keySteps:
			if construct != "" {
				return executionError(fmt.Sprintf("step %s: expected a single construct body", name))
			}
			construct, payload = k, v
		case keyArgs, keyResult:
			auxs[k] = true
		default:
			return executionError(fmt.Sprintf("unsupported construct: %s", k))
		}
	}
	if construct == "" {
		if auxs[keyResult] {
			return executionError("unsupported construct: result")
		}
		if auxs[keyArgs] {
			return executionError("unsupported construct: args")
		}
		return executionError(fmt.Sprintf("step %s: expected a construct", name))
	}
	if construct != keyCall && (auxs[keyArgs] || auxs[keyResult]) {
		if auxs[keyResult] {
			return executionError("unsupported construct: result")
		}
		return executionError("unsupported construct: args")
	}
	switch construct {
	case keyAssign:
		return st.evalAssign(payload)
	case keySwitch:
		return st.evalSwitch(payload)
	case keyFor:
		return st.evalFor(payload)
	case keyCall:
		return st.evalCall(bodyMap)
	case keyReturn:
		return st.evalReturn(payload)
	case keySteps:
		return st.evalStepsBlock(payload)
	}
	return executionError(fmt.Sprintf("unsupported construct: %s", construct))
}

func (st *runState) evalStepsBlock(payload any) error {
	list, ok := payload.([]any)
	if !ok {
		return executionError("steps must be a list")
	}
	return st.runSteps(list)
}
