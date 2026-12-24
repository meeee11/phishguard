package model

import (
	"encoding/json"
	"math"
	"regexp"
	"strings"
)

// FieldLookup resolves a dotted condition field reference. ok=false means the
// field is absent from the current observation context (semantically null).
type FieldLookup func(field string) (value any, ok bool)

// EvalConditionMap evaluates a ConditionNode against a flat field map.
func EvalConditionMap(node *ConditionNode, fields map[string]any) bool {
	return EvalCondition(node, func(field string) (any, bool) {
		v, ok := fields[field]
		return v, ok
	})
}

// EvalCondition implements the v4 condition semantics shared by server-side
// validation/vectors and the generated runtime:
//   - absent fields evaluate to null; exists/eq/contains/regex return false,
//     neq returns true iff rhs is not null;
//   - eq/neq only compare equal runtime types (string/int64/bool);
//   - case_insensitive folds ASCII letters for eq/neq/contains;
//   - and/or/not short-circuit.
func EvalCondition(node *ConditionNode, lookup FieldLookup) bool {
	if node == nil || lookup == nil {
		return false
	}
	switch node.Op {
	case "and":
		for i := range node.Nodes {
			if !EvalCondition(&node.Nodes[i], lookup) {
				return false
			}
		}
		return len(node.Nodes) > 0
	case "or":
		for i := range node.Nodes {
			if EvalCondition(&node.Nodes[i], lookup) {
				return true
			}
		}
		return false
	case "not":
		if len(node.Nodes) != 1 {
			return false
		}
		return !EvalCondition(&node.Nodes[0], lookup)
	}

	lv, lfound := evalOperand(node.LHS, lookup)
	var rv any
	var rfound bool
	if ref, ok := rhsFieldRef(node.RHS); ok {
		rv, rfound = evalOperand(&ValueRef{Field: ref}, lookup)
	} else {
		rv, rfound = normalizeLiteral(node.RHS), node.RHS != nil
	}

	switch node.Op {
	case "exists":
		return lfound
	case "eq":
		return lfound && rfound && lv != nil && rv != nil && valuesEqual(lv, rv, node.CaseInsensitive)
	case "neq":
		if !lfound {
			return rfound && rv != nil
		}
		if !rfound {
			return lv != nil
		}
		if lv == nil || rv == nil {
			return lv != nil || rv != nil
		}
		return !valuesEqual(lv, rv, node.CaseInsensitive)
	case "contains":
		ls, lok := lv.(string)
		rs, rok := rv.(string)
		if !lfound || !rfound || !lok || !rok {
			return false
		}
		if node.CaseInsensitive {
			ls, rs = asciiLower(ls), asciiLower(rs)
		}
		return strings.Contains(ls, rs)
	case "regex":
		ls, lok := lv.(string)
		rs, rok := rv.(string)
		if !lfound || !rfound || !lok || !rok {
			return false
		}
		re, err := regexp.Compile(rs)
		if err != nil {
			return false
		}
		return re.MatchString(ls)
	case "gt", "gte", "lt", "lte":
		if !lfound || !rfound || lv == nil || rv == nil {
			return false
		}
		cmp, ok := compareTyped(lv, rv)
		if !ok {
			return false
		}
		switch node.Op {
		case "gt":
			return cmp > 0
		case "gte":
			return cmp >= 0
		case "lt":
			return cmp < 0
		default:
			return cmp <= 0
		}
	}
	return false
}

func evalOperand(ref *ValueRef, lookup FieldLookup) (any, bool) {
	if ref == nil {
		return nil, false
	}
	if ref.Field != "" {
		v, ok := lookup(ref.Field)
		if !ok {
			return nil, false
		}
		return normalizeLiteral(v), true
	}
	if ref.Literal == nil {
		return nil, false
	}
	return normalizeLiteral(ref.Literal), true
}

func rhsFieldRef(rhs any) (string, bool) {
	switch m := rhs.(type) {
	case map[string]any:
		if len(m) == 1 {
			if f, ok := m["field"].(string); ok && f != "" {
				return f, true
			}
		}
	case map[string]string:
		if len(m) == 1 {
			if f, ok := m["field"]; ok && f != "" {
				return f, true
			}
		}
	}
	return "", false
}

func normalizeLiteral(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		if f, err := x.Float64(); err == nil {
			return f
		}
		return nil
	case int:
		return int64(x)
	case int8:
		return int64(x)
	case int16:
		return int64(x)
	case int32:
		return int64(x)
	case int64:
		return x
	case uint:
		return int64(x)
	case uint8:
		return int64(x)
	case uint16:
		return int64(x)
	case uint32:
		return int64(x)
	case uint64:
		if x <= math.MaxInt64 {
			return int64(x)
		}
		return float64(x)
	case float32:
		return normalizeFloat(float64(x))
	case float64:
		return normalizeFloat(x)
	default:
		return v
	}
}

func normalizeFloat(f float64) any {
	if math.Trunc(f) == f && f >= math.MinInt64 && f <= math.MaxInt64 {
		return int64(f)
	}
	return f
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

func valuesEqual(a, b any, caseInsensitive bool) bool {
	switch av := a.(type) {
	case string:
		bv, ok := b.(string)
		if !ok {
			return false
		}
		if caseInsensitive {
			return asciiLower(av) == asciiLower(bv)
		}
		return av == bv
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case int64:
		bv, ok := b.(int64)
		return ok && av == bv
	case float64:
		bv, ok := b.(float64)
		return ok && av == bv
	}
	return false
}

func compareTyped(a, b any) (int, bool) {
	switch av := a.(type) {
	case int64:
		bv, ok := b.(int64)
		if !ok {
			return 0, false
		}
		switch {
		case av < bv:
			return -1, true
		case av > bv:
			return 1, true
		default:
			return 0, true
		}
	case float64:
		bv, ok := b.(float64)
		if !ok {
			return 0, false
		}
		switch {
		case av < bv:
			return -1, true
		case av > bv:
			return 1, true
		default:
			return 0, true
		}
	}
	return 0, false
}
