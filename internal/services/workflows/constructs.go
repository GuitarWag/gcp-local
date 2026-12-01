package workflows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// httpCallTimeout bounds one HTTP call. Shared across executions; each call
// applies it with a fresh context.
const httpCallTimeout = 10 * time.Second

// evalField evaluates a YAML scalar as a value: strings go through ${...}
// interpolation (an exact span keeps the value's type; an embedded span
// interpolates to a string; a plain string passes through untouched), and
// non-strings pass through as literals.
func evalField(v any, env *env) (any, error) {
	s, ok := v.(string)
	if !ok {
		return v, nil
	}
	if inner, ok := exactInterp(s); ok {
		return evaluateExpr(inner, env)
	}
	if strings.Contains(s, "${") {
		return evalString(s, env)
	}
	return s, nil
}

// evalExpr evaluates a YAML scalar as an expression. Strings go through
// ${...} interpolation as in evalField; a bare string is evaluated as an
// expression by the engine.
func evalExpr(v any, env *env) (any, error) {
	s, ok := v.(string)
	if !ok {
		return v, nil
	}
	if inner, ok := exactInterp(s); ok {
		return evaluateExpr(inner, env)
	}
	if strings.Contains(s, "${") {
		return evalString(s, env)
	}
	return evaluateExpr(s, env)
}

// evalAssign assigns each single-key entry. Later assignments overwrite
// earlier ones, matching the real Workflows sequential semantics.
func (st *runState) evalAssign(payload any) error {
	entries, ok := payload.([]any)
	if !ok {
		return executionError("assign: expected a list of key: value entries")
	}
	for _, entry := range entries {
		m, ok := entry.(map[string]any)
		if !ok || len(m) != 1 {
			return executionError("assign: expected a single-key entry")
		}
		key := ""
		var val any
		for k, v := range m {
			key, val = k, v
		}
		v, err := evalField(val, st.env)
		if err != nil {
			return executionError(fmt.Sprintf("assign: %s: %s", key, err))
		}
		st.env.vars[key] = v
	}
	return nil
}

func (st *runState) evalSwitch(payload any) error {
	entries, ok := payload.([]any)
	if !ok {
		return executionError("switch: expected a list of condition entries")
	}
	for _, entry := range entries {
		m, ok := entry.(map[string]any)
		if !ok {
			return executionError("switch: expected a condition entry")
		}
		for k := range m {
			if k != "condition" && k != "steps" && k != "return" {
				return executionError(fmt.Sprintf("switch: unsupported key: %s", k))
			}
		}
		condRaw, ok := m["condition"]
		if !ok {
			return executionError("switch: entry is missing a condition")
		}
		cond, err := evalExpr(condRaw, st.env)
		if err != nil {
			return executionError(fmt.Sprintf("switch: condition: %s", err))
		}
		if !truthy(cond) {
			continue
		}
		retRaw, hasReturn := m["return"]
		stepsRaw, hasSteps := m["steps"]
		if hasReturn && hasSteps {
			return executionError("switch: an entry cannot have both steps and return")
		}
		if hasReturn {
			ret, err := evalExpr(retRaw, st.env)
			if err != nil {
				return executionError(fmt.Sprintf("switch: return: %s", err))
			}
			return &returnSignal{ret}
		}
		if hasSteps {
			list, ok := stepsRaw.([]any)
			if !ok {
				return executionError("switch: steps must be a list")
			}
			return st.runSteps(list)
		}
		return executionError("switch: an entry must have steps or return")
	}
	return nil
}

func (st *runState) evalFor(payload any) error {
	m, ok := payload.(map[string]any)
	if !ok {
		return executionError("for: expected a map")
	}
	for k := range m {
		switch k {
		case "value", "in", "steps":
		case "at", "while":
			return executionError(fmt.Sprintf("unsupported construct: for %s", k))
		default:
			return executionError(fmt.Sprintf("for: unsupported key: %s", k))
		}
	}
	valueRaw, ok := m["value"]
	if !ok {
		return executionError("for: missing value")
	}
	valueName, ok := valueRaw.(string)
	if !ok || valueName == "" {
		return executionError("for: value must be a string")
	}
	inRaw, ok := m["in"]
	if !ok {
		return executionError("for: missing in")
	}
	in, err := evalExpr(inRaw, st.env)
	if err != nil {
		return executionError(fmt.Sprintf("for: in: %s", err))
	}
	list, ok := in.([]any)
	if !ok {
		return executionError(fmt.Sprintf("for: in: expected a list, got %s", typeName(in)))
	}
	stepsRaw, ok := m["steps"]
	if !ok {
		return executionError("for: missing steps")
	}
	steps, ok := stepsRaw.([]any)
	if !ok {
		return executionError("for: steps must be a list")
	}
	for _, item := range list {
		st.env.vars[valueName] = item
		if err := st.runSteps(steps); err != nil {
			return err
		}
	}
	return nil
}

