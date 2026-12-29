package campaign

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phishguard/internal/api/shared"
	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	domainsite "phishguard/internal/domain/site"
	domainsmtp "phishguard/internal/domain/smtp"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
	"phishguard/pkg/i18n"
)

type fakeSiteRunner struct{ runningID string }

func (f fakeSiteRunner) IsRunning(id string) bool { return f.runningID != "" && id == f.runningID }

func openCampaignTestStore(t *testing.T) *sqlite.Store {
	t.Helper()
	_ = i18n.Load()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), filepath.Join(t.TempDir(), "campaign.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return sqlite.New(db)
}

func startCaptureSMTP(t *testing.T, onData func(rcpt, body string)) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen smtp: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
				say("220 test.relay ESMTP")
				var rcpt string
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					cmd := strings.ToUpper(strings.TrimSpace(line))
					switch {
					case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
						say("250-test.relay\r\n250 8BITMIME")
					case strings.HasPrefix(cmd, "RCPT"):
						if i := strings.IndexByte(line, '<'); i >= 0 {
							if j := strings.IndexByte(line[i+1:], '>'); j >= 0 {
								rcpt = strings.ToLower(strings.TrimSpace(line[i+1 : i+1+j]))
							}
						}
						say("250 OK")
					case cmd == "DATA":
						say("354 go")
						var body strings.Builder
						for {
							l, err := r.ReadString('\n')
							if err != nil {
								return
							}
							if l == ".\r\n" || l == ".\n" {
								if onData != nil {
									onData(rcpt, body.String())
								}
								say("250 queued")
								break
							}
							body.WriteString(l)
						}
					case cmd == "QUIT":
						say("221 bye")
						return
					default:
						say("250 OK")
					}
				}
			}(conn)
		}
	}()
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	return host, port
}

func TestCampaignLifecyclePrecheckAndResume(t *testing.T) {
	ctx := context.Background()
	st := openCampaignTestStore(t)
	acct, _ := st.CreateSMTPAccount(ctx, store.SMTPAccount{Name: "S", Host: "127.0.0.1", Port: 2525, FromAddress: "a@corp.example", TLSMode: "none", Mode: "relay", Status: "active"})
	tmpl, _ := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "T", Subject: "Hi", HTMLBody: `<a href="{{.ClickURL}}">go</a> {{.QRCode}}`, Status: "active"})
	site, _ := st.CreateSiteService(ctx, store.SiteService{
		Name: "Site", BindAddr: "127.0.0.1", Port: 18080, PublicURL: "http://127.0.0.1:18080", ScenarioID: "sc-1",
		Config: domainsite.Config{RoutePrefixes: domainsite.RoutePrefixes{Open: "op", Click: "go", QR: "scan"}},
	})
	svc := New(st, fakeSiteRunner{runningID: site.ID}, func(s, _ string) (string, error) { return s, nil }, nil)

	batchAt := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	c, err := svc.CreateCampaign(ctx, store.Campaign{
		Name: "Drill", SMTPAccountID: acct.ID, EmailTemplateID: tmpl.ID, SiteServiceID: site.ID,
		BatchSchedule: fmt.Sprintf(`[{"scheduled_at":%q,"batch_size":5}]`, batchAt),
	})
	if err != nil || c.Status != string(store.StatusDraft) {
		t.Fatalf("create = (%+v, %v), want draft", c.Status, err)
	}
	if _, err := st.AddTargets(ctx, c.ID, []string{"u1@corp.example"}); err != nil {
		t.Fatal(err)
	}
	pre, err := svc.BuildPrecheck(ctx, c.ID)
	if err != nil || !pre.Ready || pre.Warnings == 0 {
		t.Fatalf("precheck = (ready=%v warnings=%d err=%v)", pre.Ready, pre.Warnings, err)
	}

	// Draft with saved schedule arms as scheduled on start, then pauses cleanly.
	started, err := svc.SetCampaignStatusAndSyncJobs(ctx, c.ID, string(store.StatusRunning))
	if err != nil || started.Status != string(store.StatusScheduled) {
		t.Fatalf("start scheduled = (%q, %v)", started.Status, err)
	}
	paused, err := svc.SetCampaignStatusAndSyncJobs(ctx, c.ID, string(store.StatusPaused))
	if err != nil || paused.Status != string(store.StatusPaused) {
		t.Fatalf("pause = (%q, %v)", paused.Status, err)
	}
	if _, err := svc.SetCampaignStatusAndSyncJobs(ctx, c.ID, string(store.StatusDraft)); !errors.Is(err, ErrInvalidCampaignTransition) {
		t.Fatalf("invalid transition err = %v", err)
	}
	// Updating with replaceJobs bumps ScheduleVersion.
	updated, err := svc.UpdateCampaign(ctx, paused, true)
	if err != nil || updated.ScheduleVersion <= paused.ScheduleVersion {
		t.Fatalf("update schedule version = %d -> %d (%v)", paused.ScheduleVersion, updated.ScheduleVersion, err)
	}
	// Direct-MX shared provider warning check.
	origLookup := lookupMXHosts
	lookupMXHosts = func(_ context.Context, _ string) ([]string, error) { return []string{"mx.shared.example"}, nil }
	t.Cleanup(func() { lookupMXHosts = origLookup })
	var warned bool
	acc := store.SMTPAccount{FromAddress: "sec@corp.example"}
	mxCache := prefetchDirectMXHosts(ctx, []dmCheck{{key: "smtp_direct_mx", acc: acc}}, []string{"corp.example"})
	precheckDirectMXCached(ctx, "smtp_direct_mx", acc, []string{"corp.example"}, mxCache, func(key, _, status, _ string, _ bool) {
		if key == "smtp_direct_mx" && status == "warning" {
			warned = true
		}
	})
	if !warned {
		t.Fatal("expected direct-MX shared-provider warning")
	}
}

