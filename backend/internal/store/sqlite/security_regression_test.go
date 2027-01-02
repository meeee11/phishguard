package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"phishguard/internal/doctime"
	"phishguard/internal/payload/model"
)

// P1-16: A membership with a future valid_to is active across queries, promotion, delete guards, and EndMembership.
func TestFutureValidToMembershipLifecycle(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	co, err := st.CreateUnit(ctx, OrgUnit{Kind: "company", Name: "FutureCo"})
	mustOK(t, err)
	dept, err := st.CreateUnit(ctx, OrgUnit{Kind: "department", ParentID: co.ID, Name: "TempTeam"})
	mustOK(t, err)
	p, err := st.CreatePerson(ctx, Person{DisplayName: "Intern", Addresses: []PersonAddress{{Address: "intern@future.test", IsPrimary: true}}})
	mustOK(t, err)

	futureEnd := doctime.New(time.Now().Add(48 * time.Hour))
	m, err := st.AssignMembership(ctx, Membership{
		PersonID: p.ID, OrgUnitID: dept.ID, ValidTo: futureEnd, IsPrimary: false,
	})
	mustOK(t, err)
	if !m.Active() {
		t.Fatal("expected Membership.Active() == true for future valid_to")
	}

	// Visible in active person memberships list.
	activeMems, err := st.ListPersonMemberships(ctx, p.ID, false)
	mustOK(t, err)
	if len(activeMems) != 1 || activeMems[0].ID != m.ID {
		t.Fatalf("expected future valid_to membership in active list, got %+v", activeMems)
	}

	// PromoteMembership must succeed on active future valid_to membership.
	promoted, err := st.PromoteMembership(ctx, dept.ID, m.ID)
	mustOK(t, err)
	if !promoted.IsPrimary {
		t.Fatal("expected PromoteMembership to set IsPrimary=true")
	}

	// DeleteUnit & GetOrgUnitDeletionImpact must treat it as active (in-use).
	imp, err := st.GetOrgUnitDeletionImpact(ctx, dept.ID)
	mustOK(t, err)
	if imp.ActiveMemberships != 1 || imp.EndedMemberships != 0 {
		t.Fatalf("impact for future valid_to = %+v, want Active=1 Ended=0", imp)
	}
	if err := st.DeleteUnit(ctx, dept.ID, true); !errors.Is(err, ErrOrgUnitInUse) {
		t.Fatalf("DeleteUnit with future valid_to err = %v, want ErrOrgUnitInUse", err)
	}

	// EndMembership must terminate it immediately.
	mustOK(t, st.EndMembership(ctx, m.ID))
	impAfter, err := st.GetOrgUnitDeletionImpact(ctx, dept.ID)
	mustOK(t, err)
	if impAfter.ActiveMemberships != 0 || impAfter.EndedMemberships != 1 {
		t.Fatalf("impact after EndMembership = %+v, want Active=0 Ended=1", impAfter)
	}
}

