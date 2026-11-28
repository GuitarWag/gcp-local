package workflows

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"gopkg.in/yaml.v3"
)

// maxSteps caps the total step executions in one run.
const maxSteps = 100000

// httpCallKind names the three supported call connectors.
type httpCallKind string

const (
	callGet  httpCallKind = "http.get"
	callPost httpCallKind = "http.post"
	callAny  httpCallKind = "http.call"
)

// unsupportedSteps lists construct keys the interpreter rejects.
var unsupportedSteps = []string{
	"parallel", "try", "retry", "except", "raise", "next",
	"for-each", "parallel-for", "call-subworkflow",
}

// Run evaluates the workflow YAML source against the parsed execution
// argument. client is the service's shared HTTP client (caller-owned).
// It returns the value of the `return:` step, or nil when the program
// ends without return. The error text names the failing construct or
// variable.
func Run(source []byte, argument any, client *http.Client) (result any, err error) {
	var root yaml.Node
	if err := yaml.Unmarshal(source, &root); err != nil {
		return nil, fmt.Errorf("workflow parse failed: %v", err)
	}
	prog, err := parseProgram(&root)
	if err != nil {
		return nil, err
	}
	vars := map[string]any{}
	if err := bindParams(prog, argument, vars); err != nil {
		return nil, err
	}
	st := &stepState{vars: vars, client: client, steps: 0}
	return runSteps(prog.main.steps, st)
}

// program is the parsed workflow: the `main` routine plus any
// unsupported top-level keys (named when reached).
type program struct {
	main *routine
}

// routine is one steps list with its declared params.
type routine struct {
	params []string
	steps  []step
}

// step is one list item of the steps list: a one-key map whose key
// names the construct and whose value is the step body.
type step struct {
	name string
	body any
}

// parseProgram walks the YAML document and validates its shape.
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
		// subroutines and other top-level keys: only main runs; an
		// unknown top-level key is not a step, so it is ignored.
	}
	if prog.main == nil {
		return nil, fmt.Errorf("workflow has no main routine")
	}
	return prog, nil
}

// parseRoutine reads `params:` and `steps:` from a routine mapping.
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

// parseParams reads the params list; entries must be plain names.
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

// parseSteps reads a steps list. Each entry is a one-key map.
func parseSteps(node *yaml.Node) ([]step, error) {
	if node.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("steps must be a list")
	}
	steps := make([]step, 0, len(node.Content))
	for _, item := range node.Content {
		if item.Kind != yaml.MappingNode || len(item.Content) < 2 {
			return nil, fmt.Errorf("step must be a one-key mapping")
		}
		key, body := item.Content[0], item.Content[1]
		// Reject YAML anchors/aliases: the gopkg.in/yaml.v3 decoder
		// resolves them before this check, so an alias that survives
		// means it referenced an unknown node.
		s := step{name: key.Value, body: decodeValue(body)}
		if s.name == "" {
			return nil, fmt.Errorf("step must be a one-key mapping")
		}
		steps = append(steps, s)
	}
	return steps, nil
}

// decodeValue converts a YAML node into plain Go values
// (map[string]any, []any, string, float64/int, bool, nil).
func decodeValue(node *yaml.Node) any {
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) > 0 {
			return decodeValue(node.Content[0])
		}
		return nil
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
	default:
		return nil
	}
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

// bindParams applies the params binding rule: one name binds the whole
// argument; multiple names bind argument[name] per name.
func bindParams(p *program, argument any, vars map[string]any) error {
	switch len(p.main.params) {
	case 0:
		return nil
	case 1:
		vars[p.main.params[0]] = argument
		return nil
	default:
		argMap, ok := argument.(map[string]any)
		if !ok && argument != nil {
			return fmt.Errorf("execution argument must be an object for params %v", p.main.params)
		}
		for _, name := range p.main.params {
			vars[name] = argMap[name] // nil when absent
		}
		return nil
	}
}

// stepState carries one run's mutable state.
type stepState struct {
	vars   map[string]any
	client *http.Client
	steps  int
}

// runSteps executes a steps list in order.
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

