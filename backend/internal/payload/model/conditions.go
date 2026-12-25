package model

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ParseLegacyCondition converts the v2 string DSL into a structured
// ConditionNode AST. It accepts the exact identifier surface supported by the
// old compiler plus instance.field references.
func ParseLegacyCondition(s string) (*ConditionNode, error) {
	toks, err := tokenizeCond(s)
	if err != nil {
		return nil, err
	}
	if len(toks) == 0 {
		return nil, fmt.Errorf("condition is empty")
	}
	p := &condParser{toks: toks}
	node, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.pos != len(p.toks) {
		return nil, fmt.Errorf("condition: unexpected token %q", p.toks[p.pos].text)
	}
	return node, nil
}

type condTok struct {
	kind string // ident, number, op, lparen, rparen
	text string
}

func tokenizeCond(s string) ([]condTok, error) {
	var out []condTok
	for i := 0; i < len(s); {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}
		if c == '(' || c == ')' {
			out = append(out, condTok{kind: string(c), text: string(c)})
			i++
			continue
		}
		if strings.HasPrefix(s[i:], "&&") || strings.HasPrefix(s[i:], "||") ||
			strings.HasPrefix(s[i:], ">=") || strings.HasPrefix(s[i:], "<=") ||
			strings.HasPrefix(s[i:], "==") || strings.HasPrefix(s[i:], "!=") {
			out = append(out, condTok{kind: "op", text: s[i : i+2]})
			i += 2
			continue
		}
		if strings.ContainsRune("!<>", rune(c)) {
			out = append(out, condTok{kind: "op", text: string(c)})
			i++
			continue
		}
		if (c >= '0' && c <= '9') || (c == '-' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9') {
			j := i + 1
			for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || s[j] == '.') {
				j++
			}
			out = append(out, condTok{kind: "number", text: s[i:j]})
			i = j
			continue
		}
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' {
			j := i
			for j < len(s) && ((s[j] >= 'a' && s[j] <= 'z') || (s[j] >= 'A' && s[j] <= 'Z') ||
				(s[j] >= '0' && s[j] <= '9') || s[j] == '_' || s[j] == '.') {
				j++
			}
			out = append(out, condTok{kind: "ident", text: s[i:j]})
			i = j
			continue
		}
		return nil, fmt.Errorf("condition: invalid character %q", c)
	}
	return out, nil
}

type condParser struct {
	toks []condTok
	pos  int
}

func (p *condParser) peek() (condTok, bool) {
	if p.pos >= len(p.toks) {
		return condTok{}, false
	}
	return p.toks[p.pos], true
}

func (p *condParser) parseOr() (*ConditionNode, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for {
		t, ok := p.peek()
		if !ok || t.kind != "op" || t.text != "||" {
			break
		}
		p.pos++
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = &ConditionNode{Op: "or", Nodes: []ConditionNode{*left, *right}}
	}
	return left, nil
}

func (p *condParser) parseAnd() (*ConditionNode, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		t, ok := p.peek()
		if !ok || t.kind != "op" || t.text != "&&" {
			break
		}
		p.pos++
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = &ConditionNode{Op: "and", Nodes: []ConditionNode{*left, *right}}
	}
	return left, nil
}

func (p *condParser) parseUnary() (*ConditionNode, error) {
	t, ok := p.peek()
	if !ok {
		return nil, fmt.Errorf("condition: unexpected end")
	}
	if t.kind == "op" && t.text == "!" {
		p.pos++
		x, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &ConditionNode{Op: "not", Nodes: []ConditionNode{*x}}, nil
	}
	if t.kind == "(" {
		p.pos++
		x, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if t2, ok := p.peek(); !ok || t2.kind != ")" {
			return nil, fmt.Errorf("condition: missing )")
		}
		p.pos++
		return x, nil
	}
	return p.parseComparison()
}

func legacyAtom(t condTok) (*ValueRef, bool, error) {
	// returns value ref, isNumeric, error
	switch t.kind {
	case "number":
		var num json.Number = json.Number(t.text)
		return &ValueRef{Literal: num}, true, nil
	case "ident":
		switch t.text {
		case "true":
			return &ValueRef{Literal: true}, false, nil
		case "false":
			return &ValueRef{Literal: false}, false, nil
		case "has_desktop", "env.has_desktop", "desktop":
			return &ValueRef{Field: "env.has_desktop"}, false, nil
		case "is_admin", "env.is_admin":
			return &ValueRef{Field: "env.is_admin"}, false, nil
		case "os.major", "os_major":
			return &ValueRef{Field: "os.major"}, true, nil
		case "os.minor", "os_minor":
			return &ValueRef{Field: "os.minor"}, true, nil
		case "os.build", "os_build":
			return &ValueRef{Field: "os.build"}, true, nil
		case "os.uptime", "uptime_seconds":
			return &ValueRef{Field: "os.uptime"}, true, nil
		}
		if strings.Contains(t.text, ".") {
			return &ValueRef{Field: t.text}, false, nil
		}
		return nil, false, fmt.Errorf("condition: unknown identifier %q", t.text)
	}
	return nil, false, fmt.Errorf("condition: unexpected token %q", t.text)
}

func (p *condParser) parseComparison() (*ConditionNode, error) {
	t, ok := p.peek()
	if !ok {
		return nil, fmt.Errorf("condition: expected value")
	}
	p.pos++
	lhs, isNum, err := legacyAtom(t)
	if err != nil {
		return nil, err
	}
	if op, ok := p.peek(); ok && op.kind == "op" {
		var mapped string
		switch op.text {
		case ">":
			mapped = "gt"
		case "<":
			mapped = "lt"
		case ">=":
			mapped = "gte"
		case "<=":
			mapped = "lte"
		case "==":
			mapped = "eq"
		case "!=":
			mapped = "neq"
		}
		if mapped != "" {
			p.pos++
			rhsTok, ok := p.peek()
			if !ok {
				return nil, fmt.Errorf("condition: expected right operand")
			}
			p.pos++
			rhs, _, err := legacyAtom(rhsTok)
			if err != nil {
				return nil, err
			}
			var rhsVal any
			if rhs.Field != "" {
				rhsVal = map[string]any{"field": rhs.Field}
			} else {
				rhsVal = rhs.Literal
			}
			return &ConditionNode{Op: mapped, LHS: lhs, RHS: rhsVal}, nil
		}
	}
	// Bare atom: boolean truthiness.
	if lhs.Field != "" {
		if isNum {
			return &ConditionNode{Op: "neq", LHS: lhs, RHS: 0}, nil
		}
		return &ConditionNode{Op: "eq", LHS: lhs, RHS: true}, nil
	}
	if lhs.Literal != nil {
		if isNum {
			return &ConditionNode{Op: "neq", LHS: lhs, RHS: 0}, nil
		}
		return &ConditionNode{Op: "eq", LHS: lhs, RHS: true}, nil
	}
	return nil, fmt.Errorf("condition: empty expression")
}
