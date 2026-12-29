package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"phishguard/internal/doctime"
)

// R3-01 [P0]: CampaignFirstTouchByDay and all 4 queries of GetCampaignWarRoomAggregates
// must execute cleanly on live (non-archived) campaigns without SQL syntax errors.
func TestLiveCampaignEventsSourceQueriesWorkWithoutArchive(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	acc, err := st.CreateSMTPAccount(ctx, SMTPAccount{Name: "a", Host: "127.0.0.1", Port: 25, TLSMode: "none", FromAddress: "a@x.test", Status: "active"})
	mustOK(t, err)
	tpl, err := st.CreateEmailTemplate(ctx, EmailTemplate{Name: "t", Subject: "s", HTMLBody: "<p>hi</p>", Status: "active"})
	mustOK(t, err)
	site, err := st.CreateSiteService(ctx, SiteService{Name: "s", ServingMode: "port", BindAddr: "127.0.0.1", Port: 18111, Scheme: "http", PublicURL: "http://127.0.0.1:18111"})
	mustOK(t, err)
	camp, err := st.CreateCampaign(ctx, Campaign{Name: "live-sql", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, SiteServiceID: site.ID, Status: "running"})
	mustOK(t, err)
	_, err = st.AddTargets(ctx, camp.ID, []string{"alice@x.test"})
	mustOK(t, err)
	targets, _, err := st.ListTargets(ctx, camp.ID, 1, 10)
	mustOK(t, err)
	tid := targets[0].ID

	base := time.Now().UTC().Add(-2 * time.Hour)
	for _, ev := range []CampaignEvent{
		{CampaignID: camp.ID, TargetID: tid, EventType: "email_sent", CreatedAt: doctime.New(base)},
		{CampaignID: camp.ID, TargetID: tid, EventType: "link_clicked", IP: "198.51.100.7", UserAgent: "Mozilla/5.0 Chrome/126", CreatedAt: doctime.New(base.Add(5 * time.Minute))},
		{CampaignID: camp.ID, TargetID: tid, EventType: "form_submitted", IP: "198.51.100.7", UserAgent: "Mozilla/5.0 Chrome/126", MetadataJSON: `{"fields":{"u":"a"}}`, CreatedAt: doctime.New(base.Add(10 * time.Minute))},
		{CampaignID: camp.ID, TargetID: tid, EventType: "payload_executed", IP: "198.51.100.7", UserAgent: "Mozilla/5.0 Chrome/126", CreatedAt: doctime.New(base.Add(15 * time.Minute))},
		{CampaignID: camp.ID, TargetID: tid, EventType: "link_clicked", IP: "203.0.113.9", ScannerSuspected: 1, CreatedAt: doctime.New(base.Add(6 * time.Minute))},
	} {
		mustOK(t, st.WriteCampaignEvent(ctx, ev))
	}

	days, err := st.CampaignFirstTouchByDay(ctx, camp.ID)
	mustOK(t, err)
	if len(days) < 3 {
		t.Fatalf("CampaignFirstTouchByDay on live campaign returned %d rows (%+v), want >= 3", len(days), days)
	}

	agg, err := st.GetCampaignWarRoomAggregates(ctx, camp.ID)
	mustOK(t, err)
	if len(agg.TargetTimings) != 1 || agg.PayloadExecuted != 1 || agg.ScannerInEvents != 1 || len(agg.IPStats) != 1 || len(agg.NonOpenUAs) != 1 {
		t.Fatalf("GetCampaignWarRoomAggregates on live campaign returned unexpected data: %+v", agg)
	}
}

