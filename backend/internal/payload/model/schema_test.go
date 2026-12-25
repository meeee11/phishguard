package model

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestJSONSchemaGoldenSnapshots(t *testing.T) {
	c := NewCatalog()
	for _, kind := range []string{KindBehavior, KindTransport, KindPackaging, KindRecipe} {
		raw, err := SchemaForKind(kind, c)
		if err != nil {
			t.Fatalf("schema %s: %v", kind, err)
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, raw, "", "  "); err != nil {
			t.Fatalf("schema %s indent: %v", kind, err)
		}
		pretty.WriteByte('\n')
		path := filepath.Join("testdata", "schema_"+kind+".v4.json")
		if os.Getenv("UPDATE_SCHEMA_SNAPSHOTS") == "1" {
			if err := os.MkdirAll("testdata", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, pretty.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read snapshot %s: %v", path, err)
		}
		if !bytes.Equal(pretty.Bytes(), want) {
			t.Fatalf("schema %s drifted from golden snapshot; regenerate with UPDATE_SCHEMA_SNAPSHOTS=1 after intentional changes", kind)
		}
		// Draft 2020-12 marker and recursive condition definition must survive.
		var parsed map[string]any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("schema %s invalid JSON: %v", kind, err)
		}
		if parsed["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
			t.Fatalf("schema %s draft mismatch", kind)
		}
		if kind == KindBehavior {
			defs, _ := parsed["$defs"].(map[string]any)
			cond, _ := defs["condition"].(map[string]any)
			props, _ := cond["properties"].(map[string]any)
			if props["case_insensitive"] == nil || props["nodes"] == nil {
				t.Fatalf("condition schema missing case_insensitive/nodes: %v", props)
			}
		}
	}
}

func TestConditionEvaluatorEdgeCases(t *testing.T) {
	fields := map[string]any{
		"id.hostname": "WS-FIN-01",
		"id.domain":   "ACME",
		"os.build":    19045,
		"env.admin":   true,
	}
	cases := []struct {
		name string
		node ConditionNode
		want bool
	}{
		{"missing eq false", ConditionNode{Op: "eq", LHS: &ValueRef{Field: "id.none"}, RHS: "x"}, false},
		{"missing neq true", ConditionNode{Op: "neq", LHS: &ValueRef{Field: "id.none"}, RHS: "x"}, true},
		{"missing neq null false", ConditionNode{Op: "neq", LHS: &ValueRef{Field: "id.none"}}, false},
		{"exists", ConditionNode{Op: "exists", LHS: &ValueRef{Field: "id.hostname"}}, true},
		{"ci eq", ConditionNode{Op: "eq", LHS: &ValueRef{Field: "id.domain"}, RHS: "acme", CaseInsensitive: true}, true},
		{"eq type strict", ConditionNode{Op: "eq", LHS: &ValueRef{Field: "os.build"}, RHS: "19045"}, false},
		{"contains ci", ConditionNode{Op: "contains", LHS: &ValueRef{Field: "id.hostname"}, RHS: "fin", CaseInsensitive: true}, true},
		{"regex", ConditionNode{Op: "regex", LHS: &ValueRef{Field: "id.hostname"}, RHS: `^WS-[A-Z]+-\d+$`}, true},
		{"and short-circuit", ConditionNode{Op: "and", Nodes: []ConditionNode{
			{Op: "eq", LHS: &ValueRef{Field: "env.admin"}, RHS: true},
			{Op: "exists", LHS: &ValueRef{Field: "id.none"}},
		}}, false},
	}
	for _, tc := range cases {
		if got := EvalConditionMap(&tc.node, fields); got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}

	// Legacy parser bare boolean/numeric literal semantics.
	for _, tc := range []struct {
		expr string
		want bool
	}{
		{"true", true},
		{"false", false},
		{"1", true},
		{"0", false},
		{"!false", true},
	} {
		node, err := ParseLegacyCondition(tc.expr)
		if err != nil {
			t.Fatalf("ParseLegacyCondition(%q): %v", tc.expr, err)
		}
		if got := EvalConditionMap(node, fields); got != tc.want {
			t.Errorf("ParseLegacyCondition(%q) evaluated to %v, want %v (node=%+v)", tc.expr, got, tc.want, node)
		}
	}
}
