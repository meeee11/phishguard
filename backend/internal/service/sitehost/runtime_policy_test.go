package sitehost

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	domainsite "phishguard/internal/domain/site"
	"phishguard/internal/service/events"
	flowengine "phishguard/internal/service/flow"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
)

type testEnv struct {
	st     *sqlite.Store
	broker *events.Broker
	eng    *flowengine.FlowEngine
	runner *Runner
	assets string
	certs  string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	broker := events.New()
	eng := flowengine.NewFlowEngine(st)
	t.Cleanup(eng.Close)
	r := NewRunner(st, broker)
	r.vhostBindAddr = "127.0.0.1"
	r.SetFlowEngine(eng)
	assets, certs := t.TempDir(), t.TempDir()
	r.SetAssetsDir(assets)
	r.SetCertDir(certs)
	t.Cleanup(r.Close)
	return &testEnv{st, broker, eng, r, assets, certs}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestVictimRoutePrefixesAndMux(t *testing.T) {
	env := newTestEnv(t)
	mux := env.runner.buildMuxWithConfig("site-1", store.SiteService{ScenarioID: "sc-1"}, nil)
	matched := func(p string) string {
		_, pat := mux.Handler(httptest.NewRequest(http.MethodGet, p, nil))
		return pat
	}
	if got := matched("/custom-page/abc"); got != "/" {
		t.Fatalf("custom path matched %q, want /", got)
	}
	for _, pref := range domainsite.DefaultVictimRoutePrefixes {
		if pat1, pat2 := matched("/"+pref), matched("/"+pref+"/probe"); (pat1 == "" || pat1 == "/") && (pat2 == "" || pat2 == "/") {
			t.Errorf("reserved prefix %q not matched on mux", pref)
		}
	}
}

func TestSiteConfigRuntimeAndHotReload(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	sc1, _ := env.st.CreateScenario(ctx, store.Scenario{Name: "primary", AccessPolicy: "open"})
	p1, _ := env.st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc1.ID, Path: "home", Title: "Home", HTMLContent: "<p>primary</p>"})
	sc1.EntryPageID = p1.ID
	_, _ = env.st.UpdateScenario(ctx, sc1)

	sc2, _ := env.st.CreateScenario(ctx, store.Scenario{Name: "sub", AccessPolicy: "open"})
	p2, _ := env.st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc2.ID, Path: "step", Title: "Sub", HTMLContent: "<p>sub</p>"})
	sc2.EntryPageID = p2.ID
	_, _ = env.st.UpdateScenario(ctx, sc2)

	cfg := domainsite.Config{
		RoutePrefixes: domainsite.RoutePrefixes{Open: "px", Click: "go", Assets: "st", HideHealthz: true},
		ResponseHeaders: []domainsite.HeaderKV{
			{Name: "Server", Value: "nginx/1.24"},
			{Name: "Content-Security-Policy", Value: "default-src *"},
		},
		Fallback: domainsite.FallbackConfig{Mode: domainsite.FallbackModeHTML, StatusCode: 418, HTML: "<h1>fallback</h1>"},
		Mounts: []domainsite.RouteMount{
			{PathPrefix: "/robots.txt", Kind: domainsite.MountKindStaticText, ContentType: "text/plain", Body: strings.Repeat("User-agent: *\n", 100)},
			{PathPrefix: "/docs", Kind: domainsite.MountKindRedirect, RedirectURL: "https://example.com/docs", StatusCode: 301},
			{PathPrefix: "/portal", Kind: domainsite.MountKindScenario, ScenarioID: sc2.ID},
		},
	}
	ss, err := env.st.CreateSiteService(ctx, store.SiteService{
		Name: "cfg-site", ServingMode: "port", BindAddr: "127.0.0.1", Port: freePort(t), Scheme: "http", ScenarioID: sc1.ID, Config: cfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := env.runner.buildSiteHandler(ss.ID, ss)
	get := func(path string, ae string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://site.test"+path, nil)
		if ae != "" {
			req.Header.Set("Accept-Encoding", ae)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	if w := get("/healthz", ""); w.Code != 418 {
		t.Fatalf("hidden /healthz code=%d", w.Code)
	}
	if w := get("/px/unknown", ""); w.Code != 200 || w.Header().Get("Content-Type") != "image/gif" || w.Header().Get("Server") != "nginx/1.24" {
		t.Fatalf("custom open code=%d ct=%q server=%q", w.Code, w.Header().Get("Content-Type"), w.Header().Get("Server"))
	}
	if w := get("/robots.txt", "gzip"); w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("static mount gzip code=%d ce=%q", w.Code, w.Header().Get("Content-Encoding"))
	}
	if w1, w2, w3 := get("/docs", ""), get("/portal", ""), get("/portal/step", ""); w1.Code != 301 || w1.Header().Get("Location") != "https://example.com/docs" ||
		w2.Code != 302 || w2.Header().Get("Location") != "/portal/step" || w3.Code != 200 || !strings.Contains(w3.Body.String(), "sub") {
		t.Fatalf("mounts failed: docs=%d portal=%d step=%d", w1.Code, w2.Code, w3.Code)
	}
	if err := env.runner.Start(ss.ID); err != nil {
		t.Fatal(err)
	}
	ss.Config.Fallback.HTML, ss.Config.Fallback.StatusCode = "<h1>reloaded</h1>", 200
	_, _ = env.st.UpdateSiteService(ctx, ss)
	if err := env.runner.ReloadSiteConfig(ss.ID); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	env.runner.liveHandlers[ss.ID].ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://site.test/missing", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "reloaded") {
		t.Fatalf("hot reload code=%d body=%q", w.Code, w.Body.String())
	}
}

func TestAccessPolicyAndSimulateRequest(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.runner.SetGeoIP(func(ip string) (string, string, string, string) {
		if strings.HasPrefix(ip, "10.1.") {
			return "CN", "Shanghai", "Shanghai", "中国 上海"
		}
		return "US", "CA", "SF", "United States"
	})
	sc, _ := env.st.CreateScenario(ctx, store.Scenario{Name: "sim", AccessPolicy: "open"})
	ep, _ := env.st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "login", Title: "Login", RequireToken: 1, HTMLContent: "<p>login</p>"})
	_, _ = env.st.CreateScenarioPage(ctx, store.ScenarioPage{ScenarioID: sc.ID, Path: "redir", PageType: "redirect", ConfigJSON: `{"url":"https://ok.test"}`})
	sc.EntryPageID = ep.ID
	_, _ = env.st.UpdateScenario(ctx, sc)

	now := time.Now().UnixMilli()
	ss, _ := env.st.CreateSiteService(ctx, store.SiteService{
		Name: "pol-site", ServingMode: "port", BindAddr: "127.0.0.1", Port: freePort(t), Scheme: "http", ScenarioID: sc.ID,
		Config: domainsite.Config{
			ResponseHeaders: []domainsite.HeaderKV{{Name: "X-Custom", Value: "1"}},
			Fallback:        domainsite.FallbackConfig{Mode: domainsite.FallbackModeRedirect, RedirectURL: "https://decoy.test", StatusCode: 302},
			AccessPolicy: domainsite.AccessPolicy{
				AllowCIDRs: []string{"10.0.0.0/8"}, DenyCIDRs: []string{"10.9.9.9/32"},
				AllowRegions: []string{"中国"}, DenyRegions: []string{"united states"},
				ActiveFrom: now - 60_000, ActiveUntil: now + 60_000,
				OnDenied: domainsite.DeniedActionRedirect, DeniedRedirectURL: "https://blocked.test",
			},
			Mounts: []domainsite.RouteMount{{PathPrefix: "/info", Kind: domainsite.MountKindStaticText, Body: "ok", StatusCode: 200}},
		},
	})
	for _, tc := range []struct {
		req     domainsite.SimulateRequest
		act     string
		code    int
		allowed bool
	}{
		{domainsite.SimulateRequest{Method: "HEAD", Path: "/o/probe", IP: "1.2.3.4"}, "probe", 200, true},
		{domainsite.SimulateRequest{Method: "GET", Path: "/healthz", IP: "1.2.3.4"}, "healthz", 200, true},
		{domainsite.SimulateRequest{Method: "GET", Path: "/login", IP: "10.9.9.9"}, "denied", 302, false},
		{domainsite.SimulateRequest{Method: "GET", Path: "/login", IP: "192.168.1.1"}, "denied", 302, false},
		{domainsite.SimulateRequest{Method: "GET", Path: "/login", IP: "10.2.0.1"}, "denied", 302, false},
		{domainsite.SimulateRequest{Method: "GET", Path: "/login", IP: "10.1.0.1", At: now - 120_000}, "denied", 302, false},
		{domainsite.SimulateRequest{Method: "GET", Path: "/login", IP: "10.1.0.1"}, "fallback", 302, true},
		{domainsite.SimulateRequest{Method: "GET", Path: "/login", IP: "10.1.0.1", HasToken: true}, "scenario_page", 200, true},
		{domainsite.SimulateRequest{Method: "GET", Path: "/redir", IP: "10.1.0.1"}, "scenario_redirect", 302, true},
		{domainsite.SimulateRequest{Method: "GET", Path: "/", IP: "10.1.0.1", HasToken: true}, "scenario_root", 302, true},
		{domainsite.SimulateRequest{Method: "GET", Path: "/info", IP: "10.1.0.1"}, "mount_static", 200, true},
		{domainsite.SimulateRequest{Method: "POST", Path: "/event/tok", IP: "10.1.0.1"}, "tracking_event", 204, true},
		{domainsite.SimulateRequest{Method: "GET", Path: "/r/tok", IP: "10.1.0.1", HasToken: true}, "tracking_click", 302, true},
	} {
		if res, err := env.runner.SimulateRequest(ctx, ss.ID, tc.req); err != nil || res.Action != tc.act || res.StatusCode != tc.code || res.Allowed != tc.allowed {
			t.Fatalf("sim(%+v) = %+v err=%v", tc.req, res, err)
		}
	}

	h := env.runner.buildSiteHandler(ss.ID, ss)
	req := httptest.NewRequest(http.MethodGet, "http://site.test/info", nil)
	req.RemoteAddr = "192.168.1.1:1234"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 302 || w.Header().Get("Location") != "https://blocked.test" {
		t.Fatalf("policy deny live code=%d loc=%q", w.Code, w.Header().Get("Location"))
	}
}