func (st *runState) evalReturn(payload any) error {
	v, err := evalExpr(payload, st.env)
	if err != nil {
		return executionError(fmt.Sprintf("return: %s", err))
	}
	return &returnSignal{v}
}

func (st *runState) evalCall(m map[string]any) error {
	connectorRaw, ok := m["call"]
	if !ok {
		return executionError("call: expected a call connector")
	}
	connector, ok := connectorRaw.(string)
	if !ok {
		return executionError("call: connector must be a string")
	}
	if connector != "http.get" && connector != "http.post" && connector != "http.call" {
		return executionError(fmt.Sprintf("unsupported construct: call %s", connector))
	}
	rawArgs, hasArgs := m["args"]
	args := map[string]any{}
	if hasArgs {
		args, ok = rawArgs.(map[string]any)
		if !ok {
			return executionError("call: args must be a map")
		}
	}
	for k := range args {
		if k != "url" && k != "method" && k != "headers" && k != "query" && k != "body" {
			return executionError(fmt.Sprintf("call: unsupported args key: %s", k))
		}
	}
	if connector != "http.call" {
		if _, ok := args["method"]; ok {
			return executionError(fmt.Sprintf("call: %s: method is only supported by http.call", connector))
		}
	}
	resultName := ""
	if raw, ok := m["result"]; ok {
		rn, ok := raw.(string)
		if !ok || rn == "" {
			return executionError("call: result must be a string")
		}
		resultName = rn
	}
	urlRaw, ok := args["url"]
	if !ok || urlRaw == nil {
		return executionError(fmt.Sprintf("call: %s: missing args.url", connector))
	}
	urlVal, err := evalField(urlRaw, st.env)
	if err != nil {
		return executionError(fmt.Sprintf("call: %s: url: %s", connector, err))
	}
	urlStr, ok := urlVal.(string)
	if !ok {
		return executionError(fmt.Sprintf("call: %s: url must be a string", connector))
	}
	method := "GET"
	if connector == "http.post" {
		method = "POST"
	} else if connector == "http.call" {
		if raw, ok := args["method"]; ok {
			mv, err := evalField(raw, st.env)
			if err != nil {
				return executionError(fmt.Sprintf("call: %s: method: %s", connector, err))
			}
			ms, ok := mv.(string)
			if !ok || ms == "" {
				return executionError(fmt.Sprintf("call: %s: method must be a string", connector))
			}
			method = strings.ToUpper(ms)
		}
	}
	headers, err := buildHeaders(args["headers"], st.env, connector)
	if err != nil {
		return err
	}
	query, err := buildQuery(args["query"], st.env, connector)
	if err != nil {
		return err
	}
	fullURL, err := buildURL(urlStr, query)
	if err != nil {
		return executionError(fmt.Sprintf("call: %s: %s", connector, err))
	}
	bodyReader, contentType, err := buildBody(args["body"], st.env, connector)
	if err != nil {
		return err
	}
	if contentType != "" && headers.Get("Content-Type") == "" {
		headers.Set("Content-Type", contentType)
	}
	ctx, cancel := context.WithTimeout(context.Background(), httpCallTimeout)
	defer cancel()
	var req *http.Request
	if bodyReader != nil {
		req, err = http.NewRequestWithContext(ctx, method, fullURL.String(), bodyReader)
	} else {
		req, err = http.NewRequestWithContext(ctx, method, fullURL.String(), nil)
	}
	if err != nil {
		return executionError(fmt.Sprintf("call: %s: %s", connector, err))
	}
	req.Header = headers
	resp, err := st.client.Do(req)
	if err != nil {
		if isTimeout(err) {
			return executionError(fmt.Sprintf("call: %s: request timed out", connector))
		}
		return executionError(fmt.Sprintf("call: %s: connection failed: %s", connector, err))
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	if status < 200 || status >= 300 {
		return httpError(connector, status)
	}
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		if isTimeout(err) {
			return executionError(fmt.Sprintf("call: %s: request timed out", connector))
		}
		return executionError(fmt.Sprintf("call: %s: read response: %s", connector, err))
	}
	result := map[string]any{
		"code":    status,
		"body":    parseBody(bodyBytes),
		"headers": resultHeaders(resp.Header),
	}
	if resultName != "" {
		st.env.vars[resultName] = result
	}
	return nil
}

