package workflows

import (
	"fmt"
	"net/http"
	"strings"

	"gopkg.in/yaml.v3"
)

const maxSteps = 100000

// httpStatusError marks a non-2xx HTTP response; the execution layer
// detects it with errors.As.
type httpStatusError struct {
	status  int
	message string
}

func (e *httpStatusError) Error() string { return e.message }

// Run evaluates the workflow YAML source against the argument. client is
// caller-owned; the result is the `return:` value, or nil when the program
// ends without return.
func Run(source []byte, argument any, client *http.Client) (result any, err error) {
	var root yaml.Node
	if err := yaml.Unmarshal(source, &root); err != nil {
		return nil, fmt.Errorf("workflow parse failed: %w", err)
	}
	prog, err := parseProgram(&root)
	if err != nil {
		return nil, err
	}
	vars := map[string]any{}
	if err := bindParams(prog, argument, vars); err != nil {
		return nil, err
	}
	st := &stepState{vars: vars, client: client}
	return runSteps(prog.main.steps, st)
}

type program struct {
	main *routine
}

type routine struct {
	params []string
	steps  []step
}

type step struct {
	name string
	body any
}

func parseProgram(root *yaml.Node) (*program, error) {
	if root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return nil, fmt.Errorf("workflow parse failed: empty document")
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("workflow parse failed: top level must be a mapping")
	}
	prog := &program{}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		key, val := doc.Content[i], doc.Content[i+1]
		if key.Value == "main" {
			r, err := parseRoutine(val)
			if err != nil {
				return nil, err
			}
			prog.main = r
		}
	}
	if prog.main == nil {
		return nil, fmt.Errorf("workflow has no main routine")
	}
	return prog, nil
}

func parseRoutine(node *yaml.Node) (*routine, error) {
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("main must be a mapping")
	}
	r := &routine{}
	sawSteps := false
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, val := node.Content[i], node.Content[i+1]
		switch key.Value {
		case "params":
			names, err := parseParams(val)
			if err != nil {
				return nil, err
			}
			r.params = names
		case "steps":
			steps, err := parseSteps(val)
			if err != nil {
				return nil, err
			}
			r.steps = steps
			sawSteps = true
		default:
			return nil, fmt.Errorf("unsupported routine key: %s", key.Value)
		}
	}
	if !sawSteps {
		return nil, fmt.Errorf("main has no steps list")
	}
	return r, nil
}

func parseParams(node *yaml.Node) ([]string, error) {
	if node.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("params must be a list")
	}
	names := make([]string, 0, len(node.Content))
	for _, item := range node.Content {
		if item.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("params entries must be names")
		}
		names = append(names, item.Value)
	}
	return names, nil
}

func parseSteps(node *yaml.Node) ([]step, error) {
	if node.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("steps must be a list")
	}
	steps := make([]step, 0, len(node.Content))
	for _, item := range node.Content {
		if item.Kind != yaml.MappingNode || len(item.Content) < 2 {
			return nil, fmt.Errorf("step must be a one-key mapping")
		}
		s := step{name: item.Content[0].Value, body: decodeValue(item.Content[1])}
		if s.name == "" {
			return nil, fmt.Errorf("step must be a one-key mapping")
		}
		steps = append(steps, s)
	}
	return steps, nil
}

func decodeValue(node *yaml.Node) any {
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) > 0 {
			return decodeValue(node.Content[0])
		}
	case yaml.MappingNode:
		out := make(map[string]any, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			out[node.Content[i].Value] = decodeValue(node.Content[i+1])
		}
		return out
	case yaml.SequenceNode:
		out := make([]any, 0, len(node.Content))
		for _, item := range node.Content {
			out = append(out, decodeValue(item))
		}
		return out
	case yaml.ScalarNode:
		return scalarValue(node)
	}
	return nil
}

func scalarValue(node *yaml.Node) any {
	switch node.Tag {
	case "!!int":
		var i int64
		if node.Decode(&i) == nil {
			return float64(i)
		}
		return node.Value
	case "!!float":
		var f float64
		if node.Decode(&f) == nil {
			return f
		}
		return node.Value
	case "!!bool":
		return node.Value == "true" || node.Value == "True" || node.Value == "TRUE"
	case "!!null":
		return nil
	default:
		return node.Value
	}
}

// one name binds the whole argument; multiple names bind argument[name].
func bindParams(p *program, argument any, vars map[string]any) error {
	switch len(p.main.params) {
	case 0:
		return nil
	case 1:
		vars[p.main.params[0]] = argument
		return nil
	}
	argMap, ok := argument.(map[string]any)
	if !ok && argument != nil {
		return fmt.Errorf("execution argument must be an object for params %v", p.main.params)
	}
	for _, name := range p.main.params {
		vars[name] = argMap[name]
	}
	return nil
}

type stepState struct {
	vars   map[string]any
	client *http.Client
	steps  int
}

func runSteps(steps []step, st *stepState) (any, error) {
	for _, s := range steps {
		st.steps++
		if st.steps > maxSteps {
			return nil, fmt.Errorf("step cap %d exceeded", maxSteps)
		}
		res, done, err := runStep(s, st)
		if err != nil {
			return nil, err
		}
		if done {
			return res, nil
		}
	}
	return nil, nil
}

// done reports that the run produced a return value. The construct is the
// step body's single key; the step label itself is free-form.
func runStep(s step, st *stepState) (any, bool, error) {
	body, ok := s.body.(map[string]any)
	if !ok {
		body = map[string]any{}
	}
	construct := s.name
	found := false
	for _, k := range []string{"assign", "switch", "for", "call", "return"} {
		if _, known := body[k]; known {
			construct = k
			found = true
			break
		}
	}
	if !found && len(body) == 1 {
		for k := range body {
			construct = k
		}
	}
	switch construct {
	case "assign":
		if err := runAssign(body["assign"], st); err != nil {
			return nil, false, err
		}
		return nil, false, nil
	case "switch":
		return runSwitch(body["switch"], st)
	case "for":
		return runFor(body["for"], st)
	case "call":
		if err := runCall(body, st); err != nil {
			return nil, false, err
		}
		return nil, false, nil
	case "return":
		v, err := evalBody(s.body, st)
		if err != nil {
			return nil, false, err
		}
		return v, true, nil
	default:
		if isUnsupportedConstruct(construct) {
			return nil, false, fmt.Errorf("unsupported construct: %s", construct)
		}
		return nil, false, fmt.Errorf("unsupported step: %s", construct)
	}
}

func isUnsupportedConstruct(name string) bool {
	switch name {
	case "parallel", "try", "retry", "except", "raise", "next":
		return true
	}
	return strings.HasPrefix(name, "sys.") || strings.HasPrefix(name, "googleapis.")
}