// R3-19, R3-20, R3-42, R3-43: doctime bounds, AssignMembership is_primary guard,
// EndMembership future clamp, and overlap-free movePersonToUnitTx.
func TestMembershipRound3Invariants(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	// R3-19: doctime.Instant.Valid() rejects > maxEpochMillis.
	if doctime.New(time.UnixMilli(1700000000000000)).Valid() {
		t.Fatal("expected microsecond epoch timestamp (> year 9999) to have Valid() == false")
	}

	co, err := st.CreateUnit(ctx, OrgUnit{Kind: "company", Name: "InvCo"})
	mustOK(t, err)
	uA, err := st.CreateUnit(ctx, OrgUnit{Kind: "department", ParentID: co.ID, Name: "UnitA"})
	mustOK(t, err)
	uB, err := st.CreateUnit(ctx, OrgUnit{Kind: "department", ParentID: co.ID, Name: "UnitB"})
	mustOK(t, err)
	p, err := st.CreatePerson(ctx, Person{DisplayName: "Bob", Addresses: []PersonAddress{{Address: "bob@inv.test", IsPrimary: true}}})
	mustOK(t, err)

	activeA, err := st.AssignMembership(ctx, Membership{PersonID: p.ID, OrgUnitID: uA.ID, IsPrimary: true})
	mustOK(t, err)

	// R3-20: AssignMembership with is_primary=true on future or ended placement must fail
	// with ErrMembershipEnded and must NOT demote UnitA's active primary placement.
	futureStart := doctime.New(time.Now().Add(7 * 24 * time.Hour))
	if _, err := st.AssignMembership(ctx, Membership{PersonID: p.ID, OrgUnitID: uB.ID, ValidFrom: futureStart, IsPrimary: true}); !errors.Is(err, ErrMembershipEnded) {
		t.Fatalf("future is_primary assign err = %v, want ErrMembershipEnded", err)
	}
	pastStart := doctime.New(time.Now().Add(-60 * 24 * time.Hour))
	pastEnd := doctime.New(time.Now().Add(-30 * 24 * time.Hour))
	if _, err := st.AssignMembership(ctx, Membership{PersonID: p.ID, OrgUnitID: uB.ID, ValidFrom: pastStart, ValidTo: pastEnd, IsPrimary: true}); !errors.Is(err, ErrMembershipEnded) {
		t.Fatalf("ended is_primary assign err = %v, want ErrMembershipEnded", err)
	}
	reloadedA, err := st.GetMembership(ctx, activeA.ID)
	mustOK(t, err)
	if !reloadedA.IsPrimary {
		t.Fatal("active primary placement was erroneously demoted")
	}

	// R3-42: EndMembership on a future-scheduled placement must clamp valid_to >= valid_from.
	fut, err := st.AssignMembership(ctx, Membership{PersonID: p.ID, OrgUnitID: uB.ID, ValidFrom: futureStart})
	mustOK(t, err)
	mustOK(t, st.EndMembership(ctx, fut.ID))
	endedFut, err := st.GetMembership(ctx, fut.ID)
	mustOK(t, err)
	if !endedFut.ValidTo.Valid() || endedFut.ValidTo.UnixMilli() < endedFut.ValidFrom.UnixMilli() {
		t.Fatalf("EndMembership created inverted window: valid_from=%d valid_to=%d", endedFut.ValidFrom.UnixMilli(), endedFut.ValidTo.UnixMilli())
	}

	// R3-43: movePersonToUnitTx with a future-only placement in the same unit must insert
	// a non-overlapping active placement capped at the future placement's valid_from.
	uC, err := st.CreateUnit(ctx, OrgUnit{Kind: "department", ParentID: co.ID, Name: "UnitC"})
	mustOK(t, err)
	futCStart := doctime.New(time.Now().Add(10 * 24 * time.Hour))
	_, err = st.AssignMembership(ctx, Membership{PersonID: p.ID, OrgUnitID: uC.ID, ValidFrom: futCStart})
	mustOK(t, err)
	now := doctime.Now()
	_, err = movePersonToUnitTx(ctx, st.executor(ctx), p.ID, uC.ID, "Lead", "tag1", "import", "", false, now)
	mustOK(t, err)
	allMems, err := st.ListPersonMemberships(ctx, p.ID, true)
	mustOK(t, err)
	var uCMems []Membership
	for _, m := range allMems {
		if m.OrgUnitID == uC.ID {
			uCMems = append(uCMems, m)
		}
	}
	if len(uCMems) != 2 {
		t.Fatalf("expected 2 non-overlapping placements in UnitC, got %d (%+v)", len(uCMems), uCMems)
	}
	for i := range uCMems {
		for j := i + 1; j < len(uCMems); j++ {
			a, b := uCMems[i], uCMems[j]
			aEnd, bEnd := int64(1<<62-1), int64(1<<62-1)
			if a.ValidTo.Valid() {
				aEnd = a.ValidTo.UnixMilli()
			}
			if b.ValidTo.Valid() {
				bEnd = b.ValidTo.UnixMilli()
			}
			if a.ValidFrom.UnixMilli() < bEnd && b.ValidFrom.UnixMilli() < aEnd {
				t.Fatalf("overlapping placements created by movePersonToUnitTx: %+v vs %+v", a, b)
			}
		}
	}
}

