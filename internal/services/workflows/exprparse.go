// Expression parser: turns the text between ${ and } into an AST.
package workflows

import (
	"fmt"
	"strings"
)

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