// P1-17 & P2-22b: Re-importing an existing person via an alias address must NOT hijack their primary email,
// and result.Unplaced must only count distinct persons who actually have no active membership.
func TestImportPersonsAliasPreservesPrimaryAndUnplacedAccurate(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	co, err := st.CreateUnit(ctx, OrgUnit{Kind: "company", Name: "PrimaryCo"})
	mustOK(t, err)
	dept, err := st.CreateUnit(ctx, OrgUnit{Kind: "department", ParentID: co.ID, Name: "Sec"})
	mustOK(t, err)

	p, err := st.CreatePerson(ctx, Person{
		DisplayName: "Alice",
		Addresses: []PersonAddress{
			{Address: "alice@primary.test", Kind: "work", IsPrimary: true},
			{Address: "alice.alias@primary.test", Kind: "other", IsPrimary: false},
		},
	})
	mustOK(t, err)
	_, err = st.AssignMembership(ctx, Membership{PersonID: p.ID, OrgUnitID: dept.ID, IsPrimary: true})
	mustOK(t, err)

	// Import Alice via her alias email WITHOUT OrgUnitID and WITHOUT explicit IsPrimary=true,
	// plus a brand-new unplaced person Bob.
	res, err := st.ImportPersons(ctx, []PersonImportRow{
		{DisplayName: "Alice Updated", Addresses: []PersonAddress{{Address: "alice.alias@primary.test", IsPrimary: false}}},
		{DisplayName: "Bob New", Addresses: []PersonAddress{{Address: "bob@primary.test", IsPrimary: false}}},
	}, "", "", "", "import", "move")
	mustOK(t, err)

	// Alice already has an active membership in Sec, so only Bob should be counted as Unplaced!
	if res.Created != 1 || res.Updated != 1 || res.Unplaced != 1 {
		t.Fatalf("unexpected import result: %+v (want Created=1 Updated=1 Unplaced=1)", res)
	}

	// Alice's primary email MUST remain alice@primary.test!
	reloaded, err := st.GetPerson(ctx, p.ID)
	mustOK(t, err)
	if reloaded.PrimaryAddress != "alice@primary.test" {
		t.Fatalf("Alice's primary email was hijacked: got %q, want alice@primary.test", reloaded.PrimaryAddress)
	}

	// Bob (newly created) MUST have bob@primary.test promoted as primary!
	bobs, err := st.ListPersonsByAddresses(ctx, []string{"bob@primary.test"})
	mustOK(t, err)
	if len(bobs) != 1 || bobs[0].PrimaryAddress != "bob@primary.test" {
		t.Fatalf("Bob primary address missing: %+v", bobs)
	}
}

// P2-22a: ListUnitsAt respects historical asOf timestamp for member counts.
func TestListUnitsAtRespectsAsOf(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	co, _ := st.CreateUnit(ctx, OrgUnit{Kind: "company", Name: "HistCo"})
	p, _ := st.CreatePerson(ctx, Person{DisplayName: "OldEmp", Addresses: []PersonAddress{{Address: "old@hist.test", IsPrimary: true}}})
	t1 := time.Now().Add(-72 * time.Hour)
	t2 := time.Now().Add(-24 * time.Hour)
	_, err := st.AssignMembership(ctx, Membership{
		PersonID: p.ID, OrgUnitID: co.ID, ValidFrom: doctime.New(t1), ValidTo: doctime.New(t2),
	})
	mustOK(t, err)

	nowUnits, err := st.ListUnitsAt(ctx, 0)
	mustOK(t, err)
	if len(nowUnits) != 1 || nowUnits[0].MemberCount != 0 {
		t.Fatalf("current MemberCount = %+v, want 0", nowUnits)
	}
	midMs := t1.Add(12 * time.Hour).UnixMilli()
	histUnits, err := st.ListUnitsAt(ctx, midMs)
	mustOK(t, err)
	if len(histUnits) != 1 || histUnits[0].MemberCount != 1 {
		t.Fatalf("historical MemberCount at %d = %+v, want 1", midMs, histUnits)
	}
}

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

