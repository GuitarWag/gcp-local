package workflows

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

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
				return fmt.Errorf("assign %s: %w", key, err)
			}
			st.vars[key] = v
		}
	}
	return nil
}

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
			return nil, false, fmt.Errorf("switch condition: %w", err)
		}
		if !truthy(cv) {
			continue
		}
		return switchBranch(m, st)
	}
	return nil, false, nil
}

// switchBranch evaluates the steps or the return of the first matching
// switch case.
func switchBranch(m map[string]any, st *stepState) (any, bool, error) {
	if branch, ok := m["steps"]; ok {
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
			return nil, false, fmt.Errorf("switch return: %w", err)
		}
		return v, true, nil
	}
	return nil, false, fmt.Errorf("switch condition body must have steps or return")
}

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
		return nil, false, fmt.Errorf("for in: %w", err)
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

func evalBody(body any, st *stepState) (any, error) {
	s, ok := body.(string)
	if !ok {
		return body, nil
	}
	return evalString(s, &env{vars: st.vars})
}

func evalValue(v any, st *stepState) (any, error) {
	return evalDeep(v, &env{vars: st.vars})
}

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

func runCall(body map[string]any, st *stepState) error {
	name, ok := body["call"].(string)
	if !ok {
		return fmt.Errorf("call must name a connector")
	}
	if name != "http.get" && name != "http.post" && name != "http.call" {
		return fmt.Errorf("unsupported construct: call to %s", name)
	}
	argsVal, present := body["args"]
	if !present {
		return fmt.Errorf("call %s requires args", name)
	}
	args, err := evalValue(argsVal, st)
	if err != nil {
		return fmt.Errorf("call %s args: %w", name, err)
	}
	argsMap, ok := args.(map[string]any)
	if !ok {
		return fmt.Errorf("call %s args must be a mapping", name)
	}
	url, err := callString(argsMap, "url")
	if err != nil {
		return fmt.Errorf("call %s: %w", name, err)
	}
	method := strings.ToUpper(name[len("http."):])
	if name == "http.call" {
		m, err := callString(argsMap, "method")
		if err != nil {
			return fmt.Errorf("call %s: %w", name, err)
		}
		method = strings.ToUpper(m)
	}
	req, err := buildRequest(method, url, argsMap)
	if err != nil {
		return fmt.Errorf("call %s %s: %w", name, url, err)
	}
	resp, err := st.client.Do(req)
	if err != nil {
		return fmt.Errorf("call %s %s failed: %w", name, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("call %s %s read failed: %w", name, url, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &httpStatusError{status: resp.StatusCode, message: fmt.Sprintf("call %s %s returned status %d", name, url, resp.StatusCode)}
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

func buildRequest(method, url string, args map[string]any) (*http.Request, error) {
	var bodyReader io.Reader
	if raw, ok := args["body"]; ok && raw != nil {
		switch b := raw.(type) {
		case string:
			bodyReader = strings.NewReader(b)
		default:
			encoded, err := json.Marshal(b)
			if err != nil {
				return nil, fmt.Errorf("encode body: %w", err)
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

func parseBody(raw []byte) any {
	var v any
	if json.Unmarshal(raw, &v) == nil {
		return v
	}
	return string(raw)
}

func responseHeaders(resp *http.Response) map[string]any {
	out := make(map[string]any, len(resp.Header))
	for k, vs := range resp.Header {
		if len(vs) > 0 {
			out[k] = vs[0]
		}
	}
	return out
}