func isTimeout(err error) bool {
	return errors.Is(err, context.DeadlineExceeded)
}

// buildHeaders evaluates each header value. Keys are used as-is; values must
// be strings.
func buildHeaders(raw any, env *env, connector string) (http.Header, error) {
	headers := http.Header{}
	if raw == nil {
		return headers, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, executionError(fmt.Sprintf("call: %s: headers must be a map", connector))
	}
	for k, v := range m {
		sv, err := evalField(v, env)
		if err != nil {
			return nil, executionError(fmt.Sprintf("call: %s: headers: %s", connector, err))
		}
		s, ok := sv.(string)
		if !ok {
			return nil, executionError(fmt.Sprintf("call: %s: headers: value for %s must be a string", connector, k))
		}
		if !validHeaderKey(k) {
			return nil, executionError(fmt.Sprintf("call: %s: headers: invalid header name: %s", connector, k))
		}
		headers.Set(k, s)
	}
	return headers, nil
}

func validHeaderKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if isLetter(c) || isDigit(c) || c == '-' {
			continue
		}
		return false
	}
	return true
}

// buildQuery evaluates the query map and returns URL-encoded parameter
// values. Scalar values are used as-is; lists expand to one parameter each.
func buildQuery(raw any, env *env, connector string) (url.Values, error) {
	values := url.Values{}
	if raw == nil {
		return values, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, executionError(fmt.Sprintf("call: %s: query must be a map", connector))
	}
	for k, v := range m {
		sv, err := evalField(v, env)
		if err != nil {
			return nil, executionError(fmt.Sprintf("call: %s: query: %s", connector, err))
		}
		items := []any{sv}
		if list, ok := sv.([]any); ok {
			items = list
		}
		for _, item := range items {
			s, ok := scalarToString(item)
			if !ok {
				return nil, executionError(fmt.Sprintf("call: %s: query: value for %s is not a scalar or list of scalars", connector, k))
			}
			values.Add(k, s)
		}
	}
	return values, nil
}

func scalarToString(v any) (string, bool) {
	switch v.(type) {
	case string:
		return v.(string), true
	case bool:
		return stringForm(v), true
	}
	if _, ok := toNumber(v); ok {
		return stringForm(v), true
	}
	return "", false
}

// buildBody returns the request body reader and the content type. A plain
// string body is sent as-is; anything else is JSON-encoded.
func buildBody(raw any, env *env, connector string) (*bytes.Reader, string, error) {
	if raw == nil {
		return nil, "", nil
	}
	v, err := evalField(raw, env)
	if err != nil {
		return nil, "", executionError(fmt.Sprintf("call: %s: body: %s", connector, err))
	}
	if s, ok := v.(string); ok {
		return bytes.NewReader([]byte(s)), "text/plain; charset=utf-8", nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil, "", executionError(fmt.Sprintf("call: %s: body: %s", connector, err))
	}
	return bytes.NewReader(data), "application/json", nil
}

// buildURL parses the URL and merges the query values. A schemeless URL
// defaults to https, matching the real Workflows.
func buildURL(raw string, query url.Values) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %s", err)
	}
	if u.Scheme == "" {
		u, err = url.Parse("https://" + raw)
		if err != nil {
			return nil, fmt.Errorf("invalid url: %s", err)
		}
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("unsupported url scheme: %s", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("invalid url: missing host")
	}
	existing := u.Query()
	for k, vals := range query {
		for _, v := range vals {
			existing.Add(k, v)
		}
	}
	u.RawQuery = existing.Encode()
	return u, nil
}

// parseBody returns the response body parsed as JSON when it parses as JSON,
// otherwise as the raw string.
func parseBody(b []byte) any {
	var v any
	if err := json.Unmarshal(b, &v); err == nil {
		return v
	}
	return string(b)
}

// resultHeaders flattens the response headers to their first value each.
func resultHeaders(headers http.Header) map[string]string {
	result := map[string]string{}
	for name, vals := range headers {
		if len(vals) > 0 {
			result[name] = vals[0]
		}
	}
	return result
}
