package flow

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	domainflow "phishguard/internal/domain/flow"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/store"
)

func TestCompiledExpressionsAndHelpers(t *testing.T) {
	vars := &varLookup{maps: [8]map[string]string{nsInput: {
		"email": "alice@corp.test", "confirm": "alice@corp.test", "name": "你好世界",
		"age": "25", "role": "admin", "empty": "   ", "date": "2026-06-15", "bad_date": "not-a-date",
	}}}
	for _, tc := range []struct {
		name, raw string
		want      bool
	}{
		{"empty", "", true}, {"empty_obj", "{}", true}, {"empty_arr", "[]", true}, {"invalid_json", "{bad", false},
		{"eq_and_contains", `{"logic":"and","rules":[{"field":"$input.email","op":"eq","value":"alice@corp.test"},{"field":"$input.email","op":"contains","value":"@corp"},{"field":"$input.email","op":"starts_with","value":"alice"},{"field":"$input.email","op":"ends_with","value":".test"},{"field":"$input.email","op":"not_contains","value":"evil"},{"field":"$input.email","op":"neq","value":"bob"}]}`, true},
		{"or_and_not", `{"logic":"or","rules":[{"field":"$input.role","op":"eq","value":"guest"},{"logic":"not","rules":[{"field":"$input.role","op":"eq","value":"guest"}]}]}`, true},
		{"empty_checks", `{"logic":"and","rules":[{"field":"$input.empty","op":"is_empty"},{"field":"$input.email","op":"is_not_empty"}]}`, true},
		{"rune_length", `{"logic":"and","rules":[{"field":"$input.name","op":"length_eq","value":4},{"field":"$input.name","op":"length_gte","value":4},{"field":"$input.name","op":"length_lte","value":4},{"field":"$input.name","op":"length_gt","value":3},{"field":"$input.name","op":"length_lt","value":5}]}`, true},
		{"numeric_and_between", `{"logic":"and","rules":[{"field":"$input.age","op":"gt","value":20},{"field":"$input.age","op":"gte","value":25},{"field":"$input.age","op":"lt","value":30},{"field":"$input.age","op":"lte","value":25},{"field":"$input.age","op":"between","min":18,"max":30}]}`, true},
		{"in_small_and_set", `{"logic":"and","rules":[{"field":"$input.role","op":"in","value":["admin","ops"]},{"field":"$input.role","op":"in","value":["a","b","c","d","e","f","admin"]},{"field":"$input.role","op":"not_in","value":["guest","anon"]}]}`, true},
		{"regex_ok", `{"logic":"and","rules":[{"field":"$input.email","op":"regex","value":"^alice@.*\\.test$"},{"field":"$input.email","op":"regex","value":""}]}`, true},
		{"regex_invalid", `{"logic":"and","rules":[{"field":"$input.email","op":"regex","value":"[unclosed"}]}`, false},
		{"cross_fields", `{"logic":"and","rules":[{"field":"$input.email","op":"cross_eq","field_b":"$input.confirm"},{"field":"$input.email","op":"cross_neq","field_b":"$input.role"}]}`, true},
		{"date_ops", `{"logic":"and","rules":[{"field":"$input.date","op":"date_after","value":"2026-01-01"},{"field":"$input.date","op":"date_before","value":"2026-12-31"},{"field":"$input.date","op":"date_between","start":"2026-06-01","end":"2026-06-30"}]}`, true},
		{"date_invalid", `{"logic":"and","rules":[{"field":"$input.bad_date","op":"date_after","value":"2026-01-01"}]}`, false},
	} {
		ce := compileExpressionJSON(tc.raw)
		if got := ce != invalidExpr && ce.eval(vars); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	if _, ok := toInt(3.5); ok {
		t.Fatal("expected fractional float to fail toInt")
	}
	if v, ok := toInt(float64(7)); !ok || v != 7 {
		t.Fatalf("toInt(7.0) = (%d, %v), want (7, true)", v, ok)
	}
	if v, ok := toInt(" 42 "); !ok || v != 42 {
		t.Fatalf("toInt(\" 42 \") = (%d, %v), want (42, true)", v, ok)
	}
	if toString(json.Number("99")) != "99" {
		t.Fatal("toString(json.Number) edge check failed")
	}
	if h := TokenHash("abc"); len(h) != 64 || h != TokenHash("abc") {
		t.Fatalf("unexpected TokenHash=%q", h)
	}
}

func TestSubstituteVarsShellAndSessionCacheTTL(t *testing.T) {
	got := substituteVars("Hi {{.target.Name}} {{.flow.a}} {{.unknown}}", map[string]string{
		"target.Name": "<b>{{.flow.a}}</b>",
		"flow.a":      "val",
	})
	if got != "Hi &lt;b&gt;{{.flow.a}}&lt;/b&gt; val {{.unknown}}" {
		t.Fatalf("substituteVars = %q", got)
	}
	if StripUnfilledMarkers("x {{.a.b}} y") != "x  y" {
		t.Fatalf("StripUnfilledMarkers failed")
	}
	frag := EnsureDocumentShell("<form></form>", "A < B")
	if !strings.Contains(frag, "<!DOCTYPE html>") || !strings.Contains(frag, "<title>A &lt; B</title>") || !strings.Contains(frag, "<form></form>") {
		t.Fatalf("EnsureDocumentShell fragment = %s", frag)
	}
	if out := EnsureDocumentShell("<html><head></head><body>x</body></html>", "T"); !strings.Contains(out, "<head><title>T</title></head>") {
		t.Fatalf("EnsureDocumentShell head inject = %s", out)
	}
	if out := EnsureDocumentShell("<html><head><title>Keep</title></head><body>x</body></html>", "New"); !strings.Contains(out, "<title>Keep</title>") || strings.Contains(out, "New") {
		t.Fatalf("EnsureDocumentShell kept title = %s", out)
	}
	if out := EnsureDocumentShell("<html><body>x</body></html>", "T"); !strings.Contains(out, "<html><head><title>T</title></head><body>") {
		t.Fatalf("EnsureDocumentShell headless = %s", out)
	}

	c := newSessionCache(40*time.Millisecond, 20*time.Millisecond)
	defer c.stop()
	c.Set("k1", &store.FlowSession{ID: "s1", Status: "active"})
	if fs, nf, hit := c.getState("k1"); !hit || nf || fs == nil || fs.ID != "s1" {
		t.Fatalf("cache hit before ttl failed: %v %v %v", fs, nf, hit)
	}
	time.Sleep(70 * time.Millisecond)
	if fs, nf, hit := c.getState("k1"); hit || nf || fs != nil {
		t.Fatalf("cache should expire: %v %v %v", fs, nf, hit)
	}
}

func TestBuildFlowJSAndSandboxBridge(t *testing.T) {
	page := store.ScenarioPage{
		ID: "p1", PageType: "form",
		ConfigJSON: `{"tracking":{"mode":"only_selected","exclude_fields":["secret"],"rules":[{"match":"href","value":"/ok","track":true}]}}`,
	}
	pc := domainflow.ParsePageConfig(page.ConfigJSON)
	jsDefault := buildFlowJSWithConfig(page, pc, 0, "", scriptOptions{})
	if jsDefault != buildFlowJSWithConfig(page, pc, 0, "", scriptOptions{FlowPrefix: "flow", EventPrefix: "event"}) {
		t.Fatal("default and explicit /flow /event prefixes should emit identical JS")
	}
	rtFile, rtRaw, _, _ := ExternalRuntimeAsset()
	rtStr := string(rtRaw)
	for _, want := range []string{
		"u.origin !== location.origin", "input_typed", "input_blurred", "window.doSubmit",
		"{ cancelable: true, bubbles: true }", "setBusy(form, true)",
		"isExcludedField(el)", "keepalive: true", "auxclick", "a.href = buildNavURL(raw)",
	} {
		if !strings.Contains(rtStr, want) {
			t.Errorf("external runtime JS missing %q", want)
		}
	}
	if strings.Contains(rtStr, "window.__pgt") || strings.Contains(jsDefault, "window.__pgt") {
		t.Fatal("flow runtime must not emit window.__pgt")
	}
	if idx := strings.Index(rtStr, "'input_focused'"); idx < 0 || strings.Contains(rtStr[idx:idx+110], "el.value") {
		t.Fatal("input_focused must not capture el.value")
	}
	for _, want := range []string{`<script src="/assets/` + rtFile + `"></script>`, `window.__pgRun&&window.__pgRun(`, `"m":"only_selected"`, `"st":true`, `"tp":"t"`} {
		if !strings.Contains(jsDefault, want) {
			t.Errorf("buildFlowJSWithConfig missing %q in %s", want, jsDefault)
		}
	}
	custom := buildFlowJSWithConfig(page, pc, 5, "", scriptOptions{
		Behaviors:        domaintracking.Behaviors{domaintracking.BehaviorHeartbeat: false, domaintracking.BehaviorFocus: true},
		FlowPrefix:       "api/step",
		EventPrefix:      "telemetry",
		MountPrefix:      "/oa/",
		AutoTimerSeconds: 5,
		CookieSession:    true,
		TokenParam:       "state",
	})
	for _, want := range []string{`"fb":"/api/step/"`, `"eb":"/telemetry/"`, `"mp":"/oa"`, `"ds":5`, `"bm":1`, `"ck":true`, `"tp":"state"`} {
		if !strings.Contains(custom, want) {
			t.Errorf("custom buildFlowJSWithConfig missing %q in %s", want, custom)
		}
	}
	anon := buildFlowJSWithConfig(page, pc, 0, "", scriptOptions{Anonymous: true, CookieSession: true})
	if strings.Contains(anon, `"st":true`) {
		t.Error("anonymous cookie page must not set st:true")
	}
	sbHTML := injectSandboxBridge("<html><body><a href='/x'>x</a></BODY></html>", page)
	if !strings.Contains(sbHTML, "pg-sandbox-track") || strings.Index(sbHTML, "__pgSandboxBound") > strings.Index(strings.ToLower(sbHTML), "</body>") {
		t.Fatalf("injectSandboxBridge failed: %s", sbHTML)
	}
}
