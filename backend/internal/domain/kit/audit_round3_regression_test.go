package kit

import (
	"encoding/json"
	"strings"
	"testing"
)

// R3-16: DrillKit.Normalize must initialize nil Transitions slices so JSON export
// never emits "transitions": null (which breaks re-import under strict null rejection).
func TestDrillKitNormalizeInitializesNilTransitions(t *testing.T) {
	k := DrillKit{
		Name: "Roundtrip Kit",
		Scenario: &ScenarioSnapshot{
			Name: "sc",
			Pages: []ScenarioPageSnapshot{
				{Path: "done", Title: "Done", PageType: "static", HTMLContent: "<p>ok</p>", Transitions: nil},
			},
		},
	}
	k.Normalize()
	if k.Scenario.Pages[0].Transitions == nil {
		t.Fatal("expected Transitions to be normalized to non-nil empty slice")
	}
	raw, err := json.Marshal(k)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"transitions":null`) {
		t.Fatalf("serialized DrillKit contains transitions:null: %s", raw)
	}
}
