// Package workflows evaluates the YAML program dialect.
package workflows

import (
	"fmt"
	"strings"
)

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

// exactInterp reports whether s is exactly one ${...} interpolation: the first
// "${" begins at index 0 and its matching closing brace ends the string.
func exactInterp(s string) (string, bool) {
	if !strings.HasPrefix(s, "${") {
		return "", false
	}
	depth := 1
	j := 2
	inString := false
	var quote byte
	for j < len(s) && depth > 0 {
		c := s[j]
		if inString {
			switch c {
			case '\\':
				j++
			case quote:
				inString = false
			}
			j++
			continue
		}
		switch c {
		case '"', '\'':
			inString = true
			quote = c
		case '{':
			depth++
		case '}':
			depth--
		}
		j++
	}
	if depth != 0 || j != len(s) {
		return "", false
	}
	return s[2 : j-1], true
}

func evalString(s string, env *env) (any, error) {
	if inner, ok := exactInterp(s); ok {
		return evaluateExpr(inner, env)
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
		inString := false
		quote := byte(0)
		for j < len(s) && depth > 0 {
			c := s[j]
			if inString {
				switch c {
				case '\\':
					j++
				case quote:
					inString = false
				}
				j++
				continue
			}
			switch c {
			case '"', '\'':
				inString = true
				quote = c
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

type env struct {
	vars map[string]any
}

func (e *env) lookup(name string) (any, bool) { v, ok := e.vars[name]; return v, ok }

type node interface {
	eval(env *env) (any, error)
}

type binaryNode struct {
	op  string
	lhs node
	rhs node
}

// Keyword spellings shared by the parser and the evaluator.
const (
	kwAnd  = "and"
	kwOr   = "or"
	kwNull = "null"
)

func (n *binaryNode) eval(env *env) (any, error) {
	switch n.op {
	case kwAnd, kwOr, "&&", "||":
		isAnd := n.op == kwAnd || n.op == "&&"
		l, err := n.lhs.eval(env)
		if err != nil {
			return nil, err
		}
		lv := truthy(l)
		if isAnd != lv {
			return lv, nil
		}
		r, err := n.rhs.eval(env)
		if err != nil {
			return nil, err
		}
		return truthy(r), nil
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
		default:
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
	default:
		return !less
	}
}

// Evaluate parses and evaluates one expression with the given variables.
// It is a test entry point: the exprprobe command and the tests/go suite
// reach the engine through it, because tests outside the main module
// cannot import internal packages. The executions interpreter (#393)
// calls the unexported internals directly.
func Evaluate(src string, vars map[string]any) (any, error) {
	return evaluateExpr(src, &env{vars: vars})
}

// EvalString interpolates ${...} expressions inside a string with the
// given variables. It is the second test entry point, for the same
// reason as Evaluate.
func EvalString(s string, vars map[string]any) (any, error) {
	return evalString(s, &env{vars: vars})
}