func TestSenderPoolStrategiesBreakerAndRouting(t *testing.T) {
	now := time.Now()
	mem := func(id string, prio, wt, cap int) domainsmtp.PoolMember {
		return domainsmtp.PoolMember{SMTPAccountID: id, Priority: prio, Weight: wt, DailyCap: cap}
	}
	h := NewSenderHealth()
	sp := &senderPool{
		pool:   store.SmtpPool{ID: "p1", Strategy: domainsmtp.PoolFailover, Members: []domainsmtp.PoolMember{mem("a", 1, 1, 2), mem("b", 2, 1, 0)}},
		routes: []routeEntry{{orgPath: "/acme/", accountID: "a", accountIDPath: 1}, {orgPath: "/acme/fin/", accountID: "b", accountIDPath: 2}},
		health: h, rrKey: "c1",
	}
	if r, err := sp.resolve("/acme/fin/ops/", now); err != nil || r.Account.ID != "b" || r.Reason != senderReasonRoute {
		t.Fatalf("deepest route = %+v (%v)", r, err)
	}
	for range breakerThreshold {
		h.RecordAccountFailure("a", now)
	}
	if ok, _ := h.Available(mem("a", 1, 1, 2), now.Add(time.Minute)); ok {
		t.Fatal("breaker should be open")
	}
	if _, err := sp.resolve("/acme/eng/", now.Add(time.Minute)); !errors.Is(err, ErrRoutedSenderUnavailable) {
		t.Fatalf("strict route isolation on tripped account = %v, want ErrRoutedSenderUnavailable", err)
	}
	h.Clear("a")
	h.WarmupDailyCounts(now.Format("2006-01-02"), map[string]int{"a": 2})
	if ok, rem := h.Available(mem("a", 1, 1, 2), now); ok || rem != 0 {
		t.Fatalf("daily cap after warmup = (%v,%d), want (false,0)", ok, rem)
	}
	if ok, _ := h.Available(mem("a", 1, 1, 2), now.Add(26*time.Hour)); !ok {
		t.Fatal("expected daily cap reset on next day")
	}
}

