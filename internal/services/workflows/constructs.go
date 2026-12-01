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

// httpCallTimeout bounds one HTTP call; each call applies it with a fresh context.
const httpCallTimeout = 10 * time.Second

// Construct and connector identifiers shared by the interpreter and the construct evaluation.
const (
	keyAssign = "assign"
	keySwitch = "switch"
	keyFor    = "for"
	keyCall   = "call"
	keyReturn = "return"
	keySteps  = "steps"
	keyArgs   = "args"
	keyResult = "result"
	keyMethod = "method"

	connectorGet  = "http.get"
	connectorPost = "http.post"
	connectorCall = "http.call"
)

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
func switchEntry(raw any) (map[string]any, error) {
	entry, ok := raw.(map[string]any)
	if !ok {
		return nil, executionError("switch: expected a condition entry")
	}
	for k := range entry {
		if k != "condition" && k != keySteps && k != keyReturn {
			return nil, executionError(fmt.Sprintf("switch: unsupported key: %s", k))
		}
	}
	if _, ok := entry["condition"]; !ok {
		return nil, executionError("switch: entry is missing a condition")
	}
	return entry, nil
}
func (st *runState) runSwitchBody(m map[string]any) error {
	retRaw, hasReturn := m[keyReturn]
	stepsRaw, hasSteps := m[keySteps]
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
func (st *runState) evalSwitch(payload any) error {
	entries, ok := payload.([]any)
	if !ok {
		return executionError("switch: expected a list of condition entries")
	}
	for _, raw := range entries {
		m, err := switchEntry(raw)
		if err != nil {
			return err
		}
		cond, err := evalExpr(m["condition"], st.env)
		if err != nil {
			return executionError(fmt.Sprintf("switch: condition: %s", err))
		}
		if !truthy(cond) {
			continue
		}
		return st.runSwitchBody(m)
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
		case "value", "in", keySteps:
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
	stepsRaw, ok := m[keySteps]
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

// callSpec is the evaluated shape of a call step's args, ready to send.
type callSpec struct {
	method      string
	url         string
	headers     http.Header
	body        *bytes.Reader
	contentType string
	resultName  string
}

func parseCallShape(m map[string]any) (connector string, args map[string]any, resultName string, err error) {
	connectorRaw, ok := m[keyCall]
	if !ok {
		return "", nil, "", executionError("call: expected a call connector")
	}
	connector, ok = connectorRaw.(string)
	if !ok {
		return "", nil, "", executionError("call: connector must be a string")
	}
	if connector != connectorGet && connector != connectorPost && connector != connectorCall {
		return "", nil, "", executionError(fmt.Sprintf("unsupported construct: call %s", connector))
	}
	rawArgs, hasArgs := m[keyArgs]
	args = map[string]any{}
	if hasArgs {
		args, ok = rawArgs.(map[string]any)
		if !ok {
			return "", nil, "", executionError("call: args must be a map")
		}
	}
	for k := range args {
		if k != "url" && k != keyMethod && k != "headers" && k != "query" && k != "body" {
			return "", nil, "", executionError(fmt.Sprintf("call: unsupported args key: %s", k))
		}
	}
	if connector != connectorCall {
		if _, ok := args[keyMethod]; ok {
			return "", nil, "", executionError(fmt.Sprintf("call: %s: method is only supported by http.call", connector))
		}
	}
	if raw, ok := m[keyResult]; ok {
		rn, ok := raw.(string)
		if !ok || rn == "" {
			return "", nil, "", executionError("call: result must be a string")
		}
		resultName = rn
	}
	return connector, args, resultName, nil
}
func callMethod(connector string, args map[string]any, env *env) (string, error) {
	switch connector {
	case connectorPost:
		return "POST", nil
	case connectorCall:
		raw, ok := args[keyMethod]
		if !ok {
			return "GET", nil
		}
		mv, err := evalField(raw, env)
		if err != nil {
			return "", executionError(fmt.Sprintf("call: %s: method: %s", connector, err))
		}
		ms, ok := mv.(string)
		if !ok || ms == "" {
			return "", executionError(fmt.Sprintf("call: %s: method must be a string", connector))
		}
		return strings.ToUpper(ms), nil
	}
	return "GET", nil
}
func buildCallSpec(connector string, method string, urlStr string, args map[string]any, env *env) (*callSpec, error) {
	headers, err := buildHeaders(args["headers"], env, connector)
	if err != nil {
		return nil, err
	}
	query, err := buildQuery(args["query"], env, connector)
	if err != nil {
		return nil, err
	}
	fullURL, err := buildURL(urlStr, query)
	if err != nil {
		return nil, executionError(fmt.Sprintf("call: %s: %s", connector, err))
	}
	bodyReader, contentType, err := buildBody(args["body"], env, connector)
	if err != nil {
		return nil, err
	}
	return &callSpec{method: method, url: fullURL.String(), headers: headers, body: bodyReader, contentType: contentType}, nil
}
func (st *runState) evalCall(m map[string]any) error {
	connector, args, resultName, err := parseCallShape(m)
	if err != nil {
		return err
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
	method, err := callMethod(connector, args, st.env)
	if err != nil {
		return err
	}
	spec, err := buildCallSpec(connector, method, urlStr, args, st.env)
	if err != nil {
		return err
	}
	spec.resultName = resultName
	return st.performCall(connector, spec)
}
func (st *runState) performCall(connector string, spec *callSpec) error {
	if spec.contentType != "" && spec.headers.Get("Content-Type") == "" {
		spec.headers.Set("Content-Type", spec.contentType)
	}
	ctx, cancel := context.WithTimeout(context.Background(), httpCallTimeout)
	defer cancel()
	var body io.Reader
	if spec.body != nil {
		body = spec.body
	}
	req, err := http.NewRequestWithContext(ctx, spec.method, spec.url, body)
	if err != nil {
		return executionError(fmt.Sprintf("call: %s: %s", connector, err))
	}
	req.Header = spec.headers
	resp, err := st.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return executionError(fmt.Sprintf("call: %s: request timed out", connector))
		}
		return executionError(fmt.Sprintf("call: %s: connection failed: %s", connector, err))
	}
	defer func() { _ = resp.Body.Close() }()
	status := resp.StatusCode
	if status < 200 || status >= 300 {
		return httpError(connector, status)
	}
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return executionError(fmt.Sprintf("call: %s: request timed out", connector))
		}
		return executionError(fmt.Sprintf("call: %s: read response: %s", connector, err))
	}
	result := map[string]any{
		"code":    status,
		"body":    parseBody(bodyBytes),
		"headers": resultHeaders(resp.Header),
	}
	if spec.resultName != "" {
		st.env.vars[spec.resultName] = result
	}
	return nil
}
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
	switch v := v.(type) {
	case string:
		return v, true
	case bool:
		return stringForm(v), true
	}
	if _, ok := toNumber(v); ok {
		return stringForm(v), true
	}
	return "", false
}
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
func buildURL(raw string, query url.Values) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	if u.Scheme == "" {
		u, err = url.Parse("https://" + raw)
		if err != nil {
			return nil, fmt.Errorf("invalid url: %w", err)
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
func parseBody(b []byte) any {
	var v any
	if err := json.Unmarshal(b, &v); err == nil {
		return v
	}
	return string(b)
}
func resultHeaders(headers http.Header) map[string]string {
	result := map[string]string{}
	for name, vals := range headers {
		if len(vals) > 0 {
			result[name] = vals[0]
		}
	}
	return result
}
