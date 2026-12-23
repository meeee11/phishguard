package campaign

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	domainorg "fishtool/internal/domain/org"
	domainperson "fishtool/internal/domain/person"
	domainsite "fishtool/internal/domain/site"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/redact"
	"fishtool/internal/store"
	"fishtool/internal/store/sqlite"
	"fishtool/internal/util"
	"fishtool/pkg/i18n"
)

func openViewsAuditStore(t *testing.T) (*sqlite.Store, *sql.DB) {
	t.Helper()
	_ = i18n.Load()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), filepath.Join(t.TempDir(), "views-audit.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return sqlite.New(db), db
}

func TestDoctimeDateFollowsConfiguredTimezone(t *testing.T) {
	orig := util.Location()
	t.Cleanup(func() { doctime.SetLocation(orig) })

	// 2026-05-01 17:30:00 UTC == 2026-05-02 01:30:00 UTC+8.
	instant := doctime.New(time.Date(2026, 5, 1, 17, 30, 0, 0, time.UTC))
	doctime.SetLocation(util.ChinaLoc)
	if got := instant.Date(); got != "2026-05-02" {
		t.Fatalf("instant.Date() in CST = %q, want 2026-05-02", got)
	}
	doctime.SetLocation(time.UTC)
	if got := instant.Date(); got != "2026-05-01" {
		t.Fatalf("instant.Date() in UTC = %q, want 2026-05-01", got)
	}
}

func TestEntryLinkRefererAndCallbackPathRedaction(t *testing.T) {
	el := domainsite.EntryLinkConfig{
		Enabled:     true,
		SessionMode: domainsite.EntryLinkSessionURL,
		URLParam:    "sid_tok",
		Formats: map[string]string{
			"query": "{entry}?state={token}",
			"path":  "/sso/{token}",
		},
	}
	opts := redact.Options{
		ExactKeys:         append([]string{"t", "preview"}, el.TokenQueryKeys()...),
		PathTokenPrefixes: append([]string{"/r/", "/c/", "/q/", "/o/", "/flow/"}, el.TokenPathPrefixes()...),
		Strict:            true,
	}
	ref := redact.ScrubReferer("https://site.test/sso/AbCd1234567890ef?state=SecretTok123&sid_tok=TokXYZ&page=1", opts, nil)
	if strings.Contains(ref, "AbCd1234567890ef") || strings.Contains(ref, "SecretTok123") || strings.Contains(ref, "TokXYZ") {
		t.Fatalf("ScrubReferer leaked entry-link token: %s", ref)
	}
	if !strings.Contains(ref, "page=1") {
		t.Fatalf("ScrubReferer stripped unrelated query param: %s", ref)
	}

	redactedSet := map[string]bool{}
	safePath := redact.ScrubPath("/cb/exfil/eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abc123def456/token=mysecret99", "path", opts, redactedSet)
	if strings.Contains(safePath, "eyJhbGciOiJIUzI1NiJ9") || strings.Contains(safePath, "mysecret99") {
		t.Fatalf("ScrubPath leaked secret in callback path: %s", safePath)
	}
	if !redactedSet["path:jwt"] || !redactedSet["path:token"] {
		t.Fatalf("expected path:jwt and path:token in redactedSet, got %v", redactedSet)
	}
}

