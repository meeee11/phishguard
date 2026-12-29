package sitehost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"phishguard/internal/doctime"
	"phishguard/internal/guard"
	"phishguard/internal/secret"
	"phishguard/internal/service/events"
	notification "phishguard/internal/service/notification"
	"phishguard/internal/store"
)

type spyNotifier struct {
	mu    sync.Mutex
	items []notification.Input
}

func (s *spyNotifier) Notify(_ context.Context, in notification.Input) {
	s.mu.Lock()
	s.items = append(s.items, in)
	s.mu.Unlock()
}

func (s *spyNotifier) snapshot() []notification.Input {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]notification.Input(nil), s.items...)
}

func setupTrackingFixture(t *testing.T, env *testEnv) (store.SiteService, store.Campaign, store.CampaignTarget, store.Scenario, store.ScenarioPage, store.ScenarioPage) {
	t.Helper()
	ctx := context.Background()
	sc, _ := env.st.CreateScenario(ctx, store.Scenario{Name: "phish", AccessPolicy: "open"})
	formPg, _ := env.st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "login", Title: "Login", PageType: "form", RequireToken: 1,
		HTMLContent: `<form><input name="user"></form>`,
	})
	donePg, _ := env.st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "done", Title: "Done", PageType: "static", HTMLContent: "<p>thanks</p>",
	})
	sc.EntryPageID = formPg.ID
	_, _ = env.st.UpdateScenario(ctx, sc)
	_, _ = env.st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: sc.ID, FromPageID: formPg.ID, TriggerType: "form_submit", ActionType: "navigate", ActionConfig: `{"path":"done"}`,
	})
	_, _ = env.st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: sc.ID, FromPageID: formPg.ID, TriggerType: "button_click", ActionType: "navigate", ActionConfig: `{"path":"done"}`,
	})
	ss, _ := env.st.CreateSiteService(ctx, store.SiteService{
		Name: "track-site", ServingMode: "port", BindAddr: "127.0.0.1", Port: freePort(t), Scheme: "http", ScenarioID: sc.ID,
	})
	camp, _ := env.st.CreateCampaign(ctx, store.Campaign{Name: "Q1 Drill", SiteServiceID: ss.ID})
	_, _ = env.st.AddTargets(ctx, camp.ID, []string{"alice@corp.test"})
	targets, _, _ := env.st.ListTargets(ctx, camp.ID, 0, 0)
	return ss, camp, targets[0], sc, formPg, donePg
}