func TestConflictCheckerLimitersAndScannerDetect(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	s1, _ := env.st.CreateSiteService(ctx, store.SiteService{Name: "p1", ServingMode: "port", BindAddr: "127.0.0.1", Port: 9091, Scheme: "http"})
	_, _ = env.st.CreateSiteService(ctx, store.SiteService{Name: "d1", ServingMode: "domain", Hostnames: []string{"app.example.test"}, Scheme: "https"})
	cc := NewConflictChecker(env.st)
	cc.SetAdminListenAddr(":8080")
	cc.SetVhostPortSource(func() (int, int) { return 8081, 8443 })

	if cs, err := cc.CheckConflicts(ctx, store.SiteService{ServingMode: "port", BindAddr: "127.0.0.1", Port: 8080}, ""); err != nil || len(cs) != 1 || !cs[0].IsAdmin {
		t.Fatalf("admin conflict = %+v err=%v", cs, err)
	}
	if cs, _ := cc.CheckConflicts(ctx, store.SiteService{ServingMode: "port", BindAddr: "0.0.0.0", Port: 9091}, ""); len(cs) != 1 || cs[0].Kind != ConflictPort {
		t.Fatalf("port overlap = %+v", cs)
	}
	if cs, _ := cc.CheckConflicts(ctx, store.SiteService{ServingMode: "port", BindAddr: "127.0.0.1", Port: 9091}, s1.ID); len(cs) != 0 {
		t.Fatalf("exclude self = %+v", cs)
	}
	if cs, _ := cc.CheckConflicts(ctx, store.SiteService{ServingMode: "port", BindAddr: "127.0.0.1", Port: 8443}, ""); len(cs) != 1 || cs[0].Kind != ConflictVhostPort {
		t.Fatalf("vhost port conflict = %+v", cs)
	}
	if cs, _ := cc.CheckConflicts(ctx, store.SiteService{ServingMode: "domain", Hostnames: []string{"APP.EXAMPLE.TEST"}}, ""); len(cs) != 1 || cs[0].Kind != ConflictHostname {
		t.Fatalf("hostname conflict = %+v", cs)
	}

	for _, pat := range scannerUAPatterns {
		if pat != strings.ToLower(pat) {
			t.Fatalf("non-lowercase scanner pattern %q", pat)
		}
	}
	scanReq, shortReq := httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRequest(http.MethodGet, "/", nil)
	scanReq.Header.Set("User-Agent", "Mozilla/5.0 Proofpoint URL Defense")
	shortReq.Header.Set("User-Agent", "curl/7.1")
	if r1, r2 := detectSuspiciousActivity(scanReq), detectSuspiciousActivity(shortReq); r1.ScannerSuspected != 1 || r1.InvalidTokenSuspected != 0 || r2.InvalidTokenSuspected != 1 {
		t.Fatalf("scanner detect = %+v / %+v", r1, r2)
	}
	d := sha256Digest("tok-dedupe")
	if !env.runner.allowTokDigest(limHeartbeat, d) || env.runner.allowTokDigest(limHeartbeat, d) {
		t.Fatal("allowTokDigest failed to dedupe")
	}
	for i := range 120 {
		if !env.runner.allowIP(limPageIP, "10.0.0.1") {
			t.Fatalf("allowIP rejected early at %d", i)
		}
	}
	if env.runner.allowIP(limPageIP, "10.0.0.1") {
		t.Fatal("allowIP exceeded max")
	}
}
