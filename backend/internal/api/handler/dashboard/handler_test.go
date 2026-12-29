package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"phishguard/internal/api/dto"
	"phishguard/internal/doctime"
	domainperson "phishguard/internal/domain/person"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
)

func TestDashboardSummaryCommandCenterTelemetry(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "dash.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)

	fin, err := st.CreateUnit(ctx, store.OrgUnit{Name: "Finance"})
	if err != nil {
		t.Fatalf("create finance unit: %v", err)
	}
	eng, err := st.CreateUnit(ctx, store.OrgUnit{Name: "Engineering"})
	if err != nil {
		t.Fatalf("create eng unit: %v", err)
	}

	pFin, err := st.CreatePerson(ctx, store.Person{
		DisplayName: "Fin One", Status: "active",
		Addresses: []domainperson.Address{{Address: "fin1@corp.local", Kind: "work", IsPrimary: true}},
	})
	if err != nil {
		t.Fatalf("create fin person: %v", err)
	}
	if _, err := st.AssignMembership(ctx, store.Membership{PersonID: pFin.ID, OrgUnitID: fin.ID, IsPrimary: true}); err != nil {
		t.Fatalf("assign fin membership: %v", err)
	}
	pEng, err := st.CreatePerson(ctx, store.Person{
		DisplayName: "Eng One", Status: "active",
		Addresses: []domainperson.Address{{Address: "eng1@corp.local", Kind: "work", IsPrimary: true}},
	})
	if err != nil {
		t.Fatalf("create eng person: %v", err)
	}
	if _, err := st.AssignMembership(ctx, store.Membership{PersonID: pEng.ID, OrgUnitID: eng.ID, IsPrimary: true}); err != nil {
		t.Fatalf("assign eng membership: %v", err)
	}

	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "Live Q4 Drill", Status: string(store.StatusRunning),
	})
	if err != nil {
		t.Fatalf("create campaign: %v", err)
	}
	if _, _, err := st.AddTargetsByPersonIDs(ctx, camp.ID, []string{pFin.ID, pEng.ID}); err != nil {
		t.Fatalf("add targets: %v", err)
	}
	added, _, err := st.ListTargets(ctx, camp.ID, 1, 10)
	if err != nil || len(added) != 2 {
		t.Fatalf("list targets: %v (%d)", err, len(added))
	}
	var finTarget, engTarget store.CampaignTarget
	for _, tg := range added {
		if tg.Email == "fin1@corp.local" {
			finTarget = tg
		} else {
			engTarget = tg
		}
	}
	if err := st.MarkTargetsDeliveredExternally(ctx, camp.ID, []string{finTarget.ID, engTarget.ID}); err != nil {
		t.Fatalf("mark delivered: %v", err)
	}

	now := time.Now().UTC()
	// Write 4 human events + 1 scanner event (should return latest 3 human events only)
	events := []store.CampaignEvent{
		{CampaignID: camp.ID, TargetID: engTarget.ID, EventType: "email_opened", CreatedAt: doctime.New(now.Add(-4 * time.Minute))},
		{CampaignID: camp.ID, TargetID: finTarget.ID, EventType: "email_opened", CreatedAt: doctime.New(now.Add(-3 * time.Minute))},
		{CampaignID: camp.ID, TargetID: finTarget.ID, EventType: "link_clicked", CreatedAt: doctime.New(now.Add(-2 * time.Minute))},
		{CampaignID: camp.ID, TargetID: finTarget.ID, EventType: "form_submitted", CreatedAt: doctime.New(now.Add(-1 * time.Minute))},
		{CampaignID: camp.ID, TargetID: engTarget.ID, EventType: "link_clicked", ScannerSuspected: 1, CreatedAt: doctime.New(now)},
	}
	for _, ev := range events {
		if err := st.WriteCampaignEvent(ctx, ev); err != nil {
			t.Fatalf("write event: %v", err)
		}
	}

	h := New(st)
	rec := httptest.NewRecorder()
	h.Summary(rec, httptest.NewRequest(http.MethodGet, "/api/dashboard/summary", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("Summary status = %d: %s", rec.Code, rec.Body.String())
	}
	var res dto.DashboardSummaryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if len(res.LiveCampaigns) != 1 || res.LiveCampaigns[0].Campaign.ID != camp.ID {
		t.Fatalf("expected 1 live campaign, got %+v", res.LiveCampaigns)
	}
	hits := res.LiveCampaigns[0].RecentHits
	if len(hits) != 3 {
		t.Fatalf("expected 3 recent human hits, got %d: %+v", len(hits), hits)
	}
	if hits[0].EventType != "form_submitted" || hits[0].TargetEmail != "fin1@corp.local" {
		t.Fatalf("expected latest hit to be fin1 form_submitted, got %+v", hits[0])
	}
	if len(res.TopRiskOrgUnits) != 2 {
		t.Fatalf("expected 2 org units in TopRiskOrgUnits, got %+v", res.TopRiskOrgUnits)
	}
	if res.TopRiskOrgUnits[0].OrgUnitID != fin.ID || res.TopRiskOrgUnits[0].SubmitRate != 100 {
		t.Fatalf("expected Finance ranked #1 with 100%% submit rate, got %+v", res.TopRiskOrgUnits[0])
	}
	if len(res.RecentCampaignTrend) != 1 || res.RecentCampaignTrend[0].SubmitRate != 50 {
		t.Fatalf("expected 1 trend point with 50%% submit rate, got %+v", res.RecentCampaignTrend)
	}
}