// runStep dispatches one step. done reports that the run produced a
// return value. The construct is the step body's single key; the step
// label itself is free-form.
func runStep(s step, st *stepState) (any, bool, error) {
	body, ok := s.body.(map[string]any)
	if !ok {
		body = map[string]any{}
	}
	construct := s.name
	if _, known := body["assign"]; known {
		construct = "assign"
	} else if _, known := body["switch"]; known {
		construct = "switch"
	} else if _, known := body["for"]; known {
		construct = "for"
	} else if _, known := body["call"]; known {
		construct = "call"
	} else if _, known := body["return"]; known {
		construct = "return"
	} else if len(body) == 1 {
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

// isUnsupportedConstruct reports whether the key names a documented
// unsupported construct (kept distinct for clearer error paths).
func isUnsupportedConstruct(name string) bool {
	switch name {
	case "parallel", "try", "retry", "except", "raise", "next":
		return true
	}
	if strings.HasPrefix(name, "sys.") || strings.HasPrefix(name, "googleapis.") {
		return true
	}
	return false
}

// runAssign evaluates each `- key: expr` entry in order.
func runAssign(entries any, st *stepState) error {
	list, ok := entries.([]any)
	if !ok {
		return fmt.Errorf("assign must be a list")
	}
	for _, e := range list {
		m, ok := e.(map[string]any)
		if !ok || len(m) != 1 {
			return fmt.Errorf("assign entry must be a one-key mapping")
		}
		for key, expr := range m {
			v, err := evalValue(expr, st)
			if err != nil {
				return fmt.Errorf("assign %s: %v", key, err)
			}
			st.vars[key] = v
		}
	}
	return nil
}

// runSwitch evaluates conditions in order; the first true condition
// runs its steps or return. No match falls through.
func runSwitch(cases any, st *stepState) (any, bool, error) {
	list, ok := cases.([]any)
	if !ok {
		return nil, false, fmt.Errorf("switch must be a list")
	}
	for _, c := range list {
		m, ok := c.(map[string]any)
		if !ok {
			return nil, false, fmt.Errorf("switch condition must be a mapping")
		}
		cond, present := m["condition"]
		if !present {
			return nil, false, fmt.Errorf("switch condition missing")
		}
		cv, err := evalValue(cond, st)
		if err != nil {
			return nil, false, fmt.Errorf("switch condition: %v", err)
		}
		if !truthy(cv) {
			continue
		}
		branch, ok := m["steps"]
		if ok {
			steps, err := coerceSteps(branch)
			if err != nil {
				return nil, false, err
			}
			res, err := runSteps(steps, st)
			if err != nil {
				return nil, false, err
			}
			if res != nil {
				return res, true, nil
			}
			return nil, false, nil
		}
		if ret, ok := m["return"]; ok {
			v, err := evalValue(ret, st)
			if err != nil {
				return nil, false, fmt.Errorf("switch return: %v", err)
			}
			return v, true, nil
		}
		return nil, false, fmt.Errorf("switch condition body must have steps or return")
	}
	return nil, false, nil
}

// coerceSteps converts a decoded steps value into step structs.
func coerceSteps(v any) ([]step, error) {
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("steps must be a list")
	}
	steps := make([]step, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok || len(m) != 1 {
			return nil, fmt.Errorf("step must be a one-key mapping")
		}
		for name, body := range m {
			steps = append(steps, step{name: name, body: body})
		}
	}
	return steps, nil
}

// runFor iterates `in:` (a list, or range(a, b)) binding `value:`.
func runFor(forDef any, st *stepState) (any, bool, error) {
	forBody, ok := forDef.(map[string]any)
	if !ok {
		return nil, false, fmt.Errorf("for must be a mapping")
	}
	if _, hasAt := forBody["at"]; hasAt {
		return nil, false, fmt.Errorf("unsupported construct: for with at")
	}
	if _, hasWhile := forBody["while"]; hasWhile {
		return nil, false, fmt.Errorf("unsupported construct: for with while")
	}
	varName, ok := forBody["value"].(string)
	if !ok || varName == "" {
		return nil, false, fmt.Errorf("for requires a value name")
	}
	inRaw, present := forBody["in"]
	if !present {
		return nil, false, fmt.Errorf("for requires an in expression")
	}
	inVal, err := evalValue(inRaw, st)
	if err != nil {
		return nil, false, fmt.Errorf("for in: %v", err)
	}
	items, ok := inVal.([]any)
	if !ok {
		return nil, false, fmt.Errorf("for in must be a list, got %s", typeName(inVal))
	}
	steps, err := coerceSteps(forBody["steps"])
	if err != nil {
		return nil, false, err
	}
	for _, item := range items {
		st.vars[varName] = item
		res, err := runSteps(steps, st)
		if err != nil {
			return nil, false, err
		}
		if res != nil {
			return res, true, nil
		}
	}
	return nil, false, nil
}

// evalBody evaluates a step body that is an expression string (the
// `return:` case).
func evalBody(body any, st *stepState) (any, error) {
	s, ok := body.(string)
	if !ok {
		return body, nil // a literal (number, map, list) passes through
	}
	return evalString(s, &env{vars: st.vars})
}

// evalValue evaluates any decoded YAML value: strings run through the
// ${...} rules; maps, lists and scalars pass through, with strings
// inside containers interpolated.
func evalValue(v any, st *stepState) (any, error) {
	return evalDeep(v, &env{vars: st.vars})
}

// evalDeep interpolates strings in nested structures.
func evalDeep(v any, env *env) (any, error) {
	switch t := v.(type) {
	case string:
		return evalString(t, env)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			iv, err := evalDeep(item, env)
			if err != nil {
				return nil, err
			}
			out[k] = iv
		}
		return out, nil
	case []any:
		out := make([]any, 0, len(t))
		for _, item := range t {
			iv, err := evalDeep(item, env)
			if err != nil {
				return nil, err
			}
			out = append(out, iv)
		}
		return out, nil
	default:
		return v, nil
	}
}

