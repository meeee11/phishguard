package model

import (
	"encoding/json"
	"fmt"
)

// SchemaForKind returns the Draft 2020-12 JSON Schema for a versioned
// declarative resource kind. The same schema is consumed by the frontend
// renderer/validator and the LLM draft generation pipeline.
func SchemaForKind(kind string, c *Catalog) (json.RawMessage, error) {
	if c == nil {
		c = NewCatalog()
	}
	var schema map[string]any
	switch kind {
	case KindBehavior:
		schema = behaviorSchema(c)
	case KindTransport:
		schema = transportSchema()
	case KindPackaging:
		schema = packagingSchema()
	case KindRecipe:
		schema = recipeSchema()
	default:
		return nil, fmt.Errorf("unknown schema kind %q", kind)
	}
	return json.Marshal(schema)
}

func schemaBase(kind, title string) map[string]any {
	return map[string]any{
		"$schema":              "https://json-schema.org/draft/2020-12/schema",
		"$id":                  "https://phishguard.local/schemas/v4/" + kind + ".schema.json",
		"title":                title,
		"type":                 "object",
		"additionalProperties": false,
	}
}

func conditionDefs() map[string]any {
	return map[string]any{
		"condition": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []any{"op"},
			"properties": map[string]any{
				"op": map[string]any{"type": "string", "enum": []any{"and", "or", "not", "eq", "neq", "contains", "regex", "gt", "gte", "lt", "lte", "exists"}},
				"lhs": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties": map[string]any{
						"field":   map[string]any{"type": "string", "minLength": 1},
						"literal": map[string]any{},
					},
				},
				"rhs":              map[string]any{},
				"case_insensitive": map[string]any{"type": "boolean"},
				"nodes":            map[string]any{"type": "array", "items": map[string]any{"$ref": "#/$defs/condition"}},
			},
		},
	}
}

func behaviorSchema(c *Catalog) map[string]any {
	moduleTypes := make([]any, 0, 16)
	for _, m := range c.StaticModules() {
		moduleTypes = append(moduleTypes, m.ID)
	}
	actionTypes := make([]any, 0, 16)
	for _, a := range c.Actions() {
		actionTypes = append(actionTypes, a.Type)
	}
	s := schemaBase(KindBehavior, "BehaviorProfile v4")
	s["$defs"] = conditionDefs()
	s["required"] = []any{"schema_version", "modules", "actions"}
	s["properties"] = map[string]any{
		"schema_version": map[string]any{"type": "integer", "const": 4},
		"modules": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []any{"id", "type"},
				"properties": map[string]any{
					"id":     map[string]any{"type": "string", "pattern": "^[A-Za-z_][A-Za-z0-9_]*$"},
					"type":   map[string]any{"type": "string", "enum": moduleTypes},
					"params": map[string]any{"type": "object"},
					"fields": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		},
		"actions": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []any{"type"},
				"properties": map[string]any{
					"type":     map[string]any{"type": "string", "enum": actionTypes},
					"params":   map[string]any{"type": "object"},
					"when":     map[string]any{"$ref": "#/$defs/condition"},
					"on_error": map[string]any{"type": "string", "enum": []any{"abort", "continue"}},
				},
			},
		},
		"runtime": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"anti_vm":               map[string]any{"type": "boolean"},
				"sandbox_sleep_sec":     map[string]any{"type": "integer", "minimum": 0, "maximum": 3600},
				"wait_for_desktop":      map[string]any{"type": "boolean"},
				"execution_timeout_sec": map[string]any{"type": "integer", "minimum": 0, "maximum": 86400},
			},
		},
		"source_mode":   map[string]any{"type": "string", "enum": []any{"declarative", "custom"}},
		"custom_source": map[string]any{"type": "string"},
	}
	return s
}

func transportSchema() map[string]any {
	s := schemaBase(KindTransport, "TransportProfile v4")
	s["required"] = []any{"schema_version", "codec"}
	s["properties"] = map[string]any{
		"schema_version": map[string]any{"type": "integer", "const": 4},
		"builtin":        map[string]any{"type": "boolean"},
		"transport":      map[string]any{"type": "string", "enum": []any{"https_post"}},
		"method":         map[string]any{"type": "string", "enum": []any{"POST", "PUT"}},
		"path":           map[string]any{"type": "string", "pattern": "^/"},
		"headers":        map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
		"user_agent":     map[string]any{"type": "string"},
		"codec":          map[string]any{"type": "string", "enum": []any{"raw", "json_b64", "form_b64"}},
		"response": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"max_retries":     map[string]any{"type": "integer", "minimum": 0, "maximum": 20},
				"base_backoff_ms": map[string]any{"type": "integer", "minimum": 0},
				"max_backoff_ms":  map[string]any{"type": "integer", "minimum": 0},
				"jitter":          map[string]any{"type": "boolean"},
			},
		},
	}
	return s
}

func deliverySchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"nodes"},
		"properties": map[string]any{
			"schema_version": map[string]any{"type": "integer", "const": 4},
			"entry":          map[string]any{"type": "string"},
			"nodes": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []any{"id", "type"},
					"properties": map[string]any{
						"id":             map[string]any{"type": "string", "minLength": 1},
						"type":           map[string]any{"type": "string", "enum": []any{"executable", "document", "text", "shortcut"}},
						"filename":       map[string]any{"type": "string"},
						"directory":      map[string]any{"type": "string"},
						"name_transform": map[string]any{"type": "string"},
						"source":         map[string]any{"type": "string", "enum": []any{"", "runtime"}},
						"asset_id":       map[string]any{"type": "string"},
						"content":        map[string]any{"type": "string"},
						"target":         map[string]any{"type": "string"},
						"arguments":      map[string]any{"type": "string"},
						"working_dir":    map[string]any{"type": "string"},
						"description":    map[string]any{"type": "string"},
					},
				},
			},
			"container": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"type":          map[string]any{"type": "string", "enum": []any{"none", "zip"}},
					"filename":      map[string]any{"type": "string"},
					"compression":   map[string]any{"type": "string", "enum": []any{"deflate", "store"}},
					"encryption":    map[string]any{"type": "string", "enum": []any{"none", "aes256"}},
					"password_mode": map[string]any{"type": "string", "enum": []any{"none", "fixed", "per_target"}},
					"password":      map[string]any{"type": "string"},
				},
			},
		},
	}
}

func packagingSchema() map[string]any {
	s := schemaBase(KindPackaging, "PackagingProfile v4")
	s["required"] = []any{"schema_version", "delivery"}
	s["properties"] = map[string]any{
		"schema_version": map[string]any{"type": "integer", "const": 4},
		"metadata": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"icon_attachment_id":      map[string]any{"type": "string"},
				"resources_attachment_id": map[string]any{"type": "string"},
				"strip_manifest":          map[string]any{"type": "boolean"},
				"signature_attachment_id": map[string]any{"type": "string"},
				"version_info": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties": map[string]any{
						"file_description":  map[string]any{"type": "string"},
						"product_name":      map[string]any{"type": "string"},
						"company_name":      map[string]any{"type": "string"},
						"file_version":      map[string]any{"type": "string"},
						"product_version":   map[string]any{"type": "string"},
						"original_filename": map[string]any{"type": "string"},
					},
				},
			},
		},
		"delivery": deliverySchema(),
	}
	return s
}

func recipeSchema() map[string]any {
	refSchema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"id", "pin"},
		"properties": map[string]any{
			"id":       map[string]any{"type": "string", "minLength": 1},
			"revision": map[string]any{"type": "integer", "minimum": 0},
			"pin":      map[string]any{"type": "string", "enum": []any{"pinned", "latest"}},
		},
	}
	s := schemaBase(KindRecipe, "BuildRecipe v4")
	s["required"] = []any{"name", "arch", "refs"}
	s["properties"] = map[string]any{
		"name":        map[string]any{"type": "string", "minLength": 1},
		"description": map[string]any{"type": "string"},
		"arch":        map[string]any{"type": "string", "enum": []any{"x64", "x86"}},
		"refs": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []any{"behavior", "packaging"},
			"properties": map[string]any{
				"behavior":  refSchema,
				"packaging": refSchema,
				"transport": refSchema,
			},
		},
		"endpoint": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"listener_id":   map[string]any{"type": "string"},
				"callback_host": map[string]any{"type": "string"},
				"callback_port": map[string]any{"type": "integer", "minimum": 0, "maximum": 65535},
			},
		},
		"output_name": map[string]any{"type": "string"},
	}
	return s
}

// DefaultsResponse builds the example profiles served by /builder/defaults.
func DefaultProfiles() (BehaviorProfile, PackagingProfile) {
	behavior := BehaviorProfile{
		SchemaVersion: SchemaVersion,
		Modules: []ModuleInstance{
			{ID: "identity", Type: "system.identity", Fields: []string{"hostname", "username", "domain", "machine_id"}},
			{ID: "os", Type: "system.os", Fields: []string{"os_version", "os_major", "os_build", "uptime_seconds"}},
			{ID: "network", Type: "system.network", Fields: []string{"mac_addresses", "internal_ips"}},
			{ID: "screen", Type: "screen.capture", Params: json.RawMessage(`{"format":"jpeg","quality":75,"monitors":"all"}`)},
		},
		Actions: []ActionStep{
			{Type: "wait", Params: json.RawMessage(`{"ms":1000}`)},
			{Type: "collect", Params: json.RawMessage(`{"instances":["identity","os","network"]}`)},
			{Type: "collect", Params: json.RawMessage(`{"instances":["screen"]}`)},
			{Type: "send", Params: json.RawMessage(`{"what":"both"}`)},
			{Type: "exit", Params: json.RawMessage(`{"code":0}`)},
		},
		Runtime: RuntimeOptions{},
	}
	packaging := PackagingProfile{
		SchemaVersion: SchemaVersion,
		Delivery: DeliveryProfileConfig{
			SchemaVersion: SchemaVersion,
			Entry:         "exe",
			Nodes: []DeliveryNode{
				{ID: "exe", Type: "executable", Filename: "report.exe"},
			},
		},
	}
	return behavior, packaging
}
