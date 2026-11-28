// Package workflows evaluates Google Workflow Executions-style YAML
// programs for the workflows service.
package workflows

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// evaluateExpr evaluates one ${...} expression source.
func evaluateExpr(src string, env *env) (any, error) {
	p := &exprParser{src: src}
	n := p.parseExpr()
	p.skipSpace()
	if p.err != nil {
		return nil, p.err
	}
	if n == nil || p.pos != len(p.src) {
		return nil, fmt.Errorf("invalid expression: %s", src)
	}
	return n.eval(env)
}

// evalString evaluates one string value. A string that is exactly
// ${...} evaluates to the inner value with its type. A string that
// contains ${...} interpolates each occurrence to its string form.
func evalString(s string, env *env) (any, error) {
	trim := strings.TrimSpace(s)
	if strings.HasPrefix(trim, "${") && strings.HasSuffix(trim, "}") &&
		strings.Count(trim, "${") == 1 {
		return evaluateExpr(trim[2:len(trim)-1], env)
	}
	if !strings.Contains(s, "${") {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		start := strings.Index(s[i:], "${")
		if start < 0 {
			b.WriteString(s[i:])
			break
		}
		b.WriteString(s[i : i+start])
		j := i + start + 2
		depth := 1
		for j < len(s) && depth > 0 {
			switch s[j] {
			case '{':
				depth++
			case '}':
				depth--
			}
			j++
		}
		if depth != 0 {
			return nil, fmt.Errorf("unterminated ${ in: %s", s)
		}
		v, err := evaluateExpr(s[i+start+2:j-1], env)
		if err != nil {
			return nil, err
		}
		b.WriteString(stringForm(v))
		i = j
	}
	return b.String(), nil
}

// stringForm renders a value for string interpolation.
func stringForm(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return formatNumber(t)
	case []any:
		return formatSeq(t)
	case map[string]any:
		return formatMap(t)
	default:
		return fmt.Sprintf("%v", t)
	}
}

