package flow

import "testing"

func TestFlowCoreInvariants(t *testing.T) {
	if ValidatePipelineStep(PipelineStep{Type: "decision_http", URL: "https://1.1.1.1/check", FieldMap: map[string]string{"u": "$input.password"}}) == nil {
		t.Fatal("expected sensitive field rejection")
	}
	if err := ValidatePipelineStep(PipelineStep{Type: "decision_http", URL: "https://1.1.1.1/check", Method: "POST", FieldMap: map[string]string{"email": "$input.email"}}); err != nil {
		t.Fatalf("valid decision_http rejected: %v", err)
	}
	pipe := `{"steps":[{"type":"navigate","target_page_id":"p2","path":"old"}]}`
	out, changed, err := RewriteTransitionPageRefs(string(ActionPipeline), pipe, "p2", "old", "new")
	if err != nil || !changed || RemapTransitionPageIDs(string(ActionPipeline), out, map[string]string{"p2": "p3"}, nil) == out {
		t.Fatalf("rewrite/remap failed: out=%s changed=%v err=%v", out, changed, err)
	}
	fs := FlowSession{VariablesJSON: "{}"}
	fs.SetVariable("email", "a@b.c")
	fs.SetFlowVar("k", "v")
	if p, tot := fs.IncrementPageSubmitCount("p1"); p != 1 || tot != 1 || fs.GetPublicVariables()["email"] != "a@b.c" || fs.GetFlowVars()["k"] != "v" {
		t.Fatalf("session state mismatch: %+v", fs)
	}
	for _, bp := range BuiltInBlueprints() {
		if _, ok := GetBlueprint(bp.Summary.ID); !ok || len(bp.Pages) == 0 {
			t.Fatalf("invalid blueprint: %+v", bp.Summary)
		}
	}
}
