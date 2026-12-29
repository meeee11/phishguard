package mcp

import (
	"reflect"
	"slices"
	"strings"
)

const maxSchemaDepth = 8

func schemaFor(t reflect.Type) map[string]any { return typeSchema(t, map[reflect.Type]bool{}, 0) }

func isJSONTextType(t reflect.Type) bool {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t != nil && t.PkgPath() == "phishguard/internal/api/dto" && t.Name() == "JSONText"
}

func jsonTextSchema(kind string) map[string]any {
	switch kind {
	case "object":
		return map[string]any{"oneOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "object"}}}
	case "array":
		return map[string]any{"oneOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "array"}}}
	default:
		return map[string]any{"oneOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "object"}, map[string]any{"type": "array"}}}
	}
}

func typeSchema(t reflect.Type, visiting map[reflect.Type]bool, depth int) map[string]any {
	if t == nil || depth > maxSchemaDepth {
		return map[string]any{}
	}
	if isJSONTextType(t) {
		return jsonTextSchema("")
	}
	switch t.Kind() {
	case reflect.Pointer:
		return typeSchema(t.Elem(), visiting, depth)
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return map[string]any{"type": "string"}
		}
		return map[string]any{"type": "array", "items": typeSchema(t.Elem(), visiting, depth+1)}
	case reflect.Map:
		if t.Key().Kind() == reflect.String {
			return map[string]any{"type": "object", "additionalProperties": typeSchema(t.Elem(), visiting, depth+1)}
		}
		return map[string]any{"type": "object"}
	case reflect.Struct:
		return structSchema(t, visiting, depth)
	}
	return map[string]any{}
}

func structSchema(t reflect.Type, visiting map[reflect.Type]bool, depth int) map[string]any {
	if t.PkgPath() == "phishguard/internal/doctime" {
		return map[string]any{"type": "number", "description": "UTC milliseconds since epoch"}
	}
	if visiting[t] {
		return map[string]any{}
	}
	visiting[t] = true
	defer delete(visiting, t)
	props := map[string]any{}
	var required []string
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if f.PkgPath != "" || tag == "-" {
			continue
		}
		parts := strings.Split(tag, ",")
		name := parts[0]
		if name == "" {
			name = f.Name
		}
		s := typeSchema(f.Type, visiting, depth+1)
		omitempty, mcpOpt := slices.Contains(parts[1:], "omitempty"), false
		for part := range strings.SplitSeq(f.Tag.Get("mcp"), ";") {
			switch part = strings.TrimSpace(part); {
			case part == "optional":
				mcpOpt = true
			case strings.HasPrefix(part, "json="):
				s = jsonTextSchema(strings.TrimSpace(strings.TrimPrefix(part, "json=")))
			case strings.HasPrefix(part, "enum="):
				var enums []string
				for val := range strings.SplitSeq(strings.TrimPrefix(part, "enum="), "|") {
					if val = strings.TrimSpace(val); val != "" {
						enums = append(enums, val)
					}
				}
				if len(enums) > 0 {
					s["enum"] = enums
				}
			case strings.HasPrefix(part, "desc="):
				if desc := strings.TrimSpace(strings.TrimPrefix(part, "desc=")); desc != "" {
					s["description"] = desc
				}
			}
		}
		if !omitempty && !mcpOpt && f.Type.Kind() != reflect.Pointer {
			required = append(required, name)
		}
		props[name] = s
	}
	out := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}
