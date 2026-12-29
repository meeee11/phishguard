package campaign

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"phishguard/internal/store"
)

func TestSendCanaryTestDeliveryIsolationAndReset(t *testing.T) {
	ctx := context.Background()
	st := openCampaignTestStore(t)

	var mu sync.Mutex
	captured := map[string]string{}
	host, port := startCaptureSMTP(t, func(rcpt, body string) {
		mu.Lock()
		captured[rcpt] = body
		mu.Unlock()
	})

	smtpAcct, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
		Name: "Canary Relay", Host: host, Port: port, FromAddress: "secops@corp.test",
		TLSMode: "none", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{
		Name: "Canary Template", Subject: "Security Check for {{.DisplayName}}", Status: "active",
		HTMLBody: `<p>Hi {{.DisplayName}}, <a href="{{.ClickURL}}">Verify Account</a></p>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	site, err := st.CreateSiteService(ctx, store.SiteService{
		Name: "Canary Site", BindAddr: "127.0.0.1", Port: 18443, Scheme: "https",
		PublicURL: "https://sso.canary.test", Status: "running",
	})
	if err != nil {
		t.Fatal(err)
	}
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "Q4 Drill", SMTPAccountID: smtpAcct.ID, EmailTemplateID: tmpl.ID,
		SiteServiceID: site.ID, TrackPixel: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Stopped site must be rejected before sending.
	stoppedSvc := New(st, fakeSiteRunner{runningID: ""}, nil, nil)
	if _, err := stoppedSvc.SendCanaryTest(ctx, camp.ID, []CanaryRecipientInput{{Email: "qa1@corp.test"}}, false); !errors.Is(err, ErrCanarySiteNotRunning) {
		t.Fatalf("stopped site err = %v, want ErrCanarySiteNotRunning", err)
	}

	// 2. Running site delivers real tracked canary emails to 2 internal testers.
	svc := New(st, fakeSiteRunner{runningID: site.ID}, nil, nil)
	res, err := svc.SendCanaryTest(ctx, camp.ID, []CanaryRecipientInput{
		{Email: "qa1@corp.test", DisplayName: "QA One"},
		{Email: "QA1@corp.test"}, // case-insensitive duplicate should be deduped
		{Email: "qa2@corp.test"},
	}, false)
	if err != nil {
		t.Fatalf("SendCanaryTest: %v", err)
	}
	if res.Attempted != 2 || res.Sent != 2 || res.Failed != 0 {
		t.Fatalf("unexpected canary send counts: %+v", res)
	}
	if !res.Status.Stages.Delivered || res.Status.LinkVerified || res.Status.Summary.Sent != 2 {
		t.Fatalf("unexpected canary status: %+v", res.Status)
	}

	mu.Lock()
	body1, ok1 := captured["qa1@corp.test"]
	body2, ok2 := captured["qa2@corp.test"]
	mu.Unlock()
	if !ok1 || !ok2 {
		t.Fatalf("expected 2 SMTP deliveries, got keys=%v", len(captured))
	}
	for rcpt, body := range map[string]string{"qa1@corp.test": body1, "qa2@corp.test": body2} {
		unfolded := strings.ReplaceAll(strings.ReplaceAll(body, "=\r\n", ""), "=\n", "")
		if !strings.Contains(unfolded, "X-PhishGuard-Canary: 1") {
			t.Errorf("%s missing X-PhishGuard-Canary header", rcpt)
		}
		if !strings.Contains(unfolded, "https://sso.canary.test/r/") || !strings.Contains(unfolded, "https://sso.canary.test/o/") {
			t.Errorf("%s missing real tracking URLs in body: %s", rcpt, unfolded)
		}
	}

	// Official campaign_targets & campaign_events must remain strictly 0.
	if _, tgtTotal, err := st.ListTargets(ctx, camp.ID, 1, 20); err != nil || tgtTotal != 0 {
		t.Fatalf("canary created official targets: total=%d err=%v", tgtTotal, err)
	}
	if _, evTotal, err := st.ListCampaignEvents(ctx, camp.ID, 1, 20); err != nil || evTotal != 0 {
		t.Fatalf("canary created official events: total=%d err=%v", evTotal, err)
	}

	// 3. ResetPrevious=true clears old targets before new run.
	clearHookCalled := false
	svc.SetCanaryClearHook(func(cid string, _ []string) {
		if cid == camp.ID {
			clearHookCalled = true
		}
	})
	res2, err := svc.SendCanaryTest(ctx, camp.ID, []CanaryRecipientInput{{Email: "qa3@corp.test"}}, true)
	if err != nil {
		t.Fatalf("SendCanaryTest reset: %v", err)
	}
	if !clearHookCalled || res2.Status.Summary.Total != 1 || res2.Status.Targets[0].Email != "qa3@corp.test" {
		t.Fatalf("reset run mismatch: hook=%v status=%+v", clearHookCalled, res2.Status)
	}

	// 4. Too many recipients rejected cleanly.
	many := make([]CanaryRecipientInput, CanaryMaxRecipients+1)
	for i := range many {
		many[i] = CanaryRecipientInput{Email: "u" + string(rune('a'+i)) + "@corp.test"}
	}
	if _, err := svc.SendCanaryTest(ctx, camp.ID, many, false); !errors.Is(err, ErrCanaryTooManyRecipients) {
		t.Fatalf("too many recipients err = %v, want ErrCanaryTooManyRecipients", err)
	}
}
