package builtin

import (
	"testing"

	domainflow "phishguard/internal/domain/flow"
)

func TestBuiltInBlueprintsQualityAndIntegrity(t *testing.T) {
	bps := ListScenarioBlueprints()
	if len(bps) < 5 {
		t.Fatalf("expected at least 5 built-in blueprints, got %d", len(bps))
	}
	for _, summary := range bps {
		if summary.ID == "" || summary.Name == "" || summary.PageCount == 0 {
			t.Fatalf("blueprint summary %+v missing required fields", summary)
		}
		for _, locale := range []string{"zh", "en"} {
			kit, gotSummary, ok := GetScenarioBlueprint(summary.ID, locale)
			if !ok || kit.Scenario == nil || gotSummary.ID != summary.ID {
				t.Fatalf("GetScenarioBlueprint(%q, %q) failed", summary.ID, locale)
			}
			sc := kit.Scenario
			if sc.EntryPagePath == "" || sc.CompletionPath == "" || len(sc.Pages) != summary.PageCount {
				t.Fatalf("blueprint %s (%s) missing required scenario fields", summary.ID, locale)
			}
			for _, p := range sc.Pages {
				var expectedActs []string
				hasFb := false
				for _, tr := range p.Transitions {
					if tr.ActionType == string(domainflow.ActionFeedback) {
						hasFb = true
					}
					if tr.TriggerType == string(domainflow.TriggerButtonClick) {
						if act := domainflow.ParseTriggerConfig(tr.TriggerConfig).Action; act != "" {
							expectedActs = append(expectedActs, act)
						}
					}
				}
				rep := domainflow.AnalyzePageQuality(domainflow.PageQualityInput{
					Path:              p.Path,
					Title:             p.Title,
					PageType:          p.PageType,
					HTMLContent:       p.HTMLContent,
					ConfigJSON:        p.ConfigJSON,
					HasInlineFeedback: hasFb,
					ExpectedActions:   expectedActs,
				}, locale)
				if rep.Score < 95 || rep.ErrorCount > 0 {
					t.Errorf("blueprint %s (%s) page %s quality too low (score=%d): %+v", summary.ID, locale, p.Path, rep.Score, rep.Issues)
				}
			}
		}
	}
}

func TestBuiltInKitsAndPagePresetsIntegrity(t *testing.T) {
	for _, locale := range []string{"zh", "en"} {
		kits := ListKits(locale)
		if len(kits) < 10 {
			t.Fatalf("expected at least 10 built-in kits for %s, got %d", locale, len(kits))
		}
		for _, k := range kits {
			if k.ID == "" || k.Name == "" {
				t.Fatalf("kit (%s) missing id or name: %+v", locale, k)
			}
			got, ok := GetKit(k.ID, locale)
			if !ok || got.ID != k.ID {
				t.Fatalf("GetKit(%q, %q) failed", k.ID, locale)
			}
			if k.HasEmail && (k.Email == nil || k.Email.Subject == "" || k.Email.HTMLBody == "") {
				t.Errorf("kit %s (%s) declares HasEmail but lacks subject/html_body", k.ID, locale)
			}
			if k.HasScenario && (k.Scenario == nil || len(k.Scenario.Pages) == 0 || k.Scenario.EntryPagePath == "") {
				t.Errorf("kit %s (%s) declares HasScenario but lacks pages/entry_page_path", k.ID, locale)
			}
		}

		presets := ListPagePresets(locale)
		if len(presets) < 5 {
			t.Fatalf("expected at least 5 built-in page presets for %s, got %d", locale, len(presets))
		}
		for _, p := range presets {
			if p.ID == "" || p.Name == "" || p.DefaultPath == "" || p.HTMLContent == "" {
				t.Errorf("page preset (%s) missing required fields: %+v", locale, p)
			}
			rep := domainflow.AnalyzePageQuality(domainflow.PageQualityInput{
				Path:        p.DefaultPath,
				Title:       p.Name,
				PageType:    p.PageType,
				HTMLContent: p.HTMLContent,
				ConfigJSON:  p.ConfigJSON,
			}, locale)
			if rep.ErrorCount > 0 {
				t.Errorf("page preset %s (%s) has quality errors: %+v", p.ID, locale, rep.Issues)
			}
		}
	}
}