func TestConcurrentBatchStopAndDeliveryPipeline(t *testing.T) {
	origInterval := batchCancelCheckInterval
	batchCancelCheckInterval = 5 * time.Millisecond
	t.Cleanup(func() { batchCancelCheckInterval = origInterval })

	ctx := context.Background()
	st := openCampaignTestStore(t)
	secSvc := shared.NewSecretService([]byte("0123456789abcdef0123456789abcdef"))

	var (
		delivered sync.Map
		lastBody  atomic.Value
		holdOnce  sync.Once
		heldCh    = make(chan struct{})
		releaseCh = make(chan struct{})
		inFlight  atomic.Int32
	)
	host, port := startCaptureSMTP(t, func(rcpt, body string) {
		lastBody.Store(body)
		if strings.HasPrefix(rcpt, "u") && inFlight.Add(1) <= 4 {
			if inFlight.Load() == 4 {
				holdOnce.Do(func() { close(heldCh) })
			}
			<-releaseCh
		}
		delivered.Store(rcpt, true)
	})

	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(priv)
	dkimEnc, _ := secSvc.Encrypt(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), shared.LabelSMTPDKIMKey)

	acct, _ := st.CreateSMTPAccount(ctx, store.SMTPAccount{
		Name: "Relay", Host: host, Port: port, FromName: "Sec", FromAddress: "sec@corp.example",
		TLSMode: "none", Mode: "relay", Status: "active", EHLOName: "mail.corp.example",
		DKIMEnabled: true, DKIMDomain: "corp.example", DKIMSelector: "s1", DKIMPrivateKeyEnc: dkimEnc,
		CustomHeaders: map[string]string{"X-Org": "Acme"},
	})
	tmpl, _ := st.CreateEmailTemplate(ctx, store.EmailTemplate{
		Name: "T", Subject: "Hi {{.DisplayName}}", LinkLabels: "主按钮",
		HTMLBody: `<a href="{{.ClickURL}}">c</a><a href="{{.ClickURL_主按钮}}">l</a>{{.QRCode}}`,
		TextBody: `{{.ClickURL}}`, Status: "active",
	})
	site, _ := st.CreateSiteService(ctx, store.SiteService{
		Name: "S", BindAddr: "127.0.0.1", Port: 19999, PublicURL: "https://portal.corp.example",
		Config: domainsite.Config{RoutePrefixes: domainsite.RoutePrefixes{Open: "op", Click: "go", QR: "scan"}},
	})
	camp, _ := st.CreateCampaign(ctx, store.Campaign{
		Name: "Batch", SMTPAccountID: acct.ID, EmailTemplateID: tmpl.ID, SiteServiceID: site.ID,
		Status: string(store.StatusRunning), TrackPixel: 1, CustomHeaders: map[string]string{"X-Camp": "1"},
	})
	svc := New(st, fakeSiteRunner{runningID: site.ID}, secSvc.Decrypt, nil)
	svc.SetSecretCipher(secSvc.Encrypt)

	// Preview send: exercises DKIM, custom headers, inline QR, custom prefixes, zero DB side effects.
	prevRes, err := svc.SendCampaignPreviewEmail(ctx, camp.ID, "preview@corp.example", "Tester")
	if err != nil || !prevRes.DKIMSigned || prevRes.InlineQRCount != 1 || prevRes.HeadersApplied != 2 {
		t.Fatalf("preview = (%+v, %v)", prevRes, err)
	}
	body, _ := lastBody.Load().(string)
	if !strings.Contains(body, "DKIM-Signature:") || !strings.Contains(body, "X-Camp: 1") {
		t.Fatal("preview email missing DKIM or custom header")
	}

	// Distribution links & LinkURLs roundtrip.
	emails := make([]string, 16)
	for i := range emails {
		emails[i] = fmt.Sprintf("U%02d<u%02d@corp.example>", i, i)
	}
	if _, err := st.AddTargets(ctx, camp.ID, emails); err != nil {
		t.Fatal(err)
	}
	targets, _, _ := st.ListTargets(ctx, camp.ID, 1, 50)
	links, err := svc.GenerateDistributionLinks(ctx, camp.ID, []string{targets[0].ID}, false, false)
	if err != nil || len(links) != 1 || !strings.Contains(links[0].URL, "https://portal.corp.example/go/") {
		t.Fatalf("distribution links = (%+v, %v)", links, err)
	}
	if urls, err := svc.LinkURLs(ctx, camp.ID, []string{targets[0].ID}); err != nil || urls[targets[0].ID] != links[0].URL {
		t.Fatalf("LinkURLs mismatch: %v (%v)", urls, err)
	}

	// Concurrent batch dispatch with mid-batch stop preserves in-flight sends and leaves zero orphaned claims.
	job, _ := st.CreateCampaignSendJob(ctx, store.CampaignSendJob{
		CampaignID: camp.ID, Kind: string(domaincampaign.JobImmediate), Status: string(domaincampaign.JobRunning), BatchSize: len(emails),
	})
	doneCh := make(chan struct {
		sent, failed int
		err          error
	}, 1)
	go func() {
		s, f, e := svc.SendCampaignBatch(ctx, camp, len(emails), job.ID, nil)
		doneCh <- struct {
			sent, failed int
			err          error
		}{s, f, e}
	}()
	select {
	case <-heldCh:
	case <-time.After(5 * time.Second):
		close(releaseCh)
		t.Fatal("timed out waiting for concurrent workers")
	}
	_ = st.CancelPendingCampaignSendJobs(ctx, camp.ID)
	_ = st.SetCampaignStatus(ctx, camp.ID, string(store.StatusPaused))
	time.Sleep(15 * time.Millisecond)
	close(releaseCh)

	res := <-doneCh
	if !errors.Is(res.err, ErrSendStopped) || res.failed != 0 || res.sent < 4 {
		t.Fatalf("concurrent stop res = (%+v), want ErrSendStopped, failed=0, sent>=4", res)
	}
	var sentTargetID string
	rows, _, _ := st.ListTargets(ctx, camp.ID, 1, 100)
	for _, row := range rows {
		if row.SendStatus == string(domaincampaign.SendClaimed) {
			t.Fatalf("orphaned SendClaimed target %s", row.Email)
		}
		if row.SendStatus == string(domaincampaign.SendSent) && sentTargetID == "" {
			sentTargetID = row.ID
		}
	}

	// ManualResend works on a previously sent target and records outcome.
	mr, err := svc.ManualResend(ctx, camp.ID, sentTargetID)
	if err != nil || mr.SendErr != nil || mr.RecordErr != nil || mr.Withdrawn {
		t.Fatalf("ManualResend = (%+v, %v)", mr, err)
	}

	// Single-account virtual pool reflects effective cap + scheduler start/stop/restart lifecycle.
	if sp, err := svc.loadSenderPool(ctx, camp); err != nil || sp == nil || len(sp.pool.Members) != 1 {
		t.Fatalf("loadSenderPool(single) = (%+v, %v)", sp, err)
	}
	sch := NewScheduler(svc)
	sch.Start()
	sch.Stop(2 * time.Second)
	sch.Start()
	sch.Stop(2 * time.Second)
	if sch.Stats().Running {
		t.Fatal("scheduler should report Running=false after Stop")
	}
}