func formatNumber(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func formatSeq(items []any) string {
	parts := make([]string, len(items))
	for i, v := range items {
		parts[i] = stringForm(v)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func formatMap(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+": "+stringForm(m[k]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		return "list"
	case map[string]any:
		return "map"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func toNumber(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok
}

// wholeInt converts a whole-number float64 to int64.
func wholeInt(f float64) (int64, bool) {
	if f != math.Trunc(f) || f >= 9.22e18 || f <= -9.22e18 {
		return 0, false
	}
	return int64(f), true
}

// truthy applies the null/false/0/"" falsiness rule.
func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != ""
	default:
		return true
	}
}

func equals(l, r any) bool {
	if l == nil || r == nil {
		return l == nil && r == nil
	}
	switch lv := l.(type) {
	case float64:
		rf, ok := r.(float64)
		return ok && lv == rf
	case string:
		rs, ok := r.(string)
		return ok && lv == rs
	case bool:
		rb, ok := r.(bool)
		return ok && lv == rb
	}
	return reflect.DeepEqual(l, r)
}

// env holds the variables visible to an expression.
type env struct {
	vars map[string]any
}

func (e *env) lookup(name string) (any, bool) {
	v, ok := e.vars[name]
	return v, ok
}

// ast nodes

type node interface {
	eval(env *env) (any, error)
}

type binaryNode struct {
	op  string
	lhs node
	rhs node
}

func (n *binaryNode) eval(env *env) (any, error) {
	switch n.op {
	case "and", "or", "&&", "||":
		isAnd := n.op == "and" || n.op == "&&"
		l, err := n.lhs.eval(env)
		if err != nil {
			return nil, err
		}
		lv := truthy(l)
		if isAnd != lv {
			return lv, nil // and: false short-circuits; or: true short-circuits
		}
		r, err := n.rhs.eval(env)
		if err != nil {
			return nil, err
		}
		return truthy(r), nil
	case "in":
		r, err := n.rhs.eval(env)
		if err != nil {
			return nil, err
		}
		l, err := n.lhs.eval(env)
		if err != nil {
			return nil, err
		}
		return containsValue(r, l), nil
	}
	l, err := n.lhs.eval(env)
	if err != nil {
		return nil, err
	}
	r, err := n.rhs.eval(env)
	if err != nil {
		return nil, err
	}
	return applyBinary(n.op, l, r)
}

func applyBinary(op string, l, r any) (any, error) {
	switch op {
	case "+":
		if ls, ok := l.(string); ok {
			if rs, ok := r.(string); ok {
				return ls + rs, nil
			}
		}
		lf, lok := toNumber(l)
		rf, rok := toNumber(r)
		if lok && rok {
			return lf + rf, nil
		}
		return nil, fmt.Errorf("invalid operands for +: %s, %s", typeName(l), typeName(r))
	case "-", "*", "/", "%":
		lf, lok := toNumber(l)
		rf, rok := toNumber(r)
		if !lok || !rok {
			return nil, fmt.Errorf("invalid operands for %s: %s, %s", op, typeName(l), typeName(r))
		}
		switch op {
		case "-":
			return lf - rf, nil
		case "*":
			return lf * rf, nil
		case "/":
			if rf == 0 {
				return nil, fmt.Errorf("division by zero")
			}
			return lf / rf, nil
		default: // %
			if rf == 0 {
				return nil, fmt.Errorf("modulo by zero")
			}
			li, lok := wholeInt(lf)
			ri, rok := wholeInt(rf)
			if !lok || !rok {
				return nil, fmt.Errorf("modulo operands must be whole numbers")
			}
			return float64(li % ri), nil
		}
	case "==":
		return equals(l, r), nil
	case "!=":
		return !equals(l, r), nil
	case "<", "<=", ">", ">=":
		return compareOrder(op, l, r)
	}
	return nil, fmt.Errorf("invalid expression: unknown operator %s", op)
}

// compareOrder compares two numbers or two strings.
func compareOrder(op string, l, r any) (any, error) {
	if lf, lok := toNumber(l); lok {
		rf, rok := toNumber(r)
		if !rok {
			return nil, fmt.Errorf("cannot compare %s and %s", typeName(l), typeName(r))
		}
		return orderResult(op, lf < rf, lf == rf), nil
	}
	ls, lok := l.(string)
	rs, rok := r.(string)
	if !lok || !rok {
		return nil, fmt.Errorf("cannot compare %s and %s", typeName(l), typeName(r))
	}
	return orderResult(op, ls < rs, ls == rs), nil
}

func orderResult(op string, less bool, equal bool) bool {
	switch op {
	case "<":
		return less
	case "<=":
		return less || equal
	case ">":
		return !less && !equal
	default: // >=
		return !less
	}
}

func containsValue(container, v any) bool {
	switch t := container.(type) {
	case []any:
		for _, item := range t {
			if equals(item, v) {
				return true
			}
		}
		return false
	case map[string]any:
		s, ok := v.(string)
		if !ok {
			return false
		}
		_, ok = t[s]
		return ok
	default:
		return false
	}
}

type unaryNode struct {
	op   string
	expr node
}

func (n *unaryNode) eval(env *env) (any, error) {
	v, err := n.expr.eval(env)
	if err != nil {
		return nil, err
	}
	switch n.op {
	case "not", "!":
		return !truthy(v), nil
	case "-":
		f, ok := toNumber(v)
		if !ok {
			return nil, fmt.Errorf("invalid operand for unary -: %s", typeName(v))
		}
		return -f, nil
	}
	return nil, fmt.Errorf("invalid expression: unknown unary operator %s", n.op)
}

type litNode struct {
	val any
}

func (n *litNode) eval(*env) (any, error) { return n.val, nil }

type varNode struct {
	name string
}

func (n *varNode) eval(env *env) (any, error) {
	if v, ok := env.lookup(n.name); ok {
		return v, nil
	}
	return nil, fmt.Errorf("undefined variable: %s", n.name)
}

type listNode struct {
	items []node
}

func (n *listNode) eval(env *env) (any, error) {
	out := make([]any, 0, len(n.items))
	for _, item := range n.items {
		v, err := item.eval(env)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

type mapNode struct {
	keys []node
	vals []node
}

func (n *mapNode) eval(env *env) (any, error) {
	out := make(map[string]any, len(n.keys))
	for i, k := range n.keys {
		kv, err := k.eval(env)
		if err != nil {
			return nil, err
		}
		ks, ok := kv.(string)
		if !ok {
			return nil, fmt.Errorf("map key must be a string")
		}
		v, err := n.vals[i].eval(env)
		if err != nil {
			return nil, err
		}
		out[ks] = v
	}
	return out, nil
}

type callNode struct {
	name string
	args []node
}

func (n *callNode) eval(env *env) (any, error) {
	switch n.name {
	case "range":
		if len(n.args) != 2 {
			return nil, fmt.Errorf("invalid expression: range() takes exactly two arguments")
		}
		a, err := n.args[0].eval(env)
		if err != nil {
			return nil, err
		}
		b, err := n.args[1].eval(env)
		if err != nil {
			return nil, err
		}
		af, aok := toNumber(a)
		bf, bok := toNumber(b)
		if !aok || !bok {
			return nil, fmt.Errorf("range() arguments must be numbers")
		}
		ai, aok := wholeInt(af)
		bi, bok := wholeInt(bf)
		if !aok || !bok {
			return nil, fmt.Errorf("range() arguments must be whole numbers")
		}
		out := make([]any, 0, maxInt(bi-ai, 0))
		for i := ai; i < bi; i++ {
			out = append(out, float64(i))
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown function: %s", n.name)
}

type accessNode struct {
	base node
	key  node // for ["key"] access
	name string
}

func (n *accessNode) eval(env *env) (any, error) {
	v, err := n.base.eval(env)
	if err != nil {
		return nil, err
	}
	if n.name != "" {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("cannot access field %s on %s", n.name, typeName(v))
		}
		nv, ok := m[n.name]
		if !ok {
			return nil, fmt.Errorf("no such field: %s", n.name)
		}
		return nv, nil
	}
	k, err := n.key.eval(env)
	if err != nil {
		return nil, err
	}
	switch c := v.(type) {
	case map[string]any:
		ks, ok := k.(string)
		if !ok {
			return nil, fmt.Errorf("map key must be a string")
		}
		nv, ok := c[ks]
		if !ok {
			return nil, fmt.Errorf("no such field: %s", ks)
		}
		return nv, nil
	case []any:
		kf, ok := toNumber(k)
		if !ok {
			return nil, fmt.Errorf("list index must be a number")
		}
		ki, ok := wholeInt(kf)
		if !ok || ki < 0 || ki >= int64(len(c)) {
			return nil, fmt.Errorf("list index out of bounds: %v", k)
		}
		return c[ki], nil
	default:
		return nil, fmt.Errorf("cannot index %s", typeName(v))
	}
}

func maxInt(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// parser

type exprParser struct {
	src string
	pos int
	err error
}

func (p *exprParser) errorf(format string, a ...any) {
	if p.err == nil {
		p.err = fmt.Errorf(format, a...)
	}
}

func (p *exprParser) peek() byte {
	if p.pos >= len(p.src) {
		return 0
	}
	return p.src[p.pos]
}

func (p *exprParser) hasPrefix(s string) bool {
	return strings.HasPrefix(p.src[p.pos:], s)
}

func (p *exprParser) skipSpace() {
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *exprParser) fail(format string, a ...any) node {
	p.errorf(format, a...)
	return nil
}

func (p *exprParser) parseExpr() node { return p.parseBinary(0) }

// opLevels lists binary operators from lowest to highest precedence.
// A level applies when the cursor is at one of its symbols, or at one
// of its words as a bare word.
var opLevels = [][]string{
	{"||", "or"},
	{"&&", "and"},
	{"==", "!=", "<=", ">=", "<", ">", "in"},
	{"+", "-"},
	{"*", "/", "%"},
}

func (p *exprParser) parseBinary(level int) node {
	if level >= len(opLevels) {
		return p.parseUnary()
	}
	ops := opLevels[level]
	lhs := p.parseBinary(level + 1)
	for p.err == nil {
		p.skipSpace()
		op := ""
		for _, candidate := range ops {
			if p.hasPrefix(candidate) {
				if isWordOp(candidate) && !p.atWordBoundary(len(candidate)) {
					continue
				}
				op = candidate
				p.pos += len(candidate)
				break
			}
		}
		if op == "" {
			return lhs
		}
		rhs := p.parseBinary(level + 1)
		if p.err != nil {
			return nil
		}
		lhs = &binaryNode{op: op, lhs: lhs, rhs: rhs}
	}
	return nil
}

// isWordOp reports whether the operator is spelled as a bare word.
func isWordOp(op string) bool {
	return op[0] >= 'a' && op[0] <= 'z'
}

// atWordBoundary reports that the text after the operator at the
// cursor is not an identifier character, so the word operator ends.
func (p *exprParser) atWordBoundary(opLen int) bool {
	after := p.pos + opLen
	if after >= len(p.src) {
		return true
	}
	return !isIdentChar(p.src[after])
}

// hasWord reports whether the next token is the bare word w.
func (p *exprParser) hasWord(w string) bool {
	if !p.hasPrefix(w) {
		return false
	}
	after := p.pos + len(w)
	if after >= len(p.src) {
		return true
	}
	c := p.src[after]
	return !(isIdentChar(c) || c == '(')
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentChar(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

func (p *exprParser) parseUnary() node {
	p.skipSpace()
	switch {
	case p.peek() == '-':
		p.pos++
		e := p.parseUnary()
		if p.err != nil {
			return nil
		}
		return &unaryNode{op: "-", expr: e}
	case p.peek() == '!':
		p.pos++
		e := p.parseUnary()
		if p.err != nil {
			return nil
		}
		return &unaryNode{op: "!", expr: e}
	case p.hasPrefix("not ") || p.hasPrefix("not("):
		p.pos += 3
		e := p.parseUnary()
		if p.err != nil {
			return nil
		}
		return &unaryNode{op: "not", expr: e}
	case p.hasPrefix("not") && p.atWordBoundary(3):
		p.pos += 3
		e := p.parseUnary()
		if p.err != nil {
			return nil
		}
		return &unaryNode{op: "not", expr: e}
	}
	return p.parsePostfix()
}

func (p *exprParser) parsePostfix() node {
	p.skipSpace()
	var base node
	switch {
	case p.peek() == '(':
		p.pos++
		base = p.parseBinary(0)
		p.skipSpace()
		if p.peek() != ')' {
			return p.fail("invalid expression: missing )")
		}
		p.pos++
	case p.peek() == '[':
		base = p.parseList()
	case p.peek() == '{':
		base = p.parseMap()
	case p.peek() == '"' || p.peek() == '\'':
		base = p.parseString()
	case p.peek() >= '0' && p.peek() <= '9':
		base = p.parseNumber()
	case isIdentStart(p.peek()):
		base = p.parseIdent()
	default:
		return p.fail("invalid expression")
	}
	return p.parseAccess(base)
}

func (p *exprParser) parseAccess(base node) node {
	for p.err == nil {
		p.skipSpace()
		switch {
		case p.hasPrefix("."):
			p.pos++
			name := p.parseIdentName()
			if p.err != nil {
				return nil
			}
			base = &accessNode{base: base, name: name}
		case p.hasPrefix("["):
			p.pos++
			p.skipSpace()
			key := p.parseBinary(0)
			if p.err != nil {
				return nil
			}
			p.skipSpace()
			if p.peek() != ']' {
				return p.fail("invalid expression: missing ]")
			}
			p.pos++
			base = &accessNode{base: base, key: key}
		default:
			return base
		}
	}
	return nil
}

func (p *exprParser) parseIdent() node {
	name := p.parseIdentName()
	if p.err != nil {
		return nil
	}
	p.skipSpace()
	if p.peek() == '(' {
		// only range(a, b) is supported
		p.pos++
		args := p.parseArgs()
		if p.err != nil {
			return nil
		}
		return &callNode{name: name, args: args}
	}
	switch name {
	case "true":
		return &litNode{val: true}
	case "false":
		return &litNode{val: false}
	case "null":
		return &litNode{val: nil}
	}
	return &varNode{name: name}
}

func (p *exprParser) parseArgs() []node {
	// parses (a, b) after the open paren
	p.skipSpace()
	var args []node
	if p.peek() == ')' {
		p.pos++
		return args
	}
	for {
		a := p.parseBinary(0)
		if p.err != nil {
			return nil
		}
		args = append(args, a)
		p.skipSpace()
		if p.peek() == ',' {
			p.pos++
			p.skipSpace()
			continue
		}
		if p.peek() == ')' {
			p.pos++
			return args
		}
		p.fail("invalid expression: missing ) in %s", p.src)
		return nil
	}
}

// digits counts leading [0-9] characters at the cursor.
func (p *exprParser) digits() int {
	n := 0
	for p.pos+n < len(p.src) && p.src[p.pos+n] >= '0' && p.src[p.pos+n] <= '9' {
		n++
	}
	return n
}

func (p *exprParser) parseIdentName() string {
	start := p.pos
	for p.pos < len(p.src) && isIdentChar(p.src[p.pos]) {
		p.pos++
	}
	if p.pos == start {
		p.errorf("invalid expression: missing identifier in %s", p.src)
		return ""
	}
	return p.src[start:p.pos]
}

func (p *exprParser) parseNumber() node {
	start := p.pos
	p.pos += p.digits()
	for p.pos < len(p.src) && p.src[p.pos] == '.' {
		p.pos++
		p.pos += p.digits()
	}
	if c := p.peek(); c == 'e' || c == 'E' {
		save := p.pos
		p.pos++
		if p.peek() == '+' || p.peek() == '-' {
			p.pos++
		}
		if n := p.digits(); n > 0 {
			p.pos += n
		} else {
			p.pos = save
		}
	}
	f, err := strconv.ParseFloat(p.src[start:p.pos], 64)
	if err != nil {
		return p.fail("invalid expression: bad number %s", p.src[start:p.pos])
	}
	return &litNode{val: f}
}

func (p *exprParser) parseString() node {
	quote := p.src[p.pos]
	p.pos++
	var b strings.Builder
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '\\' {
			if p.pos+1 >= len(p.src) {
				return p.fail("invalid expression: unterminated string")
			}
			p.pos++
			switch p.src[p.pos] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case '\\':
				b.WriteByte('\\')
			case '"':
				b.WriteByte('"')
			case '\'':
				b.WriteByte('\'')
			case '$':
				b.WriteByte('$')
			default:
				return p.fail("invalid expression: bad escape \\%c", p.src[p.pos])
			}
			p.pos++
			continue
		}
		if c == quote {
			p.pos++
			return &litNode{val: b.String()}
		}
		b.WriteByte(c)
		p.pos++
	}
	return p.fail("invalid expression: unterminated string")
}

func (p *exprParser) parseList() node {
	p.pos++ // [
	var items []node
	p.skipSpace()
	if p.peek() == ']' {
		p.pos++
		return &listNode{items: items}
	}
	for {
		item := p.parseBinary(0)
		if p.err != nil {
			return nil
		}
		items = append(items, item)
		p.skipSpace()
		if p.peek() == ',' {
			p.pos++
			p.skipSpace()
			continue
		}
		if p.peek() == ']' {
			p.pos++
			return &listNode{items: items}
		}
		return p.fail("invalid expression: missing ]")
	}
}

func (p *exprParser) parseMap() node {
	p.pos++ // {
	var keys, vals []node
	p.skipSpace()
	if p.peek() == '}' {
		p.pos++
		return &mapNode{keys: keys, vals: vals}
	}
	for {
		p.skipSpace()
		var key node
		if p.peek() == '"' || p.peek() == '\'' {
			key = p.parseString()
		} else if isIdentStart(p.peek()) {
			key = &litNode{val: p.parseIdentName()}
		} else {
			return p.fail("invalid expression: bad map key")
		}
		if p.err != nil {
			return nil
		}
		p.skipSpace()
		if p.peek() != ':' {
			return p.fail("invalid expression: missing : in map")
		}
		p.pos++
		val := p.parseBinary(0)
		if p.err != nil {
			return nil
		}
		keys = append(keys, key)
		vals = append(vals, val)
		p.skipSpace()
		if p.peek() == ',' {
			p.pos++
			continue
		}
		if p.peek() == '}' {
			p.pos++
			return &mapNode{keys: keys, vals: vals}
		}
		return p.fail("invalid expression: missing }")
	}
}