func TestRunInTxInsideRunInReadTxReturnsError(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)
	err := st.RunInReadTx(ctx, func(readCtx context.Context) error {
		return st.RunInTx(readCtx, func(txCtx context.Context) error {
			return nil
		})
	})
	if err == nil {
		t.Fatal("expected error when nesting RunInTx inside RunInReadTx")
	}
	if !strings.Contains(err.Error(), "RunInReadTx") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestMergeHostsPreservesTargetIDAndTimestampBounds(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)
	t1 := doctime.New(time.Now().UTC().Add(-2 * time.Hour))
	t2 := doctime.New(time.Now().UTC().Add(-1 * time.Hour))
	t3 := doctime.New(time.Now().UTC().Add(-10 * time.Minute))

	dst, err := st.CreateHost(ctx, model.Host{
		Fingerprint: "fp-dst", Hostname: "WIN-DST", Username: "alice", CheckinCount: 2,
	})
	mustOK(t, err)
	src, err := st.CreateHost(ctx, model.Host{
		Fingerprint: "fp-src", Hostname: "WIN-SRC", Domain: "CORP", CheckinCount: 3,
	})
	mustOK(t, err)
	_, err = st.db.ExecContext(ctx, `UPDATE beacon_hosts SET first_seen_at=?, last_seen_at=? WHERE id=?`, t2, t2, dst.ID)
	mustOK(t, err)
	_, err = st.db.ExecContext(ctx, `UPDATE beacon_hosts SET first_seen_at=?, last_seen_at=? WHERE id=?`, t1, t3, src.ID)
	mustOK(t, err)

	merged, err := st.MergeHosts(ctx, dst.ID, src.ID)
	mustOK(t, err)
	if merged.ID != dst.ID {
		t.Fatalf("merged.ID = %q, want %q", merged.ID, dst.ID)
	}
	if merged.FirstSeenAt.UnixMilli() != t1.UnixMilli() {
		t.Fatalf("FirstSeenAt = %d, want min %d", merged.FirstSeenAt.UnixMilli(), t1.UnixMilli())
	}
	if merged.LastSeenAt.UnixMilli() != t3.UnixMilli() {
		t.Fatalf("LastSeenAt = %d, want max %d", merged.LastSeenAt.UnixMilli(), t3.UnixMilli())
	}
	if merged.CheckinCount != 5 {
		t.Fatalf("CheckinCount = %d, want 5", merged.CheckinCount)
	}
	if _, err := st.GetHost(ctx, src.ID); err == nil {
		t.Fatal("expected source host to be deleted after merge")
	}
}

func TestSetEvidencePinnedCapsUnboundManualPayload(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)
	host, err := st.CreateHost(ctx, model.Host{Fingerprint: "fp-pin", Hostname: "PIN-HOST"})
	mustOK(t, err)
	mustOK(t, st.IssuePayload(ctx, model.IssuedPayload{
		PayloadID: "manual-payload-01", Source: "manual", Status: "active", KeyID: "k1",
	}, nil))
	now := doctime.Now()
	for i := 0; i <= maxPinnedPerCampaignFiles; i++ {
		blobHash := fmt.Sprintf("%064x", i+1)
		evID := fmt.Sprintf("ev-%03d", i)
		mustOK(t, st.InsertEvidenceBlobAndLink(ctx, model.EvidenceBlob{
			SHA256: blobHash, RelPath: blobHash, SizeBytes: 128, MimeType: "image/png", CreatedAt: now,
		}, model.EvidenceLink{
			ID: evID, PayloadID: "manual-payload-01", HostID: host.ID, Category: "screenshots",
			Name: fmt.Sprintf("s%d.png", i), BlobSHA256: blobHash, ReceivedAt: now, CreatedAt: now,
		}))
		err = st.SetEvidencePinned(ctx, evID, true)
		if i < maxPinnedPerCampaignFiles && err != nil {
			t.Fatalf("pin #%d failed unexpectedly: %v", i, err)
		}
		if i == maxPinnedPerCampaignFiles && err == nil {
			t.Fatalf("expected pin #%d (over manual payload cap %d) to fail", i, maxPinnedPerCampaignFiles)
		}
	}
}

