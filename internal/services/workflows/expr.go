// Package workflows evaluates Google Workflow Executions-style YAML
// programs for the workflows service.
package workflows

import (
	"fmt"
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
