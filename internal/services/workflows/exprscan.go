// Scalar and container literal scanners for the expression parser.
package workflows

import (
	"fmt"
	"strconv"
	"strings"
)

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
