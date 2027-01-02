package model

import (
	"encoding/json"
	"fmt"
)

// SchemaForKind returns the Draft 2020-12 JSON Schema for a versioned
// resource kind. The same schema is consumed by the frontend renderer/validator
// and the LLM draft generation pipeline.
func SchemaForKind(kind string) (json.RawMessage, error) {
	var schema map[string]any
	switch kind {
	case KindBehavior:
		schema = behaviorSchema()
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
		"$id":                  "https://phishguard.local/schemas/v1/" + kind + ".schema.json",
		"title":                title,
		"type":                 "object",
		"additionalProperties": false,
	}
}

const DefaultCustomSource = `#include "agent_runtime.h"

int main() {
    if (!agentrt::load_config()) return 11;
    // Read injected endpoint/transport from agentrt::config() and emit telemetry via agentrt::Sink.
    return 0;
}
`

func behaviorSchema() map[string]any {
	s := schemaBase(KindBehavior, "BehaviorProfile")
	s["required"] = []any{"schema_version", "custom_source"}
	presetKeys := CompilePresetKeys()
	presetEnum := make([]any, 0, len(presetKeys))
	for _, k := range presetKeys {
		presetEnum = append(presetEnum, k)
	}
	s["properties"] = map[string]any{
		"schema_version": map[string]any{"type": "integer", "const": SchemaVersion},
		"custom_source":  map[string]any{"type": "string", "minLength": 1},
		"compile": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"std":          map[string]any{"type": "string", "enum": []any{"c++17", "gnu++17", "c++20", "gnu++20"}},
				"optimization": map[string]any{"type": "string", "enum": []any{"O0", "O1", "O2", "O3", "Os"}},
				"subsystem":    map[string]any{"type": "string", "enum": []any{"windows", "console"}},
				"defines":      map[string]any{"type": "array", "maxItems": 64, "items": map[string]any{"type": "string", "maxLength": 192}},
				"include_dirs": map[string]any{"type": "array", "maxItems": 32, "items": map[string]any{"type": "string", "minLength": 1, "maxLength": 200}},
				"libraries":    map[string]any{"type": "array", "maxItems": 64, "items": map[string]any{"type": "string", "pattern": `^[A-Za-z0-9_][A-Za-z0-9_+-]{0,63}$`}},
				"flags_preset": map[string]any{"type": "array", "maxItems": 16, "items": map[string]any{"type": "string", "enum": presetEnum}},
			},
		},
		"files": map[string]any{
			"type":     "array",
			"maxItems": MaxWorkspaceFiles,
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []any{"path"},
				"properties": map[string]any{
					"path":           map[string]any{"type": "string", "minLength": 1, "maxLength": MaxWorkspacePathLen, "pattern": `^[^/\\:*?"<>|\x00-\x1f][^\\:*?"<>|\x00-\x1f]{0,199}$`},
					"content":        map[string]any{"type": "string"},
					"content_base64": map[string]any{"type": "string"},
				},
			},
		},
	}
	return s
}

func transportSchema() map[string]any {
	s := schemaBase(KindTransport, "TransportProfile")
	s["required"] = []any{"schema_version", "codec"}
	s["properties"] = map[string]any{
		"schema_version": map[string]any{"type": "integer", "const": SchemaVersion},
		"builtin":        map[string]any{"type": "boolean"},
		"transport":      map[string]any{"type": "string", "enum": []any{"https_post"}},
		"method":         map[string]any{"type": "string", "enum": []any{"POST", "PUT"}},
		"path":           map[string]any{"type": "string", "pattern": "^/[^?#\\s]*$"},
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
			"schema_version": map[string]any{"type": "integer", "const": SchemaVersion},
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
	s := schemaBase(KindPackaging, "PackagingProfile")
	s["required"] = []any{"schema_version", "delivery"}
	s["properties"] = map[string]any{
		"schema_version": map[string]any{"type": "integer", "const": SchemaVersion},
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
	s := schemaBase(KindRecipe, "BuildRecipe")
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

// DefaultProfiles builds the example profiles served by /builder/defaults.
func DefaultProfiles() (BehaviorProfile, PackagingProfile) {
	behavior := BehaviorProfile{SchemaVersion: SchemaVersion, CustomSource: DefaultCustomSource}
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