func mintToken(t *testing.T, st store.Store, campID, targetID, typ string) (string, store.TrackingToken) {
	t.Helper()
	raw, _ := secret.Token(128)
	tok, err := st.CreateTrackingToken(context.Background(), store.TrackingToken{
		CampaignID: campID, TargetID: targetID, TokenHash: secret.SHA256Hex(raw), TokenType: typ,
		ExpiresAt: doctime.New(time.Now().Add(time.Hour)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw, tok
}

func TestTrackingPixelClickQRAndEvents(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	ss, camp, target, _, _, _ := setupTrackingFixture(t, env)
	spy := &spyNotifier{}
	env.runner.SetNotifier(spy)
	h := env.runner.buildSiteHandler(ss.ID, ss)

	openRaw, openTok := mintToken(t, env.st, camp.ID, target.ID, "open")
	clickRaw, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	qrRaw, _ := mintToken(t, env.st, camp.ID, target.ID, "qr")

	doReq := func(method, path, ua, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://site.test"+path, strings.NewReader(body))
		if ua != "" {
			r.Header.Set("User-Agent", ua)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const humanUA = "Mozilla/5.0 Chrome/124.0"
	if w := doReq(http.MethodHead, "/o/"+openRaw, "", ""); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatalf("HEAD pixel code=%d len=%d", w.Code, w.Body.Len())
	}
	doReq(http.MethodGet, "/o/"+openRaw, "Mozilla/5.0 Mimecast Link Protect", "")
	if tokAfter, _ := env.st.GetTrackingTokenByHash(ctx, openTok.TokenHash); tokAfter.FirstSeenAt.Valid() {
		t.Fatal("scanner prefetch consumed first_seen_at")
	}
	doReq(http.MethodGet, "/o/"+openRaw, humanUA, "")
	env.runner.writerPtr.Load().flush()
	if tokAfter, _ := env.st.GetTrackingTokenByHash(ctx, openTok.TokenHash); !tokAfter.FirstSeenAt.Valid() {
		t.Fatal("human GET did not mark first_seen_at")
	}
	w1, w2 := doReq(http.MethodGet, "/r/"+clickRaw, humanUA, ""), doReq(http.MethodGet, "/r/"+clickRaw, humanUA, "")
	if w1.Code != 302 || w1.Header().Get("Location") != w2.Header().Get("Location") || !strings.HasPrefix(w1.Header().Get("Location"), "/login?t=") {
		t.Fatalf("click redirect reuse failed: loc1=%q loc2=%q", w1.Header().Get("Location"), w2.Header().Get("Location"))
	}
	pageRaw := strings.TrimPrefix(w1.Header().Get("Location"), "/login?t=")
	if wq := doReq(http.MethodGet, "/qr/"+qrRaw, humanUA, ""); wq.Code != 302 || !strings.Contains(wq.Header().Get("Location"), "?t=") {
		t.Fatalf("qr redirect code=%d loc=%q", wq.Code, wq.Header().Get("Location"))
	}
	if wBad := doReq(http.MethodGet, "/r/nonexistent", "", ""); wBad.Code != 404 {
		t.Fatalf("bad click code=%d, want 404", wBad.Code)
	}
	for _, body := range []string{
		`{"event_type":"form_submitted"}`,
		`{"event_type":"page_heartbeat","duration_ms":500}`,
		`{"event_type":"page_heartbeat","duration_ms":600}`,
		`{"event_type":"file_downloaded","metadata_json":"{\"href\":\"/a.pdf\",\"label\":\"Report\"}"}`,
	} {
		if w := doReq(http.MethodPost, "/event/"+pageRaw, humanUA, body); w.Code != 204 {
			t.Fatalf("event %s code=%d", body, w.Code)
		}
	}
	env.runner.writerPtr.Load().flush()
	evs, _, _ := env.st.ListCampaignEvents(ctx, camp.ID, 0, 0)
	counts := map[string]int{}
	for _, e := range evs {
		counts[e.EventType]++
	}
	if counts["form_submitted"] != 0 || counts["page_heartbeat"] != 0 || counts["file_downloaded"] != 1 {
		t.Fatalf("unexpected event counts (page_heartbeat should fold onto campaign_targets): %+v", counts)
	}
	if len(spy.snapshot()) != 1 || spy.snapshot()[0].Type != notification.TypeFileDownloaded {
		t.Fatalf("expected file_downloaded notification, got %+v", spy.snapshot())
	}
}

func TestAssetsFaviconAndFlowGuards(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	ss, camp, target, _, formPg, donePg := setupTrackingFixture(t, env)
	spy := &spyNotifier{}
	env.runner.SetNotifier(spy)
	env.runner.SetTunnelActiveProbe(func(siteID string) bool { return siteID == ss.ID })

	// Create hosted asset & favicon on disk + DB.
	body := []byte(strings.Repeat("hello-asset-data-", 100))
	sumHex := secret.SHA256Hex(string(body))
	if err := os.WriteFile(filepath.Join(env.assets, "doc.txt"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := env.st.UpsertSiteAsset(ctx, store.SiteAsset{
		SiteID: ss.ID, Name: "doc.txt", StorageName: "doc.txt", ContentType: "text/plain", SizeBytes: int64(len(body)), SHA256: sumHex,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = env.st.SetSiteFavicon(ctx, ss.ID, "doc.txt")
	pageRaw, _ := mintToken(t, env.st, camp.ID, target.ID, "page")
	h := env.runner.buildSiteHandler(ss.ID, ss)

	// Asset download tracking + ETag 304 + gzip + sandbox CSP + q=0 rejection.
	req := httptest.NewRequest(http.MethodGet, "http://site.test/assets/doc.txt?dl=1&t="+pageRaw, nil)
	req.RemoteAddr = "127.0.0.1:4321"
	req.Header.Set("CF-Connecting-IP", "203.0.113.7")
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("User-Agent", "Mozilla/5.0 Chrome/124.0")
	wa := httptest.NewRecorder()
	h.ServeHTTP(wa, req)
	if wa.Code != 200 || wa.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(wa.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("asset resp code=%d ce=%q csp=%q", wa.Code, wa.Header().Get("Content-Encoding"), wa.Header().Get("Content-Security-Policy"))
	}
	req304 := httptest.NewRequest(http.MethodGet, "http://site.test/favicon.ico", nil)
	req304.Header.Set("If-None-Match", wa.Header().Get("ETag"))
	reqQ0 := httptest.NewRequest(http.MethodGet, "http://site.test/assets/doc.txt", nil)
	reqQ0.Header.Set("Accept-Encoding", "gzip;q=0")
	w304, wq0 := httptest.NewRecorder(), httptest.NewRecorder()
	h.ServeHTTP(w304, req304)
	h.ServeHTTP(wq0, reqQ0)
	if w304.Code != 304 || wq0.Header().Get("Content-Encoding") != "" {
		t.Fatalf("favicon 304=%d gzip;q=0 ce=%q", w304.Code, wq0.Header().Get("Content-Encoding"))
	}

	// Render entry page to create session, then test flow submit, trigger, guard abuse, SSE & revoke.
	pageReq := httptest.NewRequest(http.MethodGet, "http://site.test/login?t="+pageRaw, nil)
	pageReq.Header.Set("User-Agent", "Mozilla/5.0 Chrome/124.0")
	h.ServeHTTP(httptest.NewRecorder(), pageReq)

	// Undeclared button trigger rejected.
	wt := httptest.NewRecorder()
	h.ServeHTTP(wt, httptest.NewRequest(http.MethodGet, "http://site.test/flow/"+pageRaw+"/trigger?type=button_click&path=evil", nil))
	var trigResp map[string]any
	_ = json.Unmarshal(wt.Body.Bytes(), &trigResp)
	if wt.Code != 200 || trigResp["action"] != "feedback" {
		t.Fatalf("undeclared trigger = %d %+v", wt.Code, trigResp)
	}

	submit := func(body string) *httptest.ResponseRecorder {
		env.runner.tokThrottles[limFlowTok].Store(nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "http://site.test/flow/"+pageRaw+"/submit", strings.NewReader(body)))
		return w
	}
	if ws := submit(`{"page_id":"` + donePg.ID + `","fields":{"user":"a"}}`); ws.Code != 200 || !strings.Contains(ws.Body.String(), `"feedback"`) {
		t.Fatalf("stale page submit = %d %s", ws.Code, ws.Body.String())
	}
	subCamp, unCamp := env.broker.SubscribeLive(events.CampaignTopic(camp.ID))
	subDash, unDash := env.broker.SubscribeLive(events.TopicDashboard)
	subSite, unSite := env.broker.SubscribeLive(events.SiteTopic(ss.ID))
	defer unCamp()
	defer unDash()
	defer unSite()

	if wOK := submit(`{"page_id":"` + formPg.ID + `","fields":{"user":"alice","agree":"on"}}`); wOK.Code != 200 || !strings.Contains(wOK.Body.String(), "/done") {
		t.Fatalf("valid submit = %d %s", wOK.Code, wOK.Body.String())
	}
	env.runner.PublishCampaignActivity(ctx, camp.ID)
	for _, ch := range []<-chan events.Event{subCamp, subDash, subSite} {
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatal("missing SSE campaign activity event")
		}
	}
	g := guard.New()
	cfg := guard.DefaultConfig()
	cfg.FormSubmit.Target = guard.Rule{Enabled: true, Max: 3, WindowSec: 600, BlockSec: 60}
	_ = g.UpdateConfig(cfg)
	env.runner.SetGuard(g)
	for range 4 {
		submit(`{"page_id":"` + donePg.ID + `","fields":{"k":"v"}}`)
	}
	_, _ = env.st.RevokeTargetLinks(ctx, camp.ID, []string{target.ID})
	env.runner.InvalidateTargetTokens(camp.ID, []string{target.ID})
	if wRev := submit(`{"page_id":"` + formPg.ID + `","fields":{}}`); wRev.Code != 404 {
		t.Fatalf("revoked token submit got %d, want 404", wRev.Code)
	}
	env.runner.writerPtr.Load().flush()
	if logs, _, _ := env.st.ListVisitLogs(ctx, ss.ID, store.VisitLogFilter{}, 0, 0); !slices.ContainsFunc(logs, func(l store.SiteVisitLog) bool { return l.Path == "/assets/doc.txt" && l.IP == "203.0.113.7" }) {
		t.Fatalf("expected trusted CF IP in visit logs, got %+v", logs)
	}
	// Empty-fields NotifyFormSubmitted releases slot so populated submit still notifies.
	env.runner.NotifyFormSubmitted(ctx, camp.ID, "t2", map[string]string{})
	env.runner.NotifyFormSubmitted(ctx, camp.ID, "t2", map[string]string{"agree": "1", "user": "bob"})
	env.runner.NotifyFormSubmitted(ctx, camp.ID, "t2", map[string]string{"user": "bob2"})
	credNotifs := 0
	for _, n := range spy.snapshot() {
		if n.Type == notification.TypeCredentialSubmitted && strings.Contains(n.Body, "已勾选") {
			credNotifs++
		}
	}
	if credNotifs != 1 {
		t.Fatalf("expected 1 credential notification with agree label, got %d", credNotifs)
	}
}

func TestScenarioSpecialPagesProxyAndPreview(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	sc, _ := env.st.CreateScenario(ctx, store.Scenario{Name: "special", AccessPolicy: "open"})
	_, _ = env.st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "badredir", PageType: "redirect", ConfigJSON: `{"url":"javascript:alert(1)"}`})
	_, _ = env.st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "ext", Title: "Ext", PageType: "external", ConfigJSON: `{"url":"https://ext.test/embed"}`})
	_, _ = env.st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "ssrf", Title: "Proxy", PageType: "proxy", ConfigJSON: `{"target_url":"http://127.0.0.1:80"}`})
	privPg, _ := env.st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "secret", Title: "Secret", RequireToken: 1, HTMLContent: "<p>secret</p>"})
	sc.EntryPageID = privPg.ID
	_, _ = env.st.UpdateScenario(ctx, sc)
	ss, _ := env.st.CreateSiteService(ctx, store.SiteService{Name: "sp", ServingMode: "port", BindAddr: "127.0.0.1", Port: freePort(t), Scheme: "http", ScenarioID: sc.ID})
	if err := env.runner.Start(ss.ID); err != nil {
		t.Fatal(err)
	}
	h := env.runner.buildSiteHandler(ss.ID, ss)

	w1, w2, w3 := httptest.NewRecorder(), httptest.NewRecorder(), httptest.NewRecorder()
	h.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "http://site.test/badredir", nil))
	h.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "http://site.test/ext", nil))
	h.ServeHTTP(w3, httptest.NewRequest(http.MethodPost, "http://site.test/ssrf", nil))
	if w1.Code != 400 || w2.Code != 200 || !strings.Contains(w2.Body.String(), `<iframe src="https://ext.test/embed"`) || w3.Code != 502 {
		t.Fatalf("special pages: badredir=%d ext=%d ssrf=%d", w1.Code, w2.Code, w3.Code)
	}
	if got := sanitizeSetCookie("sid=1; Domain=up.test; Secure; SameSite=None; HttpOnly", false); strings.Contains(got, "Domain") || strings.Contains(got, "Secure") || strings.Contains(got, "SameSite") || !strings.Contains(got, "HttpOnly") {
		t.Fatalf("http cookie sanitize = %q", got)
	}
	if got := sanitizeSetCookie("sid=1; Domain=up.test; Secure; SameSite=None", true); strings.Contains(got, "Domain") || !strings.Contains(got, "Secure") || !strings.Contains(got, "SameSite=None") {
		t.Fatalf("https cookie sanitize = %q", got)
	}
	previewURL, _, err := env.runner.PreviewLink(ss.ID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(previewURL)
	wp := httptest.NewRecorder()
	h.ServeHTTP(wp, httptest.NewRequest(http.MethodGet, "http://site.test/secret?"+u.RawQuery, nil))
	if wp.Code != 200 || !strings.Contains(wp.Body.String(), "secret") {
		t.Fatalf("preview access code=%d body=%q", wp.Code, wp.Body.String())
	}
}