func TestRetryFailedTargetsPreservesFutureWaves(t *testing.T) {
	ctx := context.Background()
	st := openCampaignTestStore(t)
	svc := New(st, nil, nil, nil)

	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name:   "Wave Retry Drill",
		Status: string(domaincampaign.StatusRunning),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, camp.ID, []string{"failed@example.test", "future@example.test"}); err != nil {
		t.Fatal(err)
	}
	targets, _, err := st.ListTargets(ctx, camp.ID, 1, 10)
	if err != nil || len(targets) != 2 {
		t.Fatalf("targets = %d (%v)", len(targets), err)
	}
	var failedID, futureID string
	for _, tgt := range targets {
		if tgt.Email == "failed@example.test" {
			failedID = tgt.ID
		} else {
			futureID = tgt.ID
		}
	}
	// Mark failed target as failed via Claim + RecordTargetSendOutcome.
	if ok, err := st.ClaimTargetSend(ctx, failedID, ""); err != nil || !ok {
		t.Fatalf("claim failed target: ok=%v err=%v", ok, err)
	}
	if _, err := st.RecordTargetOutcome(ctx, domaincampaign.TargetOutcome{
		CampaignID: camp.ID, TargetID: failedID, Email: "failed@example.test",
		Action: string(domaincampaign.ClaimSend), Status: domaincampaign.SendFailed, Message: "temp smtp error",
	}); err != nil {
		t.Fatal(err)
	}

	// Arm a future pending wave job for wave 2.
	futureRunAt := time.Now().Add(2 * time.Hour)
	waveJob, err := st.CreateCampaignSendJob(ctx, store.CampaignSendJob{
		CampaignID: camp.ID,
		Kind:       string(domaincampaign.JobBatchSchedule),
		BatchNo:    2,
		BatchSize:  1,
		RunAt:      doctime.New(futureRunAt),
		Status:     string(domaincampaign.JobPending),
	})
	if err != nil {
		t.Fatal(err)
	}

	retried, retryJob, err := svc.RetryFailedTargets(ctx, camp.ID)
	if err != nil {
		t.Fatalf("RetryFailedTargets: %v", err)
	}
	if retried != 1 || retryJob.ID == "" {
		t.Fatalf("retried=%d retryJob=%+v", retried, retryJob)
	}
	if !strings.Contains(retryJob.TargetIDsJSON, failedID) || strings.Contains(retryJob.TargetIDsJSON, futureID) {
		t.Fatalf("retry job TargetIDsJSON = %q, want only %q", retryJob.TargetIDsJSON, failedID)
	}
	// Future wave job must STILL be pending (not cancelled!).
	gotWave, err := st.GetCampaignSendJob(ctx, waveJob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotWave.Status != string(domaincampaign.JobPending) {
		t.Fatalf("future wave job status = %q, want pending", gotWave.Status)
	}
}
