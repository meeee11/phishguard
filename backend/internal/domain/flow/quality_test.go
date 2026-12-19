package flow

import (
	"strings"
	"testing"
)

func TestExtractHTMLAndJSONHelpers(t *testing.T) {
	fencedHTML := "Here is your page:\n```html\n<!DOCTYPE html><html><head><title>Hi</title></head><body>OK</body></html>\n```\nHope this helps!"
	gotHTML := ExtractHTMLDocument(fencedHTML)
	if !strings.HasPrefix(gotHTML, "<!DOCTYPE html>") || !strings.HasSuffix(gotHTML, "</html>") {
		t.Fatalf("ExtractHTMLDocument unexpected: %q", gotHTML)
	}

	proseJSON := "Sure!\n```json\n{\"name\":\"Demo\",\"pages\":[{\"html_content\":\"<style>body{color:#111}</style>\"}]}\n```\nDone."
	gotJSON := ExtractJSONObject(proseJSON)
	if !strings.HasPrefix(gotJSON, "{\"name\":\"Demo\"") || !strings.HasSuffix(gotJSON, "}") {
		t.Fatalf("ExtractJSONObject unexpected: %q", gotJSON)
	}

	doc := `<!DOCTYPE html><html><head><meta charset="utf-8"><title>T</title></head><body></body></html>`
	withVP := EnsureViewportMeta(doc)
	if !strings.Contains(withVP, `name="viewport"`) {
		t.Fatalf("EnsureViewportMeta did not inject viewport: %q", withVP)
	}
	if EnsureViewportMeta(withVP) != withVP {
		t.Fatalf("EnsureViewportMeta should be idempotent")
	}
}

func TestAnalyzePageQuality(t *testing.T) {
	cleanHTML := `<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.page.Title}}</title><style>body{margin:0}input:focus-visible,button:focus-visible{outline:2px solid #1e40af}</style></head><body><form method="POST"><label for="e">Email</label><input id="e" name="email" value="{{.target.Email}}"><div data-flow-error style="display:none"></div><button type="submit">Go</button></form></body></html>`
	rep := AnalyzePageQuality(PageQualityInput{
		Path:              "verify",
		Title:             "Verify",
		PageType:          string(PageForm),
		HTMLContent:       cleanHTML,
		ConfigJSON:        `{"submit_policy":"allow_retry"}`,
		HasInlineFeedback: true,
	})
	if rep.Score != 100 || len(rep.Issues) != 0 {
		t.Fatalf("clean page should score 100 with 0 issues, got score=%d issues=%+v", rep.Score, rep.Issues)
	}

	flawedHTML := `<!DOCTYPE html><html><head><link rel="stylesheet" href="https://cdn.example.com/a.css"></head><body><p>Hello {{name}} {{.flow.email}}</p><form action="https://evil.example/post" onsubmit="return false"><input type="text"></form></body></html>`
	bad := AnalyzePageQuality(PageQualityInput{
		Path:              "broken",
		Title:             "Broken",
		PageType:          string(PageForm),
		HTMLContent:       flawedHTML,
		ConfigJSON:        `{"submit_policy":"allow_retry"}`,
		HasInlineFeedback: true,
		ExpectedActions:   []string{"confirm"},
	})
	wantCodes := map[string]bool{
		"missing_viewport":          false,
		"external_asset_dependency": false,
		"unknown_template_var":      false,
		"form_external_action":      false,
		"form_submit_hijack":        false,
		"form_input_missing_name":   false,
		"form_missing_submit_btn":   false,
		"retry_missing_error_slot":  false,
		"missing_action_trigger":    false,
	}
	for _, iss := range bad.Issues {
		if _, ok := wantCodes[iss.Code]; ok {
			wantCodes[iss.Code] = true
		}
	}
	for code, seen := range wantCodes {
		if !seen {
			t.Errorf("expected quality issue %q not detected; got %+v", code, bad.Issues)
		}
	}
	if bad.Score >= 40 {
		t.Fatalf("flawed page score too high: %d", bad.Score)
	}

	trunc := AnalyzePageQuality(PageQualityInput{
		Path:        "trunc",
		Title:       "Truncated",
		PageType:    string(PageStatic),
		HTMLContent: `<!DOCTYPE html><html><head><meta name="viewport" content="width=device-width, initial-scale=1"><style>{{.theme_css}}</style></head><body><main>half`,
	})
	hasTrunc, hasThemeVar := false, false
	for _, iss := range trunc.Issues {
		if iss.Code == "truncated_html" {
			hasTrunc = true
		}
		if iss.Code == "unknown_template_var" && strings.Contains(iss.Params["vars"], ".theme_css") {
			hasThemeVar = true
		}
	}
	if !hasTrunc || !hasThemeVar {
		t.Fatalf("expected truncated_html + .theme_css unknown var, got %+v", trunc.Issues)
	}

	sloppy := AnalyzePageQuality(PageQualityInput{
		Path:        "slop",
		Title:       "Slop",
		PageType:    string(PageForm),
		HTMLContent: `<!DOCTYPE html><html><head><meta name="viewport" content="width=device-width, initial-scale=1"><style>.hero{background:linear-gradient(135deg,#6366f1,#9333ea);filter:blur(24px)}.btn{transition:all .2s}</style></head><body><h1>🔒 Security</h1><form method="POST"><input name="email" /><button type="submit">Go</button></form></body></html>`,
	})
	slopCodes := map[string]bool{}
	for _, iss := range sloppy.Issues {
		slopCodes[iss.Code] = true
	}
	for _, want := range []string{"slop_transition_all", "slop_emoji_ui", "slop_gradient_blur", "missing_focus_visible"} {
		if !slopCodes[want] {
			t.Errorf("expected sloplint check %q, got %+v", want, sloppy.Issues)
		}
	}
}

func TestBuiltInBlueprintsQualityAndIntegrity(t *testing.T) {
	bps := BuiltInBlueprints()
	if len(bps) < 5 {
		t.Fatalf("expected at least 5 built-in blueprints, got %d", len(bps))
	}
	for _, bp := range bps {
		if bp.Summary.ID == "" || bp.EntryPagePath == "" || bp.CompletionPath == "" {
			t.Fatalf("blueprint %+v missing required fields", bp.Summary)
		}
		for _, p := range bp.Pages {
			var expectedActs []string
			hasFb := false
			for _, tr := range p.Transitions {
				if tr.ActionType == string(ActionFeedback) || tr.ActionType == string(ActionAlert) {
					hasFb = true
				}
				if tr.TriggerType == string(TriggerButtonClick) {
					if act := ParseTriggerConfig(tr.TriggerConfig).Action; act != "" {
						expectedActs = append(expectedActs, act)
					}
				}
			}
			rep := AnalyzePageQuality(PageQualityInput{
				Path:              p.Path,
				Title:             p.Title,
				PageType:          p.PageType,
				HTMLContent:       p.HTMLContent,
				ConfigJSON:        p.ConfigJSON,
				HasInlineFeedback: hasFb,
				ExpectedActions:   expectedActs,
			})
			if rep.Score < 95 || rep.ErrorCount > 0 {
				t.Errorf("blueprint %s page %s quality too low (score=%d): %+v", bp.Summary.ID, p.Path, rep.Score, rep.Issues)
			}
		}
	}
}