func TestWarRoomMoreThan50JobsPayloadScannerFilterAndFeedScrub(t *testing.T) {
	ctx := context.Background()
	st, _ := openViewsAuditStore(t)
	svc := New(st, nil, nil, nil)

	c, err := st.CreateCampaign(ctx, store.Campaign{Name: "Large Waves", Status: string(domaincampaign.StatusRunning)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, c.ID, []string{"alice@example.test", "bot@example.test"}); err != nil {
		t.Fatal(err)
	}
	targets, _, _ := st.ListTargets(ctx, c.ID, 0, 0)
	base := time.Now().Add(-2 * time.Hour).Truncate(time.Second)

	// Create 60 send jobs: 25 succeeded (oldest), 1 running, 34 pending (future).
	wantNextRun := base.Add(3 * time.Hour)
	for i := 0; i < 60; i++ {
		status := string(domaincampaign.JobPending)
		runAt := wantNextRun.Add(time.Duration(i-26) * time.Minute)
		var started doctime.Instant
		if i < 25 {
			status = string(domaincampaign.JobSucceeded)
			runAt = base.Add(time.Duration(i) * time.Minute)
			started = doctime.New(runAt)
		} else if i == 25 {
			status = string(domaincampaign.JobRunning)
			runAt = base.Add(25 * time.Minute)
			started = doctime.New(runAt)
		}
		if _, err := st.CreateCampaignSendJob(ctx, store.CampaignSendJob{
			CampaignID: c.ID,
			BatchNo:    i + 1,
			Status:     status,
			RunAt:      doctime.New(runAt),
			StartedAt:  started,
		}); err != nil {
			t.Fatalf("create job %d: %v", i, err)
		}
	}

	// Real victim gets sent -> clicked -> submitted -> payload_executed.
	// Bot target gets scanner_suspected payload_executed (must NOT count!).
	if err := st.WriteCampaignEvent(ctx, store.CampaignEvent{CampaignID: c.ID, TargetID: targets[0].ID, EventType: string(domaintracking.EventEmailSent), CreatedAt: doctime.New(base)}); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteCampaignEvent(ctx, store.CampaignEvent{CampaignID: c.ID, TargetID: targets[0].ID, EventType: string(domaintracking.EventLinkClicked), IP: "10.0.0.1", UserAgent: "Mozilla/5.0 (Windows NT 10.0)", CreatedAt: doctime.New(base.Add(30 * time.Second))}); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteCampaignEvent(ctx, store.CampaignEvent{CampaignID: c.ID, TargetID: targets[0].ID, EventType: string(domaintracking.EventFormSubmitted), IP: "10.0.0.1", UserAgent: "Mozilla/5.0 (Windows NT 10.0)", CreatedAt: doctime.New(base.Add(90 * time.Second))}); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteCampaignEvent(ctx, store.CampaignEvent{CampaignID: c.ID, TargetID: targets[0].ID, EventType: string(domaintracking.EventPayloadExecuted), IP: "10.0.0.1", CreatedAt: doctime.New(base.Add(100 * time.Second))}); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteCampaignEvent(ctx, store.CampaignEvent{CampaignID: c.ID, TargetID: targets[1].ID, EventType: string(domaintracking.EventPayloadExecuted), ScannerSuspected: 1, IP: "10.0.0.2", CreatedAt: doctime.New(base.Add(110 * time.Second))}); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteCampaignEvent(ctx, store.CampaignEvent{CampaignID: c.ID, TargetID: targets[0].ID, EventType: string(domaintracking.EventPageLinkClicked), MetadataJSON: `{"href":"https://portal.test/sso/AbCd1234567890ef?state=Secret999&tab=home"}`, CreatedAt: doctime.New(base.Add(120 * time.Second))}); err != nil {
		t.Fatal(err)
	}

	wr, err := svc.BuildWarRoom(ctx, c.ID)
	if err != nil {
		t.Fatalf("BuildWarRoom: %v", err)
	}
	if wr.Waves.TotalJobs != 60 || wr.Waves.SucceededJobs != 25 || wr.Waves.RunningJobs != 1 || wr.Waves.PendingJobs != 34 {
		t.Fatalf("unexpected wave counts: %+v", wr.Waves)
	}
	if !wr.Waves.NextRunAt.Valid() || wr.Waves.NextRunAt.UnixMilli() != wantNextRun.UnixMilli() {
		t.Fatalf("NextRunAt = %v, want %v", wr.Waves.NextRunAt, wantNextRun)
	}
	if wr.Metrics.PayloadExecuted != 1 {
		t.Fatalf("PayloadExecuted = %d, want 1 (scanner event excluded)", wr.Metrics.PayloadExecuted)
	}
	if wr.Metrics.MedianTimeToClick != 30 || wr.Metrics.MedianTimeToSubmit != 90 {
		t.Fatalf("medians = (%d, %d), want (30, 90)", wr.Metrics.MedianTimeToClick, wr.Metrics.MedianTimeToSubmit)
	}
	for _, it := range wr.LiveFeed {
		if strings.Contains(it.Detail, "Secret999") || strings.Contains(it.Detail, "AbCd1234567890ef") {
			t.Fatalf("LiveFeed detail leaked token: %s", it.Detail)
		}
	}
}

func TestAuditMCPActorMembershipPathsOrgStatsArchiveFunnelAndSiteQueries(t *testing.T) {
	ctx := context.Background()
	st, db := openViewsAuditStore(t)

	// 1. Audit MCP actor resolution & search.
	uname, _, err := st.EnsureAdmin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.GetAdminUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WriteAudit(ctx, u.ID+" via mcp:ops-bot", "campaign_created", "campaign", "c1", `{}`, "127.0.0.1", "mcp"); err != nil {
		t.Fatal(err)
	}
	logs, total, err := st.ListAuditLogs(ctx, store.AuditLogFilter{Query: uname}, 1, 10)
	if err != nil || total != 1 || logs[0].ActorUsername != uname+" via mcp:ops-bot" {
		t.Fatalf("ListAuditLogs MCP actor = (total=%d logs=%+v err=%v), want %q", total, logs, err, uname+" via mcp:ops-bot")
	}

	// 2. Membership UnitPath human-readable name resolution.
	hq, err := st.CreateUnit(ctx, domainorg.Unit{Name: "HQ", Kind: "company"})
	if err != nil {
		t.Fatal(err)
	}
	sec, err := st.CreateUnit(ctx, domainorg.Unit{Name: "Sec", Kind: "department", ParentID: hq.ID})
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreatePerson(ctx, domainperson.Person{
		DisplayName: "Alice",
		Addresses:   []domainperson.Address{{Address: "alice@hq.test", IsPrimary: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AssignMembership(ctx, domainorg.Membership{PersonID: p.ID, OrgUnitID: sec.ID, IsPrimary: true}); err != nil {
		t.Fatal(err)
	}
	pms, err := st.ListPersonMemberships(ctx, p.ID, false)
	if err != nil || len(pms) != 1 || pms[0].UnitPath != "HQ / Sec" {
		t.Fatalf("ListPersonMemberships UnitPath = %+v (err=%v), want 'HQ / Sec'", pms, err)
	}
	ums, _, err := st.ListUnitMemberships(ctx, sec.ID, false, false, 0, 1, 10)
	if err != nil || len(ums) != 1 || ums[0].UnitPath != "HQ / Sec" {
		t.Fatalf("ListUnitMemberships UnitPath = %+v (err=%v), want 'HQ / Sec'", ums, err)
	}

	// 3. GetCampaignOrgUnitStats groups distinct org units separately.
	c, err := st.CreateCampaign(ctx, store.Campaign{Name: "Unlinked Orgs", Status: string(domaincampaign.StatusCompleted)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, c.ID, []string{"a@x.test", "b@x.test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE campaign_targets SET org_unit_id = 'ou-sales', org_path_snapshot = 'Acme / Sales', send_status = 'sent' WHERE campaign_id = ? AND address = 'a@x.test'`, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE campaign_targets SET org_unit_id = 'ou-fin', org_path_snapshot = 'Acme / Finance', send_status = 'sent' WHERE campaign_id = ? AND address = 'b@x.test'`, c.ID); err != nil {
		t.Fatal(err)
	}
	orgStats, err := st.GetCampaignOrgUnitStats(ctx, c.ID)
	if err != nil || len(orgStats) != 2 {
		t.Fatalf("GetCampaignOrgUnitStats = (len=%d err=%v), want 2 separate buckets", len(orgStats), err)
	}

	// 4. Archive preserves funnel counts & SearchCampaigns finds archived campaigns.
	targets, _, _ := st.ListTargets(ctx, c.ID, 0, 0)
	_ = st.WriteCampaignEvent(ctx, store.CampaignEvent{CampaignID: c.ID, TargetID: targets[0].ID, EventType: string(domaintracking.EventEmailOpened)})
	_ = st.WriteCampaignEvent(ctx, store.CampaignEvent{CampaignID: c.ID, TargetID: targets[0].ID, EventType: string(domaintracking.EventLinkClicked)})
	_ = st.WriteCampaignEvent(ctx, store.CampaignEvent{CampaignID: c.ID, TargetID: targets[0].ID, EventType: string(domaintracking.EventFormSubmitted), MetadataJSON: `{"fields":{"u":"a"}}`})
	svc := New(st, nil, nil, nil)
	svc.SetArchiveDirs(filepath.Join(t.TempDir(), "arch"), filepath.Join(t.TempDir(), "ev"))
	if _, err := svc.ArchiveCampaign(ctx, c.ID, "tester"); err != nil {
		t.Fatalf("ArchiveCampaign: %v", err)
	}
	funnel, err := st.GetCampaignFunnel(ctx, c.ID)
	if err != nil || funnel.Opened != 1 || funnel.Clicked != 1 || funnel.Submitted != 1 {
		t.Fatalf("archived GetCampaignFunnel = %+v (err=%v), want preserved 1/1/1", funnel, err)
	}
	hits, err := st.SearchCampaigns(ctx, "Unlinked", 10)
	if err != nil || len(hits) != 1 || !hits[0].ArchivedAt.Valid() {
		t.Fatalf("SearchCampaigns archived = %+v (err=%v)", hits, err)
	}

	// 5. Site visit logs lowercase method filter & SiteDashboardSummary hostnames/scenario + SiteTimelineTargets exclusion.
	sc, err := st.CreateScenario(ctx, store.Scenario{Name: "Login Flow", Status: "published"})
	if err != nil {
		t.Fatal(err)
	}
	site, err := st.CreateSiteService(ctx, store.SiteService{Name: "Domain Site", ServingMode: "domain", Hostnames: []string{"portal.example.test"}, ScenarioID: sc.ID, Status: "stopped"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WriteVisitLog(ctx, domainsite.SiteVisitLog{SiteServiceID: site.ID, Path: "/cb", Method: "POST", Status: 200}); err != nil {
		t.Fatal(err)
	}
	vCtx := store.WithVisitLogFilter(ctx, store.VisitLogFilter{Method: "post"})
	vLogs, vTotal, err := st.ListVisitLogs(vCtx, site.ID, 1, 10)
	if err != nil || vTotal != 1 || len(vLogs) != 1 {
		t.Fatalf("ListVisitLogs lowercase method = (total=%d err=%v), want 1", vTotal, err)
	}
	dashSum, err := st.GetSiteDashboardSummary(ctx)
	if err != nil || len(dashSum.Recent) != 1 || dashSum.Recent[0].ScenarioName != "Login Flow" || len(dashSum.Recent[0].Hostnames) != 1 {
		t.Fatalf("GetSiteDashboardSummary missing hostnames/scenario: %+v (err=%v)", dashSum.Recent, err)
	}
	exclCtx := store.WithExcludeBehaviors(ctx, true)
	tlTargets, err := st.GetSiteTimelineTargets(exclCtx, site.ID, "input_typed")
	if err != nil || len(tlTargets) != 0 {
		t.Fatalf("GetSiteTimelineTargets should return empty for excluded event, got %v (err=%v)", tlTargets, err)
	}
}
