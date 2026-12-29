package campaign

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"phishguard/internal/doctime"
	domainsite "phishguard/internal/domain/site"
	domainsmtp "phishguard/internal/domain/smtp"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
)

type stubRunningSiteChecker struct{}

func (stubRunningSiteChecker) IsRunning(string) bool { return true }

func openAuditRound2CampaignEnv(t *testing.T) (*Service, *sqlite.Store) {
	t.Helper()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), filepath.Join(t.TempDir(), "r2.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	return New(st, stubRunningSiteChecker{}, nil, nil), st
}

// P0-2: Bumping ScheduleVersion while keeping an already-sent batch must carry forward
// its succeeded batch job so the scheduler never re-sends that batch.
func TestScheduleVersionBumpCarriesForwardSucceededBatchJobs(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)

	acc, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
		Name: "a1", Host: "127.0.0.1", Port: 2525, TLSMode: "none", FromAddress: "a1@test.local", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{
		Name: "tpl", Subject: "Hi", HTMLBody: "<p>Hello {{.ClickURL}}</p>", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	site, err := st.CreateSiteService(ctx, store.SiteService{
		Name: "site", ServingMode: "port", BindAddr: "127.0.0.1", Port: 18080,
		Scheme: string(domainsite.SchemeHTTP), PublicURL: "http://127.0.0.1:18080", Status: "running",
	})
	if err != nil {
		t.Fatal(err)
	}

	b1At := time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)
	b2At := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	schedV1, _ := json.Marshal([]store.BatchEntry{
		{BatchSize: 1, ScheduledAt: b1At},
		{BatchSize: 1, ScheduledAt: b2At},
	})
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "r2-batch-carry", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, SiteServiceID: site.ID,
		Status:        string(store.StatusRunning),
		BatchSchedule: string(schedV1), ScheduleVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, camp.ID, []string{"u1@x.test", "u2@x.test"}); err != nil {
		t.Fatal(err)
	}
	// Record batch 1 as succeeded under schedule_version=1.
	if _, err := st.CreateCampaignSendJob(ctx, store.CampaignSendJob{
		CampaignID: camp.ID, Kind: string(store.JobBatchSchedule),
		ScheduleVersion: 1, BatchNo: 1, BatchSize: 1,
		Status: string(store.JobSucceeded), SentCount: 1, FinishedAt: doctime.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	// UpdateCampaign edits batch 2's schedule time -> bumps ScheduleVersion to 2.
	newB2At := time.Now().Add(4 * time.Hour).UTC().Format(time.RFC3339)
	schedV2, _ := json.Marshal([]store.BatchEntry{
		{BatchSize: 1, ScheduledAt: b1At},
		{BatchSize: 1, ScheduledAt: newB2At},
	})
	camp.BatchSchedule = string(schedV2)
	updated, err := svc.UpdateCampaign(ctx, camp, true)
	if err != nil {
		t.Fatalf("UpdateCampaign: %v", err)
	}
	if updated.ScheduleVersion != 2 {
		t.Fatalf("ScheduleVersion = %d, want 2", updated.ScheduleVersion)
	}

	// Batch 1 MUST already have a carried-forward succeeded job under schedule_version=2!
	jobs, _, err := st.ListCampaignSendJobs(ctx, camp.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	foundCarried := false
	for _, j := range jobs {
		if j.Kind == string(store.JobBatchSchedule) && j.ScheduleVersion == 2 && j.BatchNo == 1 && j.Status == string(store.JobSucceeded) {
			foundCarried = true
		}
	}
	if !foundCarried {
		t.Fatalf("expected carried-forward succeeded batch 1 job at schedule_version=2, jobs=%+v", jobs)
	}
}

// P1-1: poolBatchCoord must not stall when recycleQueue has items and must wake peers on worker exit.
func TestPoolBatchCoordRecycleQueueAndWorkerExit(t *testing.T) {
	healthy := []domainsmtp.PoolMember{
		{SMTPAccountID: "a1", Priority: 1, Weight: 1},
		{SMTPAccountID: "a2", Priority: 2, Weight: 1},
	}
	coord := newPoolBatchCoord(domainsmtp.PoolRoundRobin, healthy, nil)
	p1, p2 := coord.byID["a1"], coord.byID["a2"]
	// Put an excluded item directly in recycleQueue targeting excludeID="a1", with a1 alive & idle.
	// With our P1-1 fix, p1 must wait (not prematurely return done=true while a2 is alive),
	// AND once p1 exits, p2 wakes up cleanly.
	coord.mu.Lock()
	coord.recycleQueue = append(coord.recycleQueue, queuedTarget{target: store.CampaignTarget{ID: "t1"}, excludeID: "a1"})
	coord.remaining = 1
	coord.mu.Unlock()

	ctx := context.Background()
	_, waitCh, done := coord.popNext(p1, ctx)
	if done || waitCh == nil {
		t.Fatalf("expected p1 to wait while a2 is alive with recycled item, got done=%v waitCh=%v", done, waitCh)
	}

	// p2 pops the recycled item and completes it.
	qt, _, done2 := coord.popNext(p2, ctx)
	if done2 || qt.target.ID != "t1" {
		t.Fatalf("expected p2 to pop t1 from recycleQueue, got qt=%+v done=%v", qt, done2)
	}
	coord.finishTarget()

	// Now remaining == 0; markWorkerExited on p1 wakes p2 and both terminate cleanly.
	coord.markWorkerExited(p1)
	if p1.alive {
		t.Fatal("expected markWorkerExited to clear p1.alive")
	}
	if _, _, doneAfter := coord.popNext(p2, ctx); !doneAfter {
		t.Fatal("expected p2 popNext to return done=true when all work is drained")
	}
}

// P1-6: Pool precheck must warn (not block) when some pool members are disabled,
// and block only when zero active members remain.
func TestPrecheckPoolDisabledMemberWarnsInsteadOfBlocking(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)

	a1, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
		Name: "active-1", Host: "smtp.example.com", Port: 587, TLSMode: "starttls", FromAddress: "a1@example.com", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	a2, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
		Name: "disabled-2", Host: "smtp.example.com", Port: 587, TLSMode: "starttls", FromAddress: "a2@example.com", Status: "disabled",
	})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := st.CreateSmtpPool(ctx, store.SmtpPool{
		Name: "p1", Strategy: domainsmtp.PoolRoundRobin,
		Members: []store.SmtpPoolMember{
			{SMTPAccountID: a1.ID, Priority: 1, Weight: 1},
			{SMTPAccountID: a2.ID, Priority: 2, Weight: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tpl, _ := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "t", Subject: "s", HTMLBody: "<p>Hello</p>", Status: "active"})
	site, _ := st.CreateSiteService(ctx, store.SiteService{
		Name: "s", ServingMode: "port", BindAddr: "127.0.0.1", Port: 18081,
		Scheme: string(domainsite.SchemeHTTP), PublicURL: "http://127.0.0.1:18081", Status: "running",
	})
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "precheck-pool", SMTPPoolID: pool.ID, EmailTemplateID: tpl.ID, SiteServiceID: site.ID, Status: "draft",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AddTargets(ctx, camp.ID, []string{"u@example.com"})

	pc, err := svc.BuildPrecheck(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !pc.Ready {
		t.Fatalf("expected pool precheck Ready=true when 1/2 members active, got items=%+v", pc.Items)
	}

	// Disable the last remaining member -> precheck MUST block.
	a1.Status = "disabled"
	if _, err := st.UpdateSMTPAccount(ctx, a1); err != nil {
		t.Fatal(err)
	}
	pc2, err := svc.BuildPrecheck(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if pc2.Ready {
		t.Fatalf("expected pool precheck Ready=false when 0 active members remain, got items=%+v", pc2.Items)
	}
}

// P2-4: partitionUnrouted must deduct already-assigned routed targets from capLeft.
func TestPartitionUnroutedDeductsRoutedCapacity(t *testing.T) {
	healthy := []domainsmtp.PoolMember{
		{SMTPAccountID: "a1", Weight: 1, DailyCap: 2},
		{SMTPAccountID: "a2", Weight: 1, DailyCap: 5},
	}
	sp := &senderPool{
		pool:   store.SmtpPool{ID: "pool-cap", Strategy: domainsmtp.PoolRoundRobin, Members: healthy},
		health: NewSenderHealth(),
		rrKey:  "pool-cap",
	}
	unrouted := []store.CampaignTarget{{ID: "u1"}, {ID: "u2"}, {ID: "u3"}}
	routedCounts := map[string]int{"a1": 2} // a1's DailyCap=2 is completely consumed by routed targets!

	queues, overflow := partitionUnrouted(sp, unrouted, healthy, routedCounts, time.Now())
	if len(overflow) != 0 {
		t.Fatalf("unexpected overflow: %d", len(overflow))
	}
	if len(queues["a1"]) != 0 {
		t.Fatalf("a1 should receive 0 unrouted targets (cap exhausted by routed), got %d", len(queues["a1"]))
	}
	if len(queues["a2"]) != 3 {
		t.Fatalf("a2 should receive all 3 unrouted targets, got %d", len(queues["a2"]))
	}
}

// P1-7: Funnel, target stats, org unit stats, link stats, and war room must exclude invalid_token_suspected=1.
func TestStatsAndWarRoomExcludeInvalidTokenSuspected(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)

	acc, _ := st.CreateSMTPAccount(ctx, store.SMTPAccount{Name: "a", Host: "127.0.0.1", Port: 25, TLSMode: "none", FromAddress: "a@x.test", Status: "active"})
	tpl, _ := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "t", Subject: "s", HTMLBody: "<p>Hello</p>", Status: "active"})
	site, _ := st.CreateSiteService(ctx, store.SiteService{Name: "s", ServingMode: "port", BindAddr: "127.0.0.1", Port: 18082, Scheme: "http", PublicURL: "http://127.0.0.1:18082"})
	camp, _ := st.CreateCampaign(ctx, store.Campaign{Name: "inv-tok", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, SiteServiceID: site.ID, Status: "running"})
	_, _ = st.AddTargets(ctx, camp.ID, []string{"victim@x.test"})
	targets, _, _ := st.ListTargets(ctx, camp.ID, 1, 10)
	tid := targets[0].ID

	// Write events with invalid_token_suspected=1 (scanner_suspected=0).
	for _, et := range []domaintracking.EventType{
		domaintracking.EventEmailOpened,
		domaintracking.EventLinkClicked,
		domaintracking.EventPageLinkClicked,
		domaintracking.EventFormSubmitted,
	} {
		if err := st.WriteCampaignEvent(ctx, store.CampaignEvent{
			CampaignID: camp.ID, TargetID: tid, EventType: string(et),
			IP: "203.0.113.5", UserAgent: "Mozilla/5.0",
			ScannerSuspected: 0, InvalidTokenSuspected: 1,
			MetadataJSON: `{"href":"https://example.com","password":"x"}`,
		}); err != nil {
			t.Fatal(err)
		}
	}

	funnel, err := st.GetCampaignFunnel(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if funnel.Opened != 0 || funnel.Clicked != 0 || funnel.Interacted != 0 || funnel.Submitted != 0 {
		t.Fatalf("funnel leaked invalid_token_suspected events: %+v", funnel)
	}
	stats, _, err := st.GetCampaignStats(ctx, camp.ID, "", "", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 1 || stats[0].EmailOpened != 0 || stats[0].LinkClicked != 0 || stats[0].FormSubmitted != 0 {
		t.Fatalf("GetCampaignStats leaked invalid_token_suspected events: %+v", stats)
	}
	orgStats, err := st.GetCampaignOrgUnitStats(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(orgStats) != 1 || orgStats[0].Opened != 0 || orgStats[0].Clicked != 0 || orgStats[0].Submitted != 0 {
		t.Fatalf("GetCampaignOrgUnitStats leaked invalid_token_suspected events: %+v", orgStats)
	}
	linkStats, err := st.GetCampaignLinkStats(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(linkStats) != 0 {
		t.Fatalf("GetCampaignLinkStats leaked invalid_token_suspected events: %+v", linkStats)
	}
	wr, err := svc.BuildWarRoom(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(wr.LiveFeed) != 0 {
		t.Fatalf("BuildWarRoom liveFeed leaked invalid_token_suspected events: %+v", wr.LiveFeed)
	}
}
