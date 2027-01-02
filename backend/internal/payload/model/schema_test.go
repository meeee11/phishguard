package model

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestJSONSchemaGoldenSnapshots(t *testing.T) {
	for _, kind := range []string{KindBehavior, KindTransport, KindPackaging, KindRecipe} {
		raw, err := SchemaForKind(kind)
		if err != nil {
			t.Fatalf("schema %s: %v", kind, err)
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, raw, "", "  "); err != nil {
			t.Fatalf("schema %s indent: %v", kind, err)
		}
		pretty.WriteByte('\n')
		path := filepath.Join("testdata", "schema_"+kind+".v1.json")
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
		if !bytes.Equal(pretty.Bytes(), bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
			t.Fatalf("schema %s drifted from golden snapshot; regenerate with UPDATE_SCHEMA_SNAPSHOTS=1 after intentional changes", kind)
		}
		var parsed map[string]any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("schema %s invalid JSON: %v", kind, err)
		}
		if parsed["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
			t.Fatalf("schema %s draft mismatch", kind)
		}
		if kind == KindBehavior {
			props, _ := parsed["properties"].(map[string]any)
			if props["custom_source"] == nil || props["modules"] != nil || props["actions"] != nil {
				t.Fatalf("behavior schema must be custom C++ only: %v", props)
			}
		}
	}
}

func TestBehaviorProfileValidation(t *testing.T) {
	valid := BehaviorProfile{SchemaVersion: SchemaVersion, CustomSource: "int main() { return 0; }"}
	if err := ValidateBehaviorProfile(&valid); err != nil {
		t.Fatalf("valid custom behavior rejected: %v", err)
	}
	empty := BehaviorProfile{SchemaVersion: SchemaVersion}
	if err := ValidateBehaviorProfile(&empty); err == nil {
		t.Fatal("empty custom source should be rejected")
	}
}