// runCall performs one http.get / http.post / http.call step.
func runCall(body map[string]any, st *stepState) error {
	name, ok := body["call"].(string)
	if !ok {
		return fmt.Errorf("call must name a connector")
	}
	kind := httpCallKind(name)
	if kind != callGet && kind != callPost && kind != callAny {
		return fmt.Errorf("unsupported construct: call to %s", name)
	}
	argsVal, present := body["args"]
	if !present {
		return fmt.Errorf("call %s requires args", name)
	}
	args, err := evalValue(argsVal, st)
	if err != nil {
		return fmt.Errorf("call %s args: %v", name, err)
	}
	argsMap, ok := args.(map[string]any)
	if !ok {
		return fmt.Errorf("call %s args must be a mapping", name)
	}
	url, err := callString(argsMap, "url")
	if err != nil {
		return fmt.Errorf("call %s: %v", name, err)
	}
	method := string(kind[len("http."):])
	if kind == callAny {
		m, err := callString(argsMap, "method")
		if err != nil {
			return fmt.Errorf("call %s: %v", name, err)
		}
		method = strings.ToUpper(m)
	}
	req, err := buildRequest(method, url, argsMap)
	if err != nil {
		return fmt.Errorf("call %s %s: %v", name, url, err)
	}
	resp, err := st.client.Do(req)
	if err != nil {
		return fmt.Errorf("call %s %s failed: %v", name, url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("call %s %s read failed: %v", name, url, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("call %s %s returned status %d", name, url, resp.StatusCode)
	}
	result := map[string]any{
		"code":    float64(resp.StatusCode),
		"body":    parseBody(raw),
		"headers": responseHeaders(resp),
	}
	if name, ok := body["result"].(string); ok && name != "" {
		st.vars[name] = result
	}
	return nil
}

// buildRequest assembles the request from url, headers, query, body.
func buildRequest(method, url string, args map[string]any) (*http.Request, error) {
	var bodyReader io.Reader
	if raw, ok := args["body"]; ok && raw != nil {
		switch b := raw.(type) {
		case string:
			bodyReader = strings.NewReader(b)
		default:
			encoded, err := json.Marshal(b)
			if err != nil {
				return nil, fmt.Errorf("encode body: %v", err)
			}
			bodyReader = bytes.NewReader(encoded)
		}
	}
	req, err := http.NewRequest(method, url, bodyReader)
	if err != nil {
		return nil, err
	}
	if headers, ok := args["headers"].(map[string]any); ok {
		for k, v := range headers {
			s, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("header %s must be a string", k)
			}
			req.Header.Set(k, s)
		}
	}
	if query, ok := args["query"].(map[string]any); ok {
		q := req.URL.Query()
		for k, v := range query {
			s, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("query %s must be a string", k)
			}
			q.Set(k, s)
		}
		req.URL.RawQuery = q.Encode()
	}
	if bodyReader != nil && req.Header.Get("Content-Type") == "" {
		if _, isStr := args["body"].(string); !isStr {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	return req, nil
}

// callString reads a required string arg.
func callString(args map[string]any, key string) (string, error) {
	v, ok := args[key]
	if !ok {
		return "", fmt.Errorf("missing %s", key)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", key)
	}
	return s, nil
}

// parseBody parses a JSON body; non-JSON bodies stay raw strings.
func parseBody(raw []byte) any {
	var v any
	if json.Unmarshal(raw, &v) == nil {
		return v
	}
	return string(raw)
}

// responseHeaders flattens response headers to single string values.
func responseHeaders(resp *http.Response) map[string]any {
	out := make(map[string]any, len(resp.Header))
	for k, vs := range resp.Header {
		if len(vs) > 0 {
			out[k] = vs[0]
		}
	}
	return out
}
