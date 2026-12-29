package campaign

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	domainsite "phishguard/internal/domain/site"
	domainsmtp "phishguard/internal/domain/smtp"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
)

// startPreDataRejectSMTP starts a local SMTP stub that rejects MAIL FROM with 421,
// triggering mailer.PreDataError on every delivery attempt.
func startPreDataRejectSMTP(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen reject smtp: %v", err)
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
				say("220 reject.relay ESMTP")
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					cmd := strings.ToUpper(strings.TrimSpace(line))
					switch {
					case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
						say("250-reject.relay\r\n250 8BITMIME")
					case strings.HasPrefix(cmd, "MAIL"):
						say("421 4.7.0 temporary rate limit")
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

func setupPoolCampaignFixture(t *testing.T, st *sqlite.Store) (*Service, store.EmailTemplate, store.SiteService) {
	t.Helper()
	ctx := context.Background()
	tmpl, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{
		Name: "PoolTmpl", Subject: "Notice {{.DisplayName}}",
		HTMLBody: `<a href="{{.ClickURL}}">open</a>`, TextBody: `{{.ClickURL}}`, Status: "active",
	})
	if err != nil {
		t.Fatalf("create template: %v", err)
	}
	site, err := st.CreateSiteService(ctx, store.SiteService{
		Name: "PoolSite", BindAddr: "127.0.0.1", Port: 19888, PublicURL: "https://pool.corp.example",
		Config: domainsite.Config{RoutePrefixes: domainsite.RoutePrefixes{Open: "op", Click: "go", QR: "scan"}},
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	svc := New(st, fakeSiteRunner{runningID: site.ID}, func(s, _ string) (string, error) { return s, nil }, nil)
	return svc, tmpl, site
}

func TestPoolRoundRobinConcurrentCapsAndNoSerialDowngrade(t *testing.T) {
	ctx := context.Background()
	st := openCampaignTestStore(t)
	svc, tmpl, site := setupPoolCampaignFixture(t, st)

	var (
		mu             sync.Mutex
		sentByAcct     = map[string]int{}
		seenRcpt       = map[string]int{}
		inFlight       atomic.Int32
		maxParallel    atomic.Int32
		barrierOnce    sync.Once
		barrierReached = make(chan struct{})
	)
	makeSMTP := func(label string, capVal int) store.SMTPAccount {
		host, port := startCaptureSMTP(t, func(rcpt, _ string) {
			cur := inFlight.Add(1)
			for {
				prev := maxParallel.Load()
				if cur <= prev || maxParallel.CompareAndSwap(prev, cur) {
					break
				}
			}
			if cur >= 2 {
				barrierOnce.Do(func() { close(barrierReached) })
			} else {
				select {
				case <-barrierReached:
				case <-time.After(150 * time.Millisecond):
				}
			}
			inFlight.Add(-1)
			mu.Lock()
			sentByAcct[label]++
			seenRcpt[rcpt]++
			mu.Unlock()
		})
		acct, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
			Name: label, Host: host, Port: port, FromAddress: label + "@corp.example",
			TLSMode: "none", Mode: "relay", Status: "active", DailyCap: capVal,
		})
		if err != nil {
			t.Fatalf("create acct %s: %v", label, err)
		}
		return acct
	}

	s1, s2, w1 := makeSMTP("strong1", 10), makeSMTP("strong2", 10), makeSMTP("weak1", 2)
	pool, err := st.CreateSmtpPool(ctx, store.SmtpPool{
		Name: "RR-Cap-Pool", Strategy: domainsmtp.PoolRoundRobin,
		Members: []domainsmtp.PoolMember{
			{SMTPAccountID: s1.ID, Priority: 1, Weight: 1},
			{SMTPAccountID: s2.ID, Priority: 2, Weight: 1},
			{SMTPAccountID: w1.ID, Priority: 3, Weight: 1},
		},
	})
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "RR-Cap", SMTPPoolID: pool.ID, EmailTemplateID: tmpl.ID, SiteServiceID: site.ID,
		Status: string(store.StatusRunning),
	})
	if err != nil {
		t.Fatalf("create campaign: %v", err)
	}
	emails := make([]string, 12)
	for i := range emails {
		emails[i] = fmt.Sprintf("rr%02d@corp.example", i)
	}
	if _, err := st.AddTargets(ctx, camp.ID, emails); err != nil {
		t.Fatal(err)
	}

	sent, failed, err := svc.SendCampaignBatch(ctx, camp, 12, "", nil)
	if err != nil || sent != 12 || failed != 0 {
		t.Fatalf("SendCampaignBatch = (sent=%d failed=%d err=%v), want (12, 0, nil)", sent, failed, err)
	}
	if maxParallel.Load() < 2 {
		t.Fatalf("expected concurrent multi-account sending even with weak1 daily_cap=2 < batch=12; maxParallel=%d", maxParallel.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if sentByAcct["weak1"] != 2 {
		t.Fatalf("weak1 sent = %d, want exactly 2 (stopped at daily_cap)", sentByAcct["weak1"])
	}
	if sentByAcct["strong1"]+sentByAcct["strong2"] != 10 {
		t.Fatalf("strong accounts sent = %d+%d, want 10", sentByAcct["strong1"], sentByAcct["strong2"])
	}
	if len(seenRcpt) != 12 {
		t.Fatalf("unique recipients = %d, want 12", len(seenRcpt))
	}
}

func TestPoolWeightedDeterministicPartitionAcrossBatches(t *testing.T) {
	ctx := context.Background()
	st := openCampaignTestStore(t)
	svc, tmpl, site := setupPoolCampaignFixture(t, st)

	var (
		mu         sync.Mutex
		sentByAcct = map[string]int{}
		weakDoneAt time.Time
		slowDoneAt time.Time
	)
	makeSMTP := func(label string, delay time.Duration) store.SMTPAccount {
		host, port := startCaptureSMTP(t, func(_, _ string) {
			if delay > 0 {
				time.Sleep(delay)
			}
			now := time.Now()
			mu.Lock()
			sentByAcct[label]++
			if label == "w1" {
				weakDoneAt = now
			}
			if label == "s1" {
				slowDoneAt = now
			}
			mu.Unlock()
		})
		acct, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
			Name: label, Host: host, Port: port, FromAddress: label + "@corp.example",
			TLSMode: "none", Mode: "relay", Status: "active",
		})
		if err != nil {
			t.Fatalf("create acct %s: %v", label, err)
		}
		return acct
	}

	// s1 is intentionally slower (60ms/email) to prove w1/w2 are not blocked by s1 AND do not steal s1's weighted share.
	s1 := makeSMTP("s1", 60*time.Millisecond)
	s2 := makeSMTP("s2", 0)
	w1 := makeSMTP("w1", 0)
	w2 := makeSMTP("w2", 0)

	pool, err := st.CreateSmtpPool(ctx, store.SmtpPool{
		Name: "Weighted-Pool", Strategy: domainsmtp.PoolWeighted,
		Members: []domainsmtp.PoolMember{
			{SMTPAccountID: s1.ID, Priority: 1, Weight: 3},
			{SMTPAccountID: s2.ID, Priority: 2, Weight: 3},
			{SMTPAccountID: w1.ID, Priority: 3, Weight: 1},
			{SMTPAccountID: w2.ID, Priority: 4, Weight: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "Weighted-Drill", SMTPPoolID: pool.ID, EmailTemplateID: tmpl.ID, SiteServiceID: site.ID,
		Status: string(store.StatusRunning),
	})
	if err != nil {
		t.Fatal(err)
	}
	emails := make([]string, 16)
	for i := range emails {
		emails[i] = fmt.Sprintf("wt%02d@corp.example", i)
	}
	if _, err := st.AddTargets(ctx, camp.ID, emails); err != nil {
		t.Fatal(err)
	}

	// Send across 4 batches of 4 targets (non-multiple of total weight 8) to verify persistent SWRR state.
	for batch := range 4 {
		sent, failed, err := svc.SendCampaignBatch(ctx, camp, 4, "", nil)
		if err != nil || sent != 4 || failed != 0 {
			t.Fatalf("batch %d = (%d, %d, %v), want (4, 0, nil)", batch, sent, failed, err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	// Exact 3:3:1:1 over 16 emails => 6, 6, 2, 2!
	if sentByAcct["s1"] != 6 || sentByAcct["s2"] != 6 || sentByAcct["w1"] != 2 || sentByAcct["w2"] != 2 {
		t.Fatalf("weighted distribution = %+v, want s1=6 s2=6 w1=2 w2=2", sentByAcct)
	}
	if !weakDoneAt.IsZero() && !slowDoneAt.IsZero() && weakDoneAt.After(slowDoneAt) {
		t.Fatalf("weak account w1 finished after slow s1 (%v > %v); expected independent concurrent pipelines", weakDoneAt, slowDoneAt)
	}
}

func TestPoolHourlyCapAndWarmupPersistence(t *testing.T) {
	ctx := context.Background()
	st := openCampaignTestStore(t)
	svc, tmpl, site := setupPoolCampaignFixture(t, st)

	host, port := startCaptureSMTP(t, nil)
	acct, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
		Name: "HourlyLimited", Host: host, Port: port, FromAddress: "hr@corp.example",
		TLSMode: "none", Mode: "relay", Status: "active", HourlyCap: 2, MinIntervalSec: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := st.CreateSmtpPool(ctx, store.SmtpPool{
		Name: "HourlyPool", Strategy: domainsmtp.PoolRoundRobin,
		Members: []domainsmtp.PoolMember{
			{SMTPAccountID: acct.ID, Priority: 1, Weight: 1, HourlyCap: 0, MinIntervalSec: 0},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "HourlyDrill", SMTPPoolID: pool.ID, EmailTemplateID: tmpl.ID, SiteServiceID: site.ID,
		Status: string(store.StatusRunning),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, camp.ID, []string{"h1@corp.example", "h2@corp.example", "h3@corp.example"}); err != nil {
		t.Fatal(err)
	}

	sent, failed, err := svc.SendCampaignBatch(ctx, camp, 3, "", nil)
	if !errors.Is(err, ErrNoHealthySender) || sent != 2 || failed != 0 {
		t.Fatalf("first batch = (sent=%d failed=%d err=%v), want (2, 0, ErrNoHealthySender)", sent, failed, err)
	}

	// Simulate process restart: a fresh Service warms both daily and hourly counters from campaign_send_logs.
	restartedSvc := New(st, fakeSiteRunner{runningID: site.ID}, func(s, _ string) (string, error) { return s, nil }, nil)
	if err := restartedSvc.WarmupSenderDailyCaps(ctx); err != nil {
		t.Fatalf("WarmupSenderDailyCaps: %v", err)
	}
	sent2, failed2, err2 := restartedSvc.SendCampaignBatch(ctx, camp, 3, "", nil)
	if !errors.Is(err2, ErrNoHealthySender) || sent2 != 0 || failed2 != 0 {
		t.Fatalf("post-restart batch = (sent=%d failed=%d err=%v), want (0, 0, ErrNoHealthySender)", sent2, failed2, err2)
	}

	// Verify effectiveMemberInterval floor + jitter semantics: max(account floor, campaign range).
	c25 := store.Campaign{SendPerEmailIntervalSeconds: 25, SendPerEmailIntervalMaxSeconds: 25}
	if d := effectiveMemberInterval(domainsmtp.PoolMember{MinIntervalSec: 12}, c25); d != 25*time.Second {
		t.Fatalf("slower campaign interval = %v, want 25s", d)
	}
	if d := effectiveMemberInterval(domainsmtp.PoolMember{MinIntervalSec: 40}, c25); d != 40*time.Second {
		t.Fatalf("account floor interval = %v, want 40s", d)
	}
	if d := effectiveMemberInterval(domainsmtp.PoolMember{MinIntervalSec: 0}, c25); d != 25*time.Second {
		t.Fatalf("fallback campaign interval = %v, want 25s", d)
	}
	cRange := store.Campaign{SendPerEmailIntervalSeconds: 10, SendPerEmailIntervalMaxSeconds: 30}
	for range 20 {
		d := effectiveMemberInterval(domainsmtp.PoolMember{MinIntervalSec: 20}, cRange)
		if d < 20*time.Second || d > 30*time.Second {
			t.Fatalf("clamped jitter interval = %v, want [20s, 30s]", d)
		}
	}
}

func TestPoolStrictOrgRoutingIsolationAndConcurrentDepartments(t *testing.T) {
	origBackoff := preDataRetryBackoff
	preDataRetryBackoff = 5 * time.Millisecond
	t.Cleanup(func() { preDataRetryBackoff = origBackoff })

	ctx := context.Background()
	st := openCampaignTestStore(t)
	svc, tmpl, site := setupPoolCampaignFixture(t, st)

	root, err := st.CreateUnit(ctx, store.OrgUnit{Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	deptA, err := st.CreateUnit(ctx, store.OrgUnit{Name: "Finance", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	deptB, err := st.CreateUnit(ctx, store.OrgUnit{Name: "Engineering", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	deptC, err := st.CreateUnit(ctx, store.OrgUnit{Name: "HR", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		received = map[string][]string{}
	)
	makeSMTP := func(label string) store.SMTPAccount {
		host, port := startCaptureSMTP(t, func(rcpt, _ string) {
			mu.Lock()
			received[label] = append(received[label], rcpt)
			mu.Unlock()
		})
		acct, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
			Name: label, Host: host, Port: port, FromAddress: label + "@corp.example",
			TLSMode: "none", Mode: "relay", Status: "active",
		})
		if err != nil {
			t.Fatal(err)
		}
		return acct
	}

	acctA, acctB, acctC := makeSMTP("acctA"), makeSMTP("acctB"), makeSMTP("acctC")
	pool, err := st.CreateSmtpPool(ctx, store.SmtpPool{
		Name: "OrgRoutePool", Strategy: domainsmtp.PoolRoundRobin,
		Members: []domainsmtp.PoolMember{
			{SMTPAccountID: acctA.ID, Priority: 1, Weight: 1},
			{SMTPAccountID: acctB.ID, Priority: 2, Weight: 1},
			{SMTPAccountID: acctC.ID, Priority: 3, Weight: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "OrgRouteDrill", SMTPPoolID: pool.ID, EmailTemplateID: tmpl.ID, SiteServiceID: site.ID,
		Status: string(store.StatusRunning),
		SenderRoutes: []store.CampaignSenderRoute{
			{OrgUnitID: deptA.ID, SMTPAccountID: acctA.ID},
			{OrgUnitID: deptB.ID, SMTPAccountID: acctB.ID},
			{OrgUnitID: deptC.ID, SMTPAccountID: acctC.ID},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Enroll recipients clustered by department (4 in Finance first, then 4 in Engineering, then 4 in HR).
	enrollDept := func(unitID, prefix string, n int) {
		var pids []string
		for i := range n {
			email := fmt.Sprintf("%s%d@corp.example", prefix, i)
			p, err := st.CreatePerson(ctx, store.Person{
				DisplayName: email, Status: "active",
				Addresses: []store.PersonAddress{{Address: email, Kind: "work", IsPrimary: true}},
			})
			if err != nil {
				t.Fatalf("create person %s: %v", email, err)
			}
			if _, err := st.AssignMembership(ctx, store.Membership{PersonID: p.ID, OrgUnitID: unitID, IsPrimary: true}); err != nil {
				t.Fatalf("assign membership %s: %v", email, err)
			}
			pids = append(pids, p.ID)
		}
		if _, _, err := st.AddTargetsByPersonIDs(ctx, camp.ID, pids); err != nil {
			t.Fatalf("add targets %s: %v", prefix, err)
		}
	}
	enrollDept(deptA.ID, "fin", 4)
	enrollDept(deptB.ID, "eng", 4)
	enrollDept(deptC.ID, "hr", 4)

	// 1. First batch of 6 MUST interleave across all 3 departments (2 each) rather than sending 4 Finance + 2 Engineering.
	sent, failed, err := svc.SendCampaignBatch(ctx, camp, 6, "", nil)
	if err != nil || sent != 6 || failed != 0 {
		t.Fatalf("interleaved batch = (%d, %d, %v), want (6, 0, nil)", sent, failed, err)
	}
	mu.Lock()
	gotA1, gotB1, gotC1 := len(received["acctA"]), len(received["acctB"]), len(received["acctC"])
	mu.Unlock()
	if gotA1 != 2 || gotB1 != 2 || gotC1 != 2 {
		t.Fatalf("interleaved batch counts = A:%d B:%d C:%d, want 2/2/2", gotA1, gotB1, gotC1)
	}

	// 2. Trip acctA's circuit breaker. Next batch MUST finish Engineering & HR via acctB/acctC while
	// NEVER sending Finance targets via acctB or acctC!
	for range breakerThreshold {
		svc.senderHealth.RecordAccountFailure(acctA.ID, time.Now())
	}
	sent, failed, err = svc.SendCampaignBatch(ctx, camp, 6, "", nil)
	if err != nil || sent != 4 || failed != 0 {
		t.Fatalf("batch with tripped acctA = (%d, %d, %v), want (4, 0, nil)", sent, failed, err)
	}
	mu.Lock()
	for _, rcpt := range append(append([]string{}, received["acctB"]...), received["acctC"]...) {
		if strings.HasPrefix(rcpt, "fin") {
			t.Fatalf("strict org isolation violated: Finance target %s was delivered by non-Finance account", rcpt)
		}
	}
	mu.Unlock()

	// 3. Only the 2 Finance targets remain pending while acctA is tripped -> batch pauses cleanly with ErrNoHealthySender.
	sent, failed, err = svc.SendCampaignBatch(ctx, camp, 6, "", nil)
	if !errors.Is(err, ErrNoHealthySender) || sent != 0 || failed != 0 {
		t.Fatalf("blocked finance-only batch = (%d, %d, %v), want (0, 0, ErrNoHealthySender)", sent, failed, err)
	}
	if !strings.Contains(err.Error(), "未跨账号代发") {
		t.Fatalf("expected clear strict-isolation pause message, got: %v", err)
	}
	pending, err := st.ListPendingTargets(ctx, camp.ID, 10)
	if err != nil || len(pending) != 2 {
		t.Fatalf("remaining Finance targets = %d (%v), want 2 still pending", len(pending), err)
	}

	// 4. Once acctA recovers, it finishes the 2 held-back Finance targets.
	svc.ClearSenderBreaker(acctA.ID)
	sent, failed, err = svc.SendCampaignBatch(ctx, camp, 6, "", nil)
	if err != nil || sent != 2 || failed != 0 {
		t.Fatalf("recovery batch = (%d, %d, %v), want (2, 0, nil)", sent, failed, err)
	}
}

func TestPoolMidBatchPreDataTripIsolatesRoutedButFailsOverUnrouted(t *testing.T) {
	origBackoff := preDataRetryBackoff
	preDataRetryBackoff = 5 * time.Millisecond
	t.Cleanup(func() { preDataRetryBackoff = origBackoff })

	ctx := context.Background()
	st := openCampaignTestStore(t)
	svc, tmpl, site := setupPoolCampaignFixture(t, st)

	root, _ := st.CreateUnit(ctx, store.OrgUnit{Name: "Corp"})
	deptBad, _ := st.CreateUnit(ctx, store.OrgUnit{Name: "StrictDept", ParentID: root.ID})

	badHost, badPort := startPreDataRejectSMTP(t)
	acctBad, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
		Name: "BrokenSMTP", Host: badHost, Port: badPort, FromAddress: "bad@corp.example",
		TLSMode: "none", Mode: "relay", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu        sync.Mutex
		goodRcpts []string
	)
	goodHost, goodPort := startCaptureSMTP(t, func(rcpt, _ string) {
		mu.Lock()
		goodRcpts = append(goodRcpts, rcpt)
		mu.Unlock()
	})
	acctGood, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
		Name: "HealthySMTP", Host: goodHost, Port: goodPort, FromAddress: "good@corp.example",
		TLSMode: "none", Mode: "relay", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}

	pool, err := st.CreateSmtpPool(ctx, store.SmtpPool{
		Name: "MixedFailoverPool", Strategy: domainsmtp.PoolRoundRobin,
		Members: []domainsmtp.PoolMember{
			{SMTPAccountID: acctBad.ID, Priority: 1, Weight: 1},
			{SMTPAccountID: acctGood.ID, Priority: 2, Weight: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "MixedFailoverDrill", SMTPPoolID: pool.ID, EmailTemplateID: tmpl.ID, SiteServiceID: site.ID,
		Status: string(store.StatusRunning),
		SenderRoutes: []store.CampaignSenderRoute{
			{OrgUnitID: deptBad.ID, SMTPAccountID: acctBad.ID},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 5 strict-routed targets bound to BrokenSMTP + 4 unrouted targets.
	var strictPIDs []string
	for i := range 5 {
		email := fmt.Sprintf("strict%d@corp.example", i)
		p, err := st.CreatePerson(ctx, store.Person{
			DisplayName: email, Status: "active",
			Addresses: []store.PersonAddress{{Address: email, Kind: "work", IsPrimary: true}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.AssignMembership(ctx, store.Membership{PersonID: p.ID, OrgUnitID: deptBad.ID, IsPrimary: true}); err != nil {
			t.Fatal(err)
		}
		strictPIDs = append(strictPIDs, p.ID)
	}
	if _, _, err := st.AddTargetsByPersonIDs(ctx, camp.ID, strictPIDs); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, camp.ID, []string{"free1@corp.example", "free2@corp.example", "free3@corp.example", "free4@corp.example"}); err != nil {
		t.Fatal(err)
	}

	sent, failed, err := svc.SendCampaignBatch(ctx, camp, 20, "", nil)
	if err != nil {
		t.Fatalf("unexpected fatal err = %v (sent=%d failed=%d)", err, sent, failed)
	}
	if sent != 4 {
		t.Fatalf("expected all 4 unrouted targets delivered via HealthySMTP failover, got sent=%d failed=%d", sent, failed)
	}
	mu.Lock()
	for _, rcpt := range goodRcpts {
		if strings.HasPrefix(rcpt, "strict") {
			t.Fatalf("strict-routed target %s was delivered by HealthySMTP after BrokenSMTP pre-DATA errors!", rcpt)
		}
	}
	mu.Unlock()
	// After 3 consecutive pre-DATA failures trip BrokenSMTP, the remaining strict-routed targets stay pending.
	pending, err := st.ListPendingTargets(ctx, camp.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) == 0 {
		t.Fatalf("expected tripped BrokenSMTP to hold back remaining strict-routed targets as pending, got 0 pending (failed=%d)", failed)
	}
}

func TestCampaignSingleAccountWithDepartmentRoutesAndCuratedWave(t *testing.T) {
	ctx := context.Background()
	st := openCampaignTestStore(t)
	svc, tmpl, site := setupPoolCampaignFixture(t, st)

	root, err := st.CreateUnit(ctx, store.OrgUnit{Name: "Corp"})
	if err != nil {
		t.Fatal(err)
	}
	fin, err := st.CreateUnit(ctx, store.OrgUnit{Name: "Finance", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	rd, err := st.CreateUnit(ctx, store.OrgUnit{Name: "RD", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	got := map[string][]string{}
	makeAcct := func(label string) store.SMTPAccount {
		h, p := startCaptureSMTP(t, func(rcpt, _ string) {
			mu.Lock()
			got[label] = append(got[label], rcpt)
			mu.Unlock()
		})
		a, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
			Name: label, Host: h, Port: p, FromAddress: label + "@corp.example",
			TLSMode: "none", Mode: "relay", Status: "active",
		})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	defaultAcct := makeAcct("default")
	finAcct := makeAcct("fin")

	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "SinglePlusRoutes", SMTPAccountID: defaultAcct.ID, EmailTemplateID: tmpl.ID, SiteServiceID: site.ID,
		Status: string(store.StatusRunning),
		SenderRoutes: []store.CampaignSenderRoute{
			{OrgUnitID: fin.ID, SMTPAccountID: finAcct.ID},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	enroll := func(unitID, email string) {
		p, err := st.CreatePerson(ctx, store.Person{
			DisplayName: email, Status: "active",
			Addresses: []store.PersonAddress{{Address: email, Kind: "work", IsPrimary: true}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.AssignMembership(ctx, store.Membership{PersonID: p.ID, OrgUnitID: unitID, IsPrimary: true}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.AddTargetsByPersonIDs(ctx, camp.ID, []string{p.ID}); err != nil {
			t.Fatal(err)
		}
	}
	enroll(fin.ID, "fin1@corp.example")
	enroll(rd.ID, "rd1@corp.example")

	targets, _, err := st.ListTargets(ctx, camp.ID, 1, 10)
	if err != nil || len(targets) != 2 {
		t.Fatalf("targets = (%d, %v)", len(targets), err)
	}
	waveIDs := []string{targets[0].ID, targets[1].ID}
	sent, failed, err := svc.SendCampaignBatch(ctx, camp, 10, "wave-1", waveIDs)
	if err != nil || sent != 2 || failed != 0 {
		t.Fatalf("curated wave send = (%d, %d, %v), want (2, 0, nil)", sent, failed, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got["fin"]) != 1 || got["fin"][0] != "fin1@corp.example" {
		t.Fatalf("finAcct got = %v, want [fin1@corp.example]", got["fin"])
	}
	if len(got["default"]) != 1 || got["default"][0] != "rd1@corp.example" {
		t.Fatalf("defaultAcct got = %v, want [rd1@corp.example]", got["default"])
	}
}
