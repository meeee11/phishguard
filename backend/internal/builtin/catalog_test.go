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
