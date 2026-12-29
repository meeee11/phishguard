package sitehost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"phishguard/internal/doctime"
	domainsite "phishguard/internal/domain/site"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/secret"
	"phishguard/internal/service/events"
	"phishguard/internal/store"
)

func TestCanaryEndToEndFlowAndZeroProductionPollution(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// Scenario with template variable substitution + form submit transition.
	sc, err := env.st.CreateScenario(ctx, store.Scenario{Name: "Canary SSO", AccessPolicy: "open"})
	if err != nil {
		t.Fatal(err)
	}
	formPg, err := env.st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "login", Title: "Login", PageType: "form", RequireToken: 1,
		HTMLContent: `<h1>Hello {{.target.DisplayName}} ({{.target.Email}})</h1><form><input name="user"></form>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	donePg, err := env.st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "done", Title: "Done", PageType: "static", HTMLContent: "<p>verified</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	sc.EntryPageID = formPg.ID
	if _, err := env.st.UpdateScenario(ctx, sc); err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: sc.ID, FromPageID: formPg.ID, TriggerType: "form_submit", ActionType: "navigate", ActionConfig: `{"path":"done"}`,
	}); err != nil {
		t.Fatal(err)
	}
	_ = donePg

	ss, err := env.st.CreateSiteService(ctx, store.SiteService{
		Name: "canary-site", ServingMode: "port", BindAddr: "127.0.0.1", Port: freePort(t), Scheme: "http", ScenarioID: sc.ID,
		Config: domainsite.Config{
			CallbackCapture: domainsite.CallbackCaptureConfig{
				Enabled: true,
				Rules: []domainsite.CallbackCaptureRule{
					{Path: "/cb/sso", Methods: []string{http.MethodGet}, TokenParam: "t", ResponseStatus: http.StatusOK, ResponseBody: `{"captured":"canary-ok"}`},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	camp, err := env.st.CreateCampaign(ctx, store.Campaign{Name: "Canary Isolation Drill", SiteServiceID: ss.ID})
	if err != nil {
		t.Fatal(err)
	}
	// Add 1 real production target to ensure production stats stay strictly untouched.
	if _, err := env.st.AddTargets(ctx, camp.ID, []string{"victim@corp.test"}); err != nil {
		t.Fatal(err)
	}

	spy := &spyNotifier{}
	env.runner.SetNotifier(spy)
	var canaryPublishes int
	env.eng.SetCanaryEventNotifier(func(_ context.Context, cid string) {
		if cid == camp.ID {
			canaryPublishes++
		}
	})
	subCh, unsub := env.broker.SubscribeLive(events.CampaignTopic(camp.ID))
	defer unsub()

	// Create Canary target & real Canary tokens.
	ct, err := env.st.CreateCanaryTarget(ctx, store.CanaryTarget{
		CampaignID: camp.ID, Email: "qa-pilot@corp.test", DisplayName: "QA Pilot", SendStatus: "sent",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !domaintracking.IsCanaryTargetID(ct.ID) {
		t.Fatalf("expected canary_ prefix on id=%q", ct.ID)
	}
	mintCanary := func(typ string) string {
		raw, _ := secret.Token(128)
		if _, err := env.st.CreateCanaryToken(ctx, store.CanaryToken{
			CampaignID: camp.ID, CanaryTargetID: ct.ID, TokenHash: secret.SHA256Hex(raw),
			TokenType: typ, ExpiresAt: doctime.New(time.Now().Add(time.Hour)),
		}); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	openRaw, clickRaw := mintCanary("open"), mintCanary("click")

	h := env.runner.buildSiteHandler(ss.ID, ss)
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://site.test"+path, strings.NewReader(body))
		r.Header.Set("User-Agent", "Mozilla/5.0 Chrome/126.0")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// 1. Email open pixel.
	if w := doReq(http.MethodGet, "/o/"+openRaw, ""); w.Code != http.StatusOK {
		t.Fatalf("canary open pixel status = %d", w.Code)
	}

	// 2. Tracked link click -> redirects to entry page with minted canary page token.
	wClick := doReq(http.MethodGet, "/r/"+clickRaw, "")
	if wClick.Code != http.StatusFound {
		t.Fatalf("canary click status = %d, want 302", wClick.Code)
	}
	loc, err := url.Parse(wClick.Header().Get("Location"))
	if err != nil || loc.Path != "/login" || loc.Query().Get("t") == "" {
		t.Fatalf("unexpected canary click redirect: %q", wClick.Header().Get("Location"))
	}
	pageRaw := loc.Query().Get("t")

	// 3. Landing page GET renders Canary target identity.
	wPage := doReq(http.MethodGet, "/login?t="+pageRaw, "")
	if wPage.Code != http.StatusOK {
		t.Fatalf("canary landing status = %d", wPage.Code)
	}
	if !strings.Contains(wPage.Body.String(), "Hello QA Pilot (qa-pilot@corp.test)") {
		t.Fatalf("canary landing page did not render canary target attrs: %s", wPage.Body.String())
	}

	// 4. Form submit transitions to /done through real FlowEngine.
	wSub := doReq(http.MethodPost, "/flow/"+pageRaw+"/submit", `{"page_id":"`+formPg.ID+`","fields":{"user":"qa-pilot"}}`)
	if wSub.Code != http.StatusOK || !strings.Contains(wSub.Body.String(), `"/done"`) {
		t.Fatalf("canary submit code=%d body=%s", wSub.Code, wSub.Body.String())
	}

	// 5. Callback capture responds normally while recording only into Canary telemetry.
	wCB := doReq(http.MethodGet, "/cb/sso?t="+pageRaw+"&code=demo123", "")
	if wCB.Code != http.StatusOK || !strings.Contains(wCB.Body.String(), "canary-ok") {
		t.Fatalf("canary callback code=%d body=%s", wCB.Code, wCB.Body.String())
	}

	if aw := env.runner.writerPtr.Load(); aw != nil {
		aw.flush()
	}

	// Verify Canary milestones & events were all recorded!
	updatedCT, err := env.st.GetCanaryTarget(ctx, camp.ID, ct.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !updatedCT.OpenedAt.Valid() || !updatedCT.ClickedAt.Valid() || !updatedCT.VisitedAt.Valid() || !updatedCT.SubmittedAt.Valid() || !updatedCT.CallbackAt.Valid() {
		t.Fatalf("expected all canary milestones populated, got %+v", updatedCT)
	}
	if canaryPublishes == 0 {
		t.Fatal("expected FlowEngine canaryEventNotifier to fire on form submit")
	}
	canaryEvs, err := env.st.ListCanaryEvents(ctx, camp.ID, 50)
	if err != nil || len(canaryEvs) < 5 {
		t.Fatalf("expected >=5 canary events, got len=%d err=%v", len(canaryEvs), err)
	}

	// Verify SSE emitted campaign.canary (and NOT campaign.activity).
	gotCanarySSE := false
	for {
		select {
		case ev := <-subCh:
			if ev.Type == events.TypeCampaignCanary {
				gotCanarySSE = true
			}
			if ev.Type == events.TypeCampaignActivity {
				t.Fatalf("canary traffic leaked production SSE event %s", ev.Type)
			}
		default:
			goto doneSSE
		}
	}
doneSSE:
	if !gotCanarySSE {
		t.Fatal("expected campaign.canary SSE event")
	}

	// Verify ZERO production pollution across all production tables & alerts!
	prodEvents, totalProdEvents, err := env.st.ListCampaignEvents(ctx, camp.ID, 1, 50)
	if err != nil || totalProdEvents != 0 || len(prodEvents) != 0 {
		t.Fatalf("canary leaked into campaign_events: count=%d events=%+v", totalProdEvents, prodEvents)
	}
	funnel, err := env.st.GetCampaignFunnel(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if funnel.Opened != 0 || funnel.Clicked != 0 || funnel.Submitted != 0 || funnel.Sent != 0 || funnel.TargetTotal != 1 {
		t.Fatalf("canary polluted production funnel: %+v", funnel)
	}
	if _, visitTotal, err := env.st.ListVisitLogs(ctx, ss.ID, store.VisitLogFilter{}, 1, 50); err != nil || visitTotal != 0 {
		t.Fatalf("canary polluted site_visit_logs: total=%d err=%v", visitTotal, err)
	}
	if _, cbTotal, err := env.st.ListSiteCallbackCaptures(ctx, ss.ID, "", "", 1, 50); err != nil || cbTotal != 0 {
		t.Fatalf("canary polluted site_callback_captures: total=%d err=%v", cbTotal, err)
	}
	if alerts := spy.snapshot(); len(alerts) != 0 {
		t.Fatalf("canary triggered production alerts: %+v", alerts)
	}

	// ClearCanaryData + cache invalidation must revoke active Canary tokens & flow sessions immediately.
	cleared, sessionHashes, err := env.st.ClearCanaryData(ctx, camp.ID)
	if err != nil || cleared != 1 || len(sessionHashes) != 1 {
		t.Fatalf("ClearCanaryData = (%d, %v, %v), want (1, 1 hash, nil)", cleared, sessionHashes, err)
	}
	env.runner.InvalidateCanaryTokens(camp.ID)
	env.eng.InvalidateCanarySessions(sessionHashes)

	if wAfter := doReq(http.MethodGet, "/r/"+clickRaw, ""); wAfter.Code != http.StatusNotFound {
		t.Fatalf("revoked canary click token still succeeded: status=%d", wAfter.Code)
	}
	if wSubAfter := doReq(http.MethodPost, "/flow/"+pageRaw+"/submit", `{"page_id":"`+formPg.ID+`","fields":{"user":"x"}}`); wSubAfter.Code != http.StatusNotFound {
		t.Fatalf("revoked canary page token still accepted submit: status=%d", wSubAfter.Code)
	}
}
