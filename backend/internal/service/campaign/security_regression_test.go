package campaign

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phishguard/internal/doctime"
	domainsite "phishguard/internal/domain/site"
	domainsmtp "phishguard/internal/domain/smtp"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/payload/model"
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

// R3-07: RetryFailedTargets with 0 failed targets on a paused scheduled campaign
// must be a no-op and must never flip the campaign to running or blast pending targets.
func TestRetryFailedTargetsZeroFailedDoesNotBlastScheduledCampaign(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)

	acc, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{Name: "a1", Host: "127.0.0.1", Port: 2525, TLSMode: "none", FromAddress: "a1@test.local", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "tpl", Subject: "Hi", HTMLBody: "<p>Hello</p>", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(4 * time.Hour).UTC()
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "paused-sched", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID,
		Status: string(store.StatusPaused), ScheduledAt: doctime.New(future),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, camp.ID, []string{"u1@test.local", "u2@test.local"}); err != nil {
		t.Fatal(err)
	}

	count, job, err := svc.RetryFailedTargets(ctx, camp.ID)
	if err != nil {
		t.Fatalf("RetryFailedTargets: %v", err)
	}
	if count != 0 || job.ID != "" {
		t.Fatalf("expected no-op (count=0, job.ID=''), got count=%d job=%+v", count, job)
	}
	after, err := st.GetCampaign(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != string(store.StatusPaused) {
		t.Fatalf("campaign status changed to %q, want paused", after.Status)
	}
	armed, err := st.CountCampaignSendJobs(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if armed != 0 {
		t.Fatalf("expected 0 armed send jobs after 0-failed retry, got %d", armed)
	}
}

// R3-09: RestoreCampaign must reject an empty v2 archive (TableFiles: {}) without
// unarchiving the campaign or deleting the server's valid archive ZIP.
func TestRestoreCampaignRejectsEmptyV2ArchiveAndPreservesServerZip(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)
	archiveDir := t.TempDir()
	svc.SetArchiveDirs(archiveDir, t.TempDir())

	acc, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{Name: "a1", Host: "127.0.0.1", Port: 2525, TLSMode: "none", FromAddress: "a1@test.local", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "tpl", Subject: "Hi", HTMLBody: "<p>Hello</p>", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	camp, err := st.CreateCampaign(ctx, store.Campaign{Name: "arch-v2", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, Status: string(store.StatusCompleted)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, camp.ID, []string{"t1@test.local"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ArchiveCampaign(ctx, camp.ID, "tester"); err != nil {
		t.Fatalf("ArchiveCampaign: %v", err)
	}
	archMeta, err := st.GetCampaignArchive(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	serverZipPath := filepath.Join(archiveDir, archMeta.File)

	// Craft a corrupt archive ZIP with valid manifest.json but empty TableFiles.
	badZipPath := filepath.Join(t.TempDir(), "empty-archive.zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	readme := []byte("stub")
	sum := sha256.Sum256(readme)
	fw, _ := zw.Create("README.txt")
	_, _ = fw.Write(readme)
	mBytes, _ := json.Marshal(archiveManifest{
		FormatVersion: archiveFormatVersion,
		CampaignID:    camp.ID,
		Files:         []archiveManifestFile{{Path: "README.txt", Size: int64(len(readme)), SHA256: hex.EncodeToString(sum[:])}},
		TableFiles:    map[string]string{},
	})
	mw, _ := zw.Create("manifest.json")
	_, _ = mw.Write(mBytes)
	_ = zw.Close()
	if err := os.WriteFile(badZipPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.RestoreCampaign(ctx, camp.ID, badZipPath); err == nil {
		t.Fatal("expected RestoreCampaign to reject empty archive")
	}
	if _, err := os.Stat(serverZipPath); err != nil {
		t.Fatalf("server archive ZIP was deleted after rejected restore: %v", err)
	}
	stillArchived, err := st.GetCampaignArchive(ctx, camp.ID)
	if err != nil || !stillArchived.ArchivedAt.Valid() {
		t.Fatalf("campaign should remain archived after rejected restore: %+v err=%v", stillArchived, err)
	}
}

// R3-10: detectImportedContentType preserves real MIME types for web assets & Office docs.
func TestDetectImportedContentTypePreservesWebAndOfficeMIME(t *testing.T) {
	cases := []struct {
		name     string
		raw      []byte
		filename string
		want     string
	}{
		{"css", []byte("body { color: red; }"), "styles/main.css", "text/css"},
		{"js", []byte("console.log('hi');"), "app.js", "application/javascript"},
		{"json", []byte(`{"ok":true}`), "data.json", "application/json"},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), "logo.svg", "image/svg+xml"},
		{"woff2", []byte("wOF2\x00\x01\x00\x00"), "font.woff2", "font/woff2"},
		{"docx", []byte("PK\x03\x04\x14\x00\x00\x00"), "report.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
	}
	for _, tc := range cases {
		got := detectImportedContentType(tc.raw, tc.filename, "application/octet-stream")
		if !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: detectImportedContentType = %q, want prefix %q", tc.name, got, tc.want)
		}
	}
}

// R3-29: ArchiveCampaign and DeleteCampaign must invoke canaryClearHook.
func TestArchiveAndDeleteCampaignInvokeCanaryClearHook(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)
	svc.SetArchiveDirs(t.TempDir(), t.TempDir())

	var cleared []string
	svc.SetCanaryClearHook(func(cid string, _ []string) {
		cleared = append(cleared, cid)
	})

	acc, _ := st.CreateSMTPAccount(ctx, store.SMTPAccount{Name: "a1", Host: "127.0.0.1", Port: 2525, TLSMode: "none", FromAddress: "a1@test.local", Status: "active"})
	tpl, _ := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "tpl", Subject: "Hi", HTMLBody: "<p>Hello</p>", Status: "active"})
	c1, _ := st.CreateCampaign(ctx, store.Campaign{Name: "arch-canary", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, Status: string(store.StatusCompleted)})
	c2, _ := st.CreateCampaign(ctx, store.Campaign{Name: "del-canary", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, Status: string(store.StatusDraft)})

	if _, err := svc.ArchiveCampaign(ctx, c1.ID, "tester"); err != nil {
		t.Fatalf("ArchiveCampaign: %v", err)
	}
	if _, err := svc.DeleteCampaign(ctx, c2.ID); err != nil {
		t.Fatalf("DeleteCampaign: %v", err)
	}
	if len(cleared) != 2 || cleared[0] != c1.ID || cleared[1] != c2.ID {
		t.Fatalf("canaryClearHook calls = %v, want [%s %s]", cleared, c1.ID, c2.ID)
	}
}

func TestArchiveCampaignRedactsV4PackagingAndRecipePasswords(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)
	archiveDir := t.TempDir()
	svc.SetArchiveDirs(archiveDir, t.TempDir())

	acc, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{Name: "a1", Host: "127.0.0.1", Port: 2525, TLSMode: "none", FromAddress: "a1@test.local", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "tpl", Subject: "Hi", HTMLBody: "<p>Hello</p>", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "arch-v4-redact", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, Status: string(store.StatusCompleted),
	})
	if err != nil {
		t.Fatal(err)
	}
	const secretZipPW = "SuperSecretZipPW-99182"
	if err := st.IssuePayload(ctx, model.IssuedPayload{
		PayloadID:             "0123456789abcdef0123456789abcdef",
		CampaignID:            camp.ID,
		Source:                "campaign",
		KeyID:                 "k1",
		Status:                "active",
		ArtifactPassword:      secretZipPW,
		PackagingSnapshotJSON: `{"schema_version":1,"delivery":{"container":{"type":"zip","encryption":"aes256","password_mode":"fixed","password":"` + secretZipPW + `"}}}`,
		RecipeSnapshotJSON:    `{"delivery":{"container":{"password":"` + secretZipPW + `"}}}`,
	}, nil); err != nil {
		t.Fatalf("IssuePayload: %v", err)
	}

	if _, err := svc.ArchiveCampaign(ctx, camp.ID, "tester"); err != nil {
		t.Fatalf("ArchiveCampaign: %v", err)
	}
	archMeta, err := st.GetCampaignArchive(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(filepath.Join(archiveDir, archMeta.File))
	if err != nil {
		t.Fatalf("open archive zip: %v", err)
	}
	defer zr.Close()

	checkedIssued := false
	for _, f := range zr.File {
		if !strings.HasSuffix(f.Name, "issued_payloads.ndjson") && !strings.HasSuffix(f.Name, "issued_payloads.csv") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		checkedIssued = true
		if strings.Contains(string(raw), secretZipPW) {
			t.Fatalf("archive %s leaked plaintext password: %s", f.Name, string(raw))
		}
		if !strings.Contains(string(raw), "[REDACTED]") {
			t.Fatalf("expected [REDACTED] marker in archived %s: %s", f.Name, string(raw))
		}
	}
	if !checkedIssued {
		t.Fatal("issued_payloads.ndjson not found in archive zip")
	}
}

func TestCompleteCampaignSendJobStaleScheduleVersionGuard(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)

	camp, err := st.CreateCampaign(ctx, store.Campaign{Name: "stale-ver", Status: string(store.StatusRunning), ScheduleVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	job, err := st.CreateCampaignSendJob(ctx, store.CampaignSendJob{
		CampaignID: camp.ID, Kind: string(store.JobImmediate), BatchNo: 1, BatchSize: 10,
		RunAt: doctime.Now(), Status: string(store.JobRunning), ScheduleVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Completing a job that was already transitioned out of running returns completed=false.
	if err := st.FailCampaignSendJob(ctx, job.ID, "reconfigured"); err != nil {
		t.Fatal(err)
	}
	completed, err := st.CompleteCampaignSendJob(ctx, job.ID, 1, 0)
	if err != nil {
		t.Fatalf("CompleteCampaignSendJob: %v", err)
	}
	if completed {
		t.Fatal("expected cancelled job completion to return completed=false")
	}

	// 2. RunSendJob on a stale ScheduleVersion job must NOT complete or arm follow-up jobs.
	if _, err := st.BumpCampaignScheduleVersion(ctx, camp.ID); err != nil {
		t.Fatal(err)
	}
	staleJob, err := st.CreateCampaignSendJob(ctx, store.CampaignSendJob{
		CampaignID: camp.ID, Kind: string(store.JobInterval), BatchNo: 1, BatchSize: 10,
		RunAt: doctime.Now(), Status: string(store.JobRunning), ScheduleVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.RunSendJob(ctx, staleJob.ID)
	armed, err := st.CountCampaignSendJobs(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if armed != 0 {
		t.Fatalf("expected 0 armed follow-up jobs after stale ScheduleVersion RunSendJob, got %d", armed)
	}
}

func TestCleanupExtractedEvidencePreservesReferencedCASOnCancelledContext(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)
	evDir := t.TempDir()
	svc.SetArchiveDirs(t.TempDir(), evDir)

	sha := strings.Repeat("b", 64)
	rel := "blobs/bb/bb/" + sha
	fullPath := filepath.Join(evDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, []byte("live-cas-evidence"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := doctime.Now()
	if err := st.InsertEvidenceBlobAndLink(ctx, model.EvidenceBlob{
		SHA256: sha, RelPath: rel, SizeBytes: 17, MimeType: "image/png", CreatedAt: now,
	}, model.EvidenceLink{
		ID: "ev-live-1", PayloadID: "p-live", HostID: "h-live", Category: "screenshots",
		Name: "shot.png", BlobSHA256: sha, ReceivedAt: now, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	svc.cleanupExtractedEvidence(cancelledCtx, []string{fullPath}, nil)

	if _, err := os.Stat(fullPath); err != nil {
		t.Fatalf("live referenced CAS blob was erroneously deleted on cancelled ctx: %v", err)
	}
}