func TestReviveTargetResetsDenormalizedCounters(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)
	camp, err := st.CreateCampaign(ctx, Campaign{Name: "revive-camp", Status: "draft"})
	mustOK(t, err)
	_, err = st.AddTargets(ctx, camp.ID, []string{"revive@x.test"})
	mustOK(t, err)
	targets, _, err := st.ListTargets(ctx, camp.ID, 1, 10)
	mustOK(t, err)
	tid := targets[0].ID

	mustOK(t, st.WriteCampaignEvent(ctx, CampaignEvent{
		CampaignID: camp.ID, TargetID: tid, EventType: "link_clicked", CreatedAt: doctime.Now(),
	}))
	nowMs := doctime.Now().UnixMilli()
	_, err = st.db.ExecContext(ctx,
		`UPDATE campaign_targets
		 SET first_opened_at=?, first_clicked_at=?, first_submitted_at=?, open_count=2, click_count=1, submit_count=1,
		     dwell_ms=4200, last_ua='Chrome', send_status='sent', status='removed'
		 WHERE id=?`,
		nowMs, nowMs, nowMs, tid,
	)
	mustOK(t, err)

	added, err := st.AddTargets(ctx, camp.ID, []string{"revive@x.test"})
	mustOK(t, err)
	if added != 1 {
		t.Fatalf("expected removed sent target to be revived (added=1), got %d", added)
	}

	var openedAt, clickedAt, submittedAt, dwellMs sql.NullInt64
	var openCount, clickCount, submitCount, evCount int
	var lastUA string
	mustOK(t, st.db.QueryRowContext(ctx,
		`SELECT first_opened_at, first_clicked_at, first_submitted_at, open_count, click_count, submit_count, dwell_ms, last_ua FROM campaign_targets WHERE id=?`, tid,
	).Scan(&openedAt, &clickedAt, &submittedAt, &openCount, &clickCount, &submitCount, &dwellMs, &lastUA))
	if openedAt.Valid || clickedAt.Valid || submittedAt.Valid || openCount != 0 || clickCount != 0 || submitCount != 0 || dwellMs.Int64 != 0 || lastUA != "" {
		t.Fatalf("revived target retained stale denormalized fields: opened=%v clicked=%v submitted=%v counts=(%d,%d,%d) dwell=%d ua=%q",
			openedAt, clickedAt, submittedAt, openCount, clickCount, submitCount, dwellMs.Int64, lastUA)
	}
	mustOK(t, st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM campaign_events WHERE campaign_id=? AND target_id=?`, camp.ID, tid).Scan(&evCount))
	if evCount != 0 {
		t.Fatalf("expected historical campaign_events cleared on target revive, got %d", evCount)
	}
}

func TestEvidenceQuotaIncludesPinnedBytesAndConfiguredLimits(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)
	host, err := st.CreateHost(ctx, model.Host{Fingerprint: "fp-quota", Hostname: "QUOTA-HOST"})
	mustOK(t, err)
	mustOK(t, st.IssuePayload(ctx, model.IssuedPayload{
		PayloadID: "quota-payload-01", Source: "manual", Status: "active", KeyID: "k1",
	}, nil))
	now := doctime.Now()
	b1 := fmt.Sprintf("%064x", 101)
	b2 := fmt.Sprintf("%064x", 102)
	mustOK(t, st.InsertEvidenceBlobAndLink(ctx, model.EvidenceBlob{
		SHA256: b1, RelPath: b1, SizeBytes: 256, MimeType: "image/png", CreatedAt: now,
	}, model.EvidenceLink{
		ID: "ev-q1", PayloadID: "quota-payload-01", HostID: host.ID, Category: "screenshots",
		Name: "a.png", BlobSHA256: b1, ReceivedAt: now, CreatedAt: now,
	}))
	mustOK(t, st.InsertEvidenceBlobAndLink(ctx, model.EvidenceBlob{
		SHA256: b2, RelPath: b2, SizeBytes: 512, MimeType: "image/png", CreatedAt: now,
	}, model.EvidenceLink{
		ID: "ev-q2", PayloadID: "quota-payload-01", HostID: host.ID, Category: "screenshots",
		Name: "b.png", BlobSHA256: b2, ReceivedAt: now, CreatedAt: now,
	}))
	mustOK(t, st.SetEvidencePinned(ctx, "ev-q1", true))

	q, err := st.EvidenceQuota(ctx)
	mustOK(t, err)
	if q.Files != 2 || q.PinnedFiles != 1 || q.Bytes != 768 || q.PinnedBytes != 256 {
		t.Fatalf("unexpected quota counts/bytes: %+v", q)
	}
	if q.MaxBytes != maxEvidenceGlobalBytes || q.MaxPinnedGlobalFiles != maxPinnedGlobalFiles ||
		q.MaxPinnedGlobalBytes != maxPinnedGlobalBytes || q.MaxPinnedPerCampaignFiles != maxPinnedPerCampaignFiles ||
		q.MaxPinnedPerCampaignBytes != maxPinnedPerCampaignBytes {
		t.Fatalf("unexpected quota limits: %+v", q)
	}
}