// R3-21: invalid_token_suspected = 1 events must be excluded from person risk profile,
// person form submissions, page funnel, branch distribution, and site usage/stats.
func TestInvalidTokenSuspectedExcludedFromAnalytics(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	acc, err := st.CreateSMTPAccount(ctx, SMTPAccount{Name: "a", Host: "127.0.0.1", Port: 25, TLSMode: "none", FromAddress: "a@x.test", Status: "active"})
	mustOK(t, err)
	tpl, err := st.CreateEmailTemplate(ctx, EmailTemplate{Name: "t", Subject: "s", HTMLBody: "<p>hi</p>", Status: "active"})
	mustOK(t, err)
	sc, err := st.CreateScenario(ctx, Scenario{Name: "sc", Status: "active"})
	mustOK(t, err)
	page, err := st.CreateScenarioPage(ctx, ScenarioPage{ScenarioID: sc.ID, Path: "login", PageType: "form", Title: "Login", HTMLContent: "<form/>", Status: "active"})
	mustOK(t, err)
	site, err := st.CreateSiteService(ctx, SiteService{Name: "s", ScenarioID: sc.ID, ServingMode: "port", BindAddr: "127.0.0.1", Port: 18112, Scheme: "http", PublicURL: "http://127.0.0.1:18112"})
	mustOK(t, err)
	p, err := st.CreatePerson(ctx, Person{DisplayName: "Eve", Addresses: []PersonAddress{{Address: "eve@x.test", IsPrimary: true}}})
	mustOK(t, err)
	camp, err := st.CreateCampaign(ctx, Campaign{Name: "tok-filter", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, SiteServiceID: site.ID, Status: "running"})
	mustOK(t, err)
	_, err = st.AddTargets(ctx, camp.ID, []string{"eve@x.test"})
	mustOK(t, err)
	targets, _, err := st.ListTargets(ctx, camp.ID, 1, 10)
	mustOK(t, err)
	tid := targets[0].ID

	now := doctime.Now()
	for _, ev := range []CampaignEvent{
		{CampaignID: camp.ID, TargetID: tid, EventType: "page_visited", PageID: page.ID, MetadataJSON: `{"path":"login"}`, InvalidTokenSuspected: 1, CreatedAt: now},
		{CampaignID: camp.ID, TargetID: tid, EventType: "link_clicked", InvalidTokenSuspected: 1, CreatedAt: now},
		{CampaignID: camp.ID, TargetID: tid, EventType: "form_submitted", PageID: page.ID, MetadataJSON: `{"path":"login","fields":{"u":"eve"}}`, InvalidTokenSuspected: 1, CreatedAt: now},
	} {
		mustOK(t, st.WriteCampaignEvent(ctx, ev))
	}

	risk, err := st.GetPersonRiskProfile(ctx, p.ID)
	mustOK(t, err)
	if risk.TotalClicks != 0 || risk.TotalSubmits != 0 {
		t.Fatalf("GetPersonRiskProfile counted invalid_token_suspected events: %+v", risk)
	}
	subs, totalSubs, err := st.ListPersonFormSubmissions(ctx, p.ID, 1, 20)
	mustOK(t, err)
	if totalSubs != 0 || len(subs) != 0 {
		t.Fatalf("ListPersonFormSubmissions leaked invalid_token_suspected event: total=%d len=%d", totalSubs, len(subs))
	}
	funnel, err := st.GetPageFunnel(ctx, camp.ID)
	mustOK(t, err)
	if len(funnel) != 0 {
		t.Fatalf("GetPageFunnel counted invalid_token_suspected events: %+v", funnel)
	}
	branches, err := st.GetBranchDistribution(ctx, camp.ID)
	mustOK(t, err)
	if len(branches) != 0 {
		t.Fatalf("GetBranchDistribution counted invalid_token_suspected events: %+v", branches)
	}
	sites, _, err := st.ListSiteServices(ctx, "", "", 1, 20)
	mustOK(t, err)
	if len(sites) != 1 || sites[0].Submissions != 0 {
		t.Fatalf("ListSiteServices counted invalid_token_suspected submissions: %+v", sites)
	}
	siteStats, err := st.GetSiteStats(ctx, doctime.New(time.Now().Add(-7*24*time.Hour)))
	mustOK(t, err)
	if siteStats.Submissions != 0 || siteStats.SubmissionsWeek != 0 {
		t.Fatalf("GetSiteStats counted invalid_token_suspected submissions: %+v", siteStats)
	}
}
