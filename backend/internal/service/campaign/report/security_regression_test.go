package report

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"phishguard/internal/store"
	"phishguard/pkg/i18n"
)

// R3-30 & R3-31: English department finding must print "clicked of denom" (not inverted),
// and appendix truncation notice must print MaxAppendixRows (not omitted count).
func TestReportEnglishDeptFindingAndAppendixNotice(t *testing.T) {
	subs := make([]Submission, 12)
	for i := range subs {
		subs[i] = Submission{
			Email:       fmt.Sprintf("u%d@x.test", i),
			Department:  "Finance",
			SubmittedAt: fmt.Sprintf("2026-06-01T10:%02d:00Z", i),
			Fields:      map[string]string{"password": "[REDACTED:len=8]"},
		}
	}
	data := Data{
		Campaign: store.Campaign{
			ID: "c1", Name: "Q2 Drill", OrgName: "Acme", Status: "completed",
		},
		Funnel: store.CampaignFunnel{
			TargetTotal: 200, Sent: 200, Opened: 80, Clicked: 30, Submitted: 12,
		},
		OrgUnits: []store.OrgUnitStat{
			{OrgUnitID: "u1", Path: "Finance", Targets: 100, Sent: 100, Clicked: 25, Submitted: 10},
			{OrgUnitID: "u2", Path: "Ops", Targets: 100, Sent: 100, Clicked: 5, Submitted: 2},
		},
		Submissions:     subs,
		MaxAppendixRows: 5,
	}

	res, err := Build(i18n.WithLang(context.Background(), i18n.EN), data, FormatHTML)
	if err != nil {
		t.Fatalf("Build HTML: %v", err)
	}
	html := string(res.Bytes)
	if !strings.Contains(html, "25 of its 100 people clicked") {
		t.Errorf("expected English dept finding '25 of its 100 people clicked', got HTML without it")
	}
	if strings.Contains(html, "100 of its 25 people clicked") {
		t.Errorf("English dept finding inverted total and clicked counts")
	}
	if !strings.Contains(html, "lists only the first 5 rows") {
		t.Errorf("expected appendix notice 'lists only the first 5 rows' (MaxAppendixRows=5, not omitted=7)")
	}
}
