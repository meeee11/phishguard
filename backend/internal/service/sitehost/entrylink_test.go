package sitehost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domainsite "phishguard/internal/domain/site"
	flowengine "phishguard/internal/service/flow"
	"phishguard/internal/store"
)

func entryLinkFixture(t *testing.T, env *testEnv, ss store.SiteService, el domainsite.EntryLinkConfig) (store.SiteService, http.Handler) {
	t.Helper()
	el.Normalize()
	ss.Config.EntryLink = el
	updated, err := env.st.UpdateSiteService(context.Background(), ss)
	if err != nil {
		t.Fatalf("update site entry_link: %v", err)
	}
	return updated, env.runner.buildSiteHandler(updated.ID, updated)
}

func TestEntryLinkNaturalFormatsURLMode(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	ss, camp, target, _, _, _ := setupTrackingFixture(t, env)
	formats := map[string]string{
		"default": "{entry}?state={token}",
		"path":    "/sso/{token}",
	}
	_, h := entryLinkFixture(t, env, ss, domainsite.EntryLinkConfig{
		Enabled: true, SessionMode: domainsite.EntryLinkSessionURL, URLParam: "state", Formats: formats,
	})
	const humanUA = "Mozilla/5.0 Chrome/124.0"
	do := func(method, target string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://site.test"+target, nil)
		req.Header.Set("User-Agent", humanUA)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	counts := func() map[string]int {
		evs, _, err := env.st.ListCampaignEvents(ctx, camp.ID, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]int{}
		for _, e := range evs {
			m[e.EventType]++
		}
		return m
	}

	clickRaw, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	w := do(http.MethodGet, "/login?state="+clickRaw, nil)
	if w.Code != http.StatusFound {
		t.Fatalf("URL-mode query entry code=%d body=%s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	if !strings.HasPrefix(loc, "/login?state=") {
		t.Fatalf("URL-mode query redirect = %q, want /login?state=<pageToken>", loc)
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatalf("URL mode must not set cookies, got %v", w.Result().Cookies())
	}
	pageRaw := strings.TrimPrefix(loc, "/login?state=")
	wp := do(http.MethodGet, loc, nil)
	if wp.Code != http.StatusOK {
		t.Fatalf("page with URL-mode param code=%d", wp.Code)
	}
	body := wp.Body.String()
	if strings.Contains(body, "window.__pgt") || strings.Contains(body, pageRaw) {
		t.Fatalf("page HTML must never inline session tokens or window.__pgt")
	}
	if !strings.Contains(body, `"tp":"state"`) || !strings.Contains(body, `"st":true`) || strings.Contains(body, `"ck":true`) {
		t.Fatalf("page runtime config not built for URL mode with custom param")
	}
	rtFile, _, _, _ := flowengine.ExternalRuntimeAsset()
	if !strings.Contains(body, "/assets/"+rtFile) {
		t.Fatalf("page HTML missing external runtime script %s", rtFile)
	}
	wrt := do(http.MethodGet, "/assets/"+rtFile, nil)
	if wrt.Code != http.StatusOK || !strings.Contains(wrt.Body.String(), "u.searchParams.set(tokenParam, urlToken)") {
		t.Fatalf("external runtime JS does not propagate the configured URL parameter (code=%d)", wrt.Code)
	}
	env.runner.writerPtr.Load().flush()
	c := counts()
	if c["link_clicked"] != 1 || c["page_visited"] != 1 {
		t.Fatalf("URL-mode event counts = %+v", c)
	}
	// A second click reuses the same page token and does not write another link_clicked.
	w2 := do(http.MethodGet, "/login?state="+clickRaw, nil)
	if w2.Code != http.StatusFound || w2.Header().Get("Location") != loc {
		t.Fatalf("repeat click did not reuse page token: %d %q", w2.Code, w2.Header().Get("Location"))
	}
	env.runner.writerPtr.Load().flush()
	if c2 := counts(); c2["link_clicked"] != 1 {
		t.Fatalf("repeat click duplicated link_clicked: %+v", c2)
	}
	// Path-style format without {entry}: /sso/{token} -> redirect to the clean entry with the URL param.
	clickPath, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	w3 := do(http.MethodGet, "/sso/"+clickPath, nil)
	if w3.Code != http.StatusFound || !strings.HasPrefix(w3.Header().Get("Location"), "/login?state=") {
		t.Fatalf("URL-mode path entry code=%d loc=%q", w3.Code, w3.Header().Get("Location"))
	}
	if len(w3.Result().Cookies()) != 0 {
		t.Fatal("URL mode path entry set a cookie")
	}
}

func TestEntryLinkNaturalFormatsCookieMode(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	ss, camp, target, _, _, _ := setupTrackingFixture(t, env)
	formats := map[string]string{
		"default": "{entry}?state={token}",
		"path":    "/sso/{token}",
	}
	ss, h := entryLinkFixture(t, env, ss, domainsite.EntryLinkConfig{
		Enabled: true, SessionMode: domainsite.EntryLinkSessionCookie, URLParam: "state", Formats: formats,
	})
	const humanUA = "Mozilla/5.0 Chrome/124.0"
	do := func(method, target string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://site.test"+target, nil)
		req.Header.Set("User-Agent", humanUA)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	sessionCookie := func(w *httptest.ResponseRecorder) *http.Cookie {
		for _, c := range w.Result().Cookies() {
			if c.Name == pageSessionCookieName {
				return c
			}
		}
		return nil
	}

	clickRaw, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	w := do(http.MethodGet, "/login?state="+clickRaw, nil)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/login" {
		t.Fatalf("cookie-mode query entry code=%d loc=%q", w.Code, w.Header().Get("Location"))
	}
	ck := sessionCookie(w)
	if ck == nil || ck.Value == "" || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" {
		t.Fatalf("cookie-mode did not issue a safe session cookie: %+v", ck)
	}
	if strings.Contains(w.Header().Get("Location"), "state=") {
		t.Fatalf("cookie-mode redirect leaked token: %q", w.Header().Get("Location"))
	}
	wp := do(http.MethodGet, "/login", ck)
	if wp.Code != http.StatusOK {
		t.Fatalf("cookie-mode page code=%d", wp.Code)
	}
	body := wp.Body.String()
	if strings.Contains(body, "window.__pgt") || strings.Contains(body, ck.Value) {
		t.Fatalf("cookie-mode HTML must not leak the HttpOnly session token or window.__pgt")
	}
	if !strings.Contains(body, `"ck":true`) || !strings.Contains(body, `"st":true`) {
		t.Fatalf("cookie-mode runtime config missing ck/st flags")
	}
	env.runner.writerPtr.Load().flush()
	evs, _, _ := env.st.ListCampaignEvents(ctx, camp.ID, 0, 0)
	cnt := map[string]int{}
	for _, e := range evs {
		cnt[e.EventType]++
	}
	if cnt["link_clicked"] != 1 || cnt["page_visited"] != 1 {
		t.Fatalf("cookie-mode event counts = %+v", cnt)
	}
	// Path-style URL issues the same clean redirect + cookie.
	clickPath, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	w3 := do(http.MethodGet, "/sso/"+clickPath, nil)
	if w3.Code != http.StatusFound || w3.Header().Get("Location") != "/login" {
		t.Fatalf("cookie-mode path entry code=%d loc=%q", w3.Code, w3.Header().Get("Location"))
	}
	if c3 := sessionCookie(w3); c3 == nil || c3.Value == "" {
		t.Fatalf("cookie-mode path entry did not issue a cookie")
	}
	// Legacy /r link also adopts cookie transport when the site is in cookie mode.
	clickLegacy, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	wl := do(http.MethodGet, "/r/"+clickLegacy, nil)
	if wl.Code != http.StatusFound || wl.Header().Get("Location") != "/login" {
		t.Fatalf("legacy /r in cookie mode code=%d loc=%q", wl.Code, wl.Header().Get("Location"))
	}
	if sessionCookie(wl) == nil {
		t.Fatalf("legacy /r in cookie mode did not set the session cookie")
	}

	// Turning entry_link off disables arbitrary path/query token sniffing (no unnecessary DB lookups on 404s).
	ss, h = entryLinkFixture(t, env, ss, domainsite.EntryLinkConfig{})
	clickOld, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	if wold := do(http.MethodGet, "/login?state="+clickOld, nil); wold.Code == http.StatusFound {
		t.Fatalf("disabled entry_link unexpectedly intercepted query link: loc=%q", wold.Header().Get("Location"))
	}
	clickOldPath, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	if woldPath := do(http.MethodGet, "/sso/"+clickOldPath, nil); woldPath.Code == http.StatusFound {
		t.Fatalf("disabled entry_link unexpectedly intercepted path link: loc=%q", woldPath.Header().Get("Location"))
	}
}

func TestEntryLinkCookieRejectsInvalidAndHandlesHead(t *testing.T) {
	env := newTestEnv(t)
	ss, camp, target, _, _, _ := setupTrackingFixture(t, env)
	_, h := entryLinkFixture(t, env, ss, domainsite.EntryLinkConfig{
		Enabled: true, SessionMode: domainsite.EntryLinkSessionCookie, URLParam: "state",
		Formats: map[string]string{"default": "{entry}?state={token}"},
	})
	do := func(method, target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://site.test"+target, nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 Chrome/124.0")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	// An ordinary non-token query value is not intercepted.
	if w := do(http.MethodGet, "/login?state=ordinary-value"); w.Code == http.StatusFound {
		t.Fatalf("non-token query value was intercepted: loc=%q", w.Header().Get("Location"))
	}
	// A wrong-shaped token-like value does not create a session.
	if w := do(http.MethodGet, "/login?state=AAAAAAAAAAAAAAAAAAAA"); w.Code == http.StatusFound {
		t.Fatalf("unknown token was intercepted: loc=%q", w.Header().Get("Location"))
	}
	// HEAD performs the redirect but writes no link_clicked and issues no event.
	clickRaw, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	w := do(http.MethodHead, "/login?state="+clickRaw)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/login" {
		t.Fatalf("HEAD natural entry code=%d loc=%q", w.Code, w.Header().Get("Location"))
	}
	if w.Result().Cookies() != nil && len(w.Result().Cookies()) > 0 {
		t.Fatal("HEAD natural entry must not issue a session cookie")
	}
	env.runner.writerPtr.Load().flush()
	evs, _, _ := env.st.ListCampaignEvents(context.Background(), camp.ID, 0, 0)
	for _, e := range evs {
		if e.EventType == "link_clicked" {
			t.Fatalf("HEAD natural entry wrote link_clicked")
		}
	}
	// malformed URL escaping should not crash the sniffing path
	if w := do(http.MethodGet, "/login?state=%zz"); w.Code == 0 {
		t.Fatal("malformed query produced no response")
	}
}

func TestEntryLinkRegressions(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	ss, camp, target, _, _, _ := setupTrackingFixture(t, env)

	// 1. Format using ?t={token} must be recognized by tryEntryLink (not bypassed by legacy ?t= guard).
	ss, h := entryLinkFixture(t, env, ss, domainsite.EntryLinkConfig{
		Enabled: true, SessionMode: domainsite.EntryLinkSessionCookie, URLParam: "state",
		Formats: map[string]string{"default": "{entry}?t={token}", "path": "/sso/{token}"},
	})
	const humanUA = "Mozilla/5.0 Chrome/124.0"
	do := func(method, targetURL string, cookies []*http.Cookie, referer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://site.test"+targetURL, nil)
		req.Header.Set("User-Agent", humanUA)
		if referer != "" {
			req.Header.Set("Referer", referer)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	clickT, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	wt := do(http.MethodGet, "/login?t="+clickT, nil, "")
	if wt.Code != http.StatusFound || wt.Header().Get("Location") != "/login" {
		t.Fatalf("?t={click_token} entry failed: code=%d loc=%q", wt.Code, wt.Header().Get("Location"))
	}
	var validCookie *http.Cookie
	for _, c := range wt.Result().Cookies() {
		if c.Name == pageSessionCookieName {
			validCookie = c
		}
	}
	if validCookie == nil || validCookie.Value == "" {
		t.Fatal("?t={click_token} cookie mode did not set sid cookie")
	}

	// 2. Non-token query params (?t=1&state=step2) must not shadow a valid sid cookie.
	wShadow := do(http.MethodGet, "/login?t=1&state=step2", []*http.Cookie{validCookie}, "http://site.test/login?state=secretPageTok123456")
	if wShadow.Code != http.StatusOK {
		t.Fatalf("non-token query params shadowed valid sid cookie: code=%d", wShadow.Code)
	}
	shadowBody := wShadow.Body.String()
	if !strings.Contains(shadowBody, `"ck":true`) || !strings.Contains(shadowBody, `"st":true`) {
		t.Fatalf("non-token query params fell back to anonymous render instead of using sid cookie")
	}
	if strings.Contains(shadowBody, validCookie.Value) {
		t.Fatal("HttpOnly sid cookie value leaked into rendered HTML")
	}

	// 3. In Cookie mode, URL page tokens (?state=<pageTok> / ?t=<pageTok>) are strictly ignored;
	//    only a fresh email entry link (click token) issues or refreshes the sid cookie.
	newPageRaw, _ := mintToken(t, env.st, camp.ID, target.ID, "page")
	staleCookie := &http.Cookie{Name: pageSessionCookieName, Value: "staleoldtokenvalue123456"}
	if wURLPage := do(http.MethodGet, "/login?state="+newPageRaw, nil, ""); wURLPage.Code != http.StatusNotFound {
		t.Fatalf("cookie mode accepted URL page token without sid cookie: code=%d", wURLPage.Code)
	}
	if wStaleURL := do(http.MethodGet, "/login?state="+newPageRaw, []*http.Cookie{staleCookie}, ""); wStaleURL.Code != http.StatusNotFound {
		t.Fatalf("cookie mode accepted URL page token alongside stale sid cookie: code=%d", wStaleURL.Code)
	}
	freshClick, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	wFresh := do(http.MethodGet, "/login?t="+freshClick, []*http.Cookie{staleCookie}, "")
	if wFresh.Code != http.StatusFound || wFresh.Header().Get("Location") != "/login" {
		t.Fatalf("fresh click entry link did not redirect cleanly: code=%d loc=%q", wFresh.Code, wFresh.Header().Get("Location"))
	}
	var refreshed *http.Cookie
	for _, c := range wFresh.Result().Cookies() {
		if c.Name == pageSessionCookieName {
			refreshed = c
		}
	}
	if refreshed == nil || refreshed.Value == "" || refreshed.Value == staleCookie.Value {
		t.Fatalf("fresh click entry link did not refresh stale sid cookie: got %+v", refreshed)
	}

	// 4. Referer scrubbing redacts custom url_param and stripRequestCookie removes only sid.
	env.runner.writerPtr.Load().flush()
	evs, _, _ := env.st.ListCampaignEvents(ctx, camp.ID, 0, 0)
	for _, ev := range evs {
		if strings.Contains(ev.Referer, "secretPageTok123456") {
			t.Fatalf("custom url_param token leaked into stored referer: %q", ev.Referer)
		}
	}
	proxyReq := httptest.NewRequest(http.MethodGet, "http://site.test/proxy", nil)
	proxyReq.AddCookie(&http.Cookie{Name: pageSessionCookieName, Value: "secret-sid"})
	proxyReq.AddCookie(&http.Cookie{Name: "upstream_pref", Value: "dark"})
	stripRequestCookie(proxyReq, pageSessionCookieName)
	if _, err := proxyReq.Cookie(pageSessionCookieName); err == nil {
		t.Fatal("sid cookie was not stripped from outbound proxy request")
	}
	if c, err := proxyReq.Cookie("upstream_pref"); err != nil || c.Value != "dark" {
		t.Fatalf("non-sid cookie lost during stripping: %+v (%v)", c, err)
	}

	// 5. Token negative cache caches unknown lookups and positive set overrides it.
	missDigest := sha256Digest("nonexistenttoken123456")
	if _, _, ok := env.runner.lookupTokenDigest(nil, ctx, "nonexistenttoken123456"); ok {
		t.Fatal("unknown token unexpectedly resolved")
	}
	if _, notFound, cached := env.runner.tokenCache.getDigest(missDigest); !cached || !notFound {
		t.Fatalf("expected negative cache entry, got cached=%v notFound=%v", cached, notFound)
	}

	// 6. SimulateRequest recognizes configured entry link formats.
	simPath, err := env.runner.SimulateRequest(ctx, ss.ID, domainsite.SimulateRequest{
		IP: "1.2.3.4", Path: "/sso/Ab3dE5fG7hIj9kLmN2pQ", Method: http.MethodGet, HasToken: true,
	})
	if err != nil || simPath.Action != "tracking_click" || simPath.StatusCode != http.StatusFound || simPath.RedirectURL != "/login" || simPath.MatchedRule != "entry_link:path" {
		t.Fatalf("SimulateRequest(path entry link) = %+v (%v)", simPath, err)
	}
	simQuery, err := env.runner.SimulateRequest(ctx, ss.ID, domainsite.SimulateRequest{
		IP: "1.2.3.4", Path: "/login?t=Ab3dE5fG7hIj9kLmN2pQ", Method: http.MethodGet, HasToken: true,
	})
	if err != nil || simQuery.Action != "tracking_click" || simQuery.MatchedRule != "entry_link:default" {
		t.Fatalf("SimulateRequest(query entry link) = %+v (%v)", simQuery, err)
	}
	// Plain /login without query must still simulate as the scenario page itself.
	simPlain, err := env.runner.SimulateRequest(ctx, ss.ID, domainsite.SimulateRequest{
		IP: "1.2.3.4", Path: "/login", Method: http.MethodGet, HasToken: true,
	})
	if err != nil || simPlain.Action != "scenario_page" || simPlain.StatusCode != http.StatusOK {
		t.Fatalf("SimulateRequest(plain /login) = %+v (%v)", simPlain, err)
	}
	// Cookie-mode exact /event and /flow/submit simulate as active, while path-token forms return 404.
	simEvent, err := env.runner.SimulateRequest(ctx, ss.ID, domainsite.SimulateRequest{
		IP: "1.2.3.4", Path: "/event", Method: http.MethodPost, HasToken: true,
	})
	if err != nil || simEvent.Action != "tracking_event" || simEvent.StatusCode != http.StatusNoContent {
		t.Fatalf("SimulateRequest(POST /event) = %+v (%v)", simEvent, err)
	}
	simEventTok, err := env.runner.SimulateRequest(ctx, ss.ID, domainsite.SimulateRequest{
		IP: "1.2.3.4", Path: "/event/Ab3dE5fG7hIj9kLmN2pQ", Method: http.MethodPost, HasToken: true,
	})
	if err != nil || simEventTok.StatusCode != http.StatusNotFound {
		t.Fatalf("SimulateRequest(cookie mode POST /event/{tok}) = %+v (%v), want 404", simEventTok, err)
	}
	simFlowCookie, err := env.runner.SimulateRequest(ctx, ss.ID, domainsite.SimulateRequest{
		IP: "1.2.3.4", Path: "/flow/submit", Method: http.MethodPost, HasToken: true,
	})
	if err != nil || simFlowCookie.Action != "flow" || simFlowCookie.StatusCode != http.StatusOK {
		t.Fatalf("SimulateRequest(cookie mode POST /flow/submit) = %+v (%v)", simFlowCookie, err)
	}
	simFlowTok, err := env.runner.SimulateRequest(ctx, ss.ID, domainsite.SimulateRequest{
		IP: "1.2.3.4", Path: "/flow/Ab3dE5fG7hIj9kLmN2pQ/submit", Method: http.MethodPost, HasToken: true,
	})
	if err != nil || simFlowTok.StatusCode != http.StatusNotFound {
		t.Fatalf("SimulateRequest(cookie mode POST /flow/{tok}/submit) = %+v (%v), want 404", simFlowTok, err)
	}
}

func TestCookieSessionEndpointsCSRFAndModeSwitch(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	ss, camp, target, _, formPg, _ := setupTrackingFixture(t, env)
	formPg.HTMLContent = `<form><input name="user"></form><button data-flow-navigate="/done">Continue</button>`
	if _, err := env.st.UpdateScenarioPage(ctx, formPg); err != nil {
		t.Fatalf("update form page: %v", err)
	}
	ss, h := entryLinkFixture(t, env, ss, domainsite.EntryLinkConfig{
		Enabled: true, SessionMode: domainsite.EntryLinkSessionCookie, URLParam: "state",
		Formats: map[string]string{"default": "{entry}?state={token}"},
	})
	const humanUA = "Mozilla/5.0 Chrome/124.0"
	doReq := func(handler http.Handler, method, targetURL, body string, ck *http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://site.test"+targetURL, strings.NewReader(body))
		req.Header.Set("User-Agent", humanUA)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if ck != nil {
			req.AddCookie(ck)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}

	// 1. Exchange click link for HttpOnly sid cookie and initialize flow session on GET /login.
	clickRaw, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	wEntry := doReq(h, http.MethodGet, "/login?state="+clickRaw, "", nil, nil)
	if wEntry.Code != http.StatusFound || wEntry.Header().Get("Location") != "/login" {
		t.Fatalf("cookie entry redirect = %d %q", wEntry.Code, wEntry.Header().Get("Location"))
	}
	var sid *http.Cookie
	for _, c := range wEntry.Result().Cookies() {
		if c.Name == pageSessionCookieName {
			sid = c
		}
	}
	if sid == nil || sid.Value == "" || !sid.HttpOnly {
		t.Fatalf("missing HttpOnly sid cookie: %+v", sid)
	}
	wPage := doReq(h, http.MethodGet, "/login", "", sid, nil)
	if wPage.Code != http.StatusOK {
		t.Fatalf("GET /login with sid cookie = %d", wPage.Code)
	}

	// 2. Cross-origin CSRF attempts on cookie-backed /flow/submit, /flow/trigger, and /event must be blocked.
	submitBody := `{"event_type":"form_submitted","page_id":"` + formPg.ID + `","fields":{"user":"alice"}}`
	if w := doReq(h, http.MethodPost, "/flow/submit", submitBody, sid, map[string]string{"Origin": "https://evil.test"}); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST /flow/submit code = %d, want 403", w.Code)
	}
	if w := doReq(h, http.MethodPost, "/flow/submit", submitBody, sid, map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != http.StatusForbidden {
		t.Fatalf("cross-site Sec-Fetch-Site POST /flow/submit code = %d, want 403", w.Code)
	}
	if w := doReq(h, http.MethodGet, "/flow/trigger?type=button_click&path=%2Fdone", "", sid, map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != http.StatusForbidden {
		t.Fatalf("cross-site GET /flow/trigger code = %d, want 403", w.Code)
	}
	if w := doReq(h, http.MethodPost, "/event", `{"event_type":"input_focused","page_id":"`+formPg.ID+`","metadata_json":"{\"field\":\"user\"}"}`, sid, map[string]string{"Origin": "https://evil.test"}); w.Code != http.StatusNoContent {
		t.Fatalf("cross-origin POST /event code = %d, want 204", w.Code)
	}
	env.runner.writerPtr.Load().flush()
	evsBefore, _, _ := env.st.ListCampaignEvents(ctx, camp.ID, 0, 0)
	for _, ev := range evsBefore {
		if ev.EventType == "input_focused" || ev.EventType == "form_submitted" {
			t.Fatalf("cross-origin cookie request unexpectedly persisted event %q", ev.EventType)
		}
	}

	// 2b. Cookie mode strictly rejects URL/path token forms for flow and event endpoints.
	sameOriginHdr := map[string]string{"Origin": "http://site.test", "Sec-Fetch-Site": "same-origin"}
	if w := doReq(h, http.MethodPost, "/flow/"+sid.Value+"/submit", submitBody, nil, sameOriginHdr); w.Code != http.StatusNotFound {
		t.Fatalf("cookie mode POST /flow/{token}/submit code = %d, want 404", w.Code)
	}
	if w := doReq(h, http.MethodGet, "/flow/"+sid.Value+"/trigger?type=button_click&path=%2Fdone", "", nil, sameOriginHdr); w.Code != http.StatusNotFound {
		t.Fatalf("cookie mode GET /flow/{token}/trigger code = %d, want 404", w.Code)
	}
	if w := doReq(h, http.MethodPost, "/event/"+sid.Value, `{"event_type":"input_focused","page_id":"`+formPg.ID+`"}`, nil, sameOriginHdr); w.Code != http.StatusNotFound {
		t.Fatalf("cookie mode POST /event/{token} code = %d, want 404", w.Code)
	}

	// 3. Same-origin cookie-backed POST /event and POST /event/ record telemetry cleanly.
	wEv := doReq(h, http.MethodPost, "/event", `{"event_type":"input_focused","page_id":"`+formPg.ID+`","metadata_json":"{\"field\":\"user\"}"}`, sid, sameOriginHdr)
	if wEv.Code != http.StatusNoContent {
		t.Fatalf("same-origin POST /event code = %d, want 204", wEv.Code)
	}
	wEvSlash := doReq(h, http.MethodPost, "/event/", `{"event_type":"button_clicked","page_id":"`+formPg.ID+`","metadata_json":"{\"button\":\"Continue\"}"}`, sid, sameOriginHdr)
	if wEvSlash.Code != http.StatusNoContent {
		t.Fatalf("same-origin POST /event/ code = %d, want 204", wEvSlash.Code)
	}

	// 4. Same-origin cookie-backed POST /flow/submit processes the form and returns the transition redirect.
	wSub := doReq(h, http.MethodPost, "/flow/submit", submitBody, sid, sameOriginHdr)
	if wSub.Code != http.StatusOK {
		t.Fatalf("same-origin POST /flow/submit code = %d body=%s", wSub.Code, wSub.Body.String())
	}
	var subResp struct {
		Redirect string `json:"redirect"`
	}
	if err := json.Unmarshal(wSub.Body.Bytes(), &subResp); err != nil || subResp.Redirect != "/done" {
		t.Fatalf("POST /flow/submit response = %s (%v), want redirect=/done", wSub.Body.String(), err)
	}

	// 5. Same-origin cookie-backed GET /flow/trigger works on a fresh session too.
	clickRaw2, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	wEntry2 := doReq(h, http.MethodGet, "/login?state="+clickRaw2, "", nil, nil)
	var sid2 *http.Cookie
	for _, c := range wEntry2.Result().Cookies() {
		if c.Name == pageSessionCookieName {
			sid2 = c
		}
	}
	_ = doReq(h, http.MethodGet, "/login", "", sid2, nil)
	wTrig := doReq(h, http.MethodGet, "/flow/trigger?type=button_click&path=%2Fdone", "", sid2, map[string]string{"Sec-Fetch-Site": "same-origin"})
	if wTrig.Code != http.StatusOK {
		t.Fatalf("same-origin GET /flow/trigger code = %d body=%s", wTrig.Code, wTrig.Body.String())
	}
	var trigResp struct {
		Redirect string `json:"redirect"`
	}
	if err := json.Unmarshal(wTrig.Body.Bytes(), &trigResp); err != nil || trigResp.Redirect != "/done" {
		t.Fatalf("GET /flow/trigger response = %s (%v), want redirect=/done", wTrig.Body.String(), err)
	}

	env.runner.writerPtr.Load().flush()
	evs, _, _ := env.st.ListCampaignEvents(ctx, camp.ID, 0, 0)
	got := map[string]int{}
	for _, ev := range evs {
		got[ev.EventType]++
	}
	if got["input_focused"] != 1 || got["button_clicked"] != 1 || got["form_submitted"] != 1 {
		t.Fatalf("cookie session event counts = %+v, want input_focused=1 button_clicked=1 form_submitted=1", got)
	}

	// 6. Strict isolation in URL mode: sid cookies and cookie-mode paths are rejected, while URL/path token routes
	//    and both natural/legacy email entry links continue to work.
	ssURL, hURL := entryLinkFixture(t, env, ss, domainsite.EntryLinkConfig{
		Enabled: true, SessionMode: domainsite.EntryLinkSessionURL, URLParam: "state",
		Formats: map[string]string{"default": "{entry}?state={token}", "path": "/sso/{token}"},
	})
	if w := doReq(hURL, http.MethodGet, "/login", "", sid, nil); w.Code != http.StatusNotFound {
		t.Fatalf("URL mode accepted sid cookie on GET /login: code=%d loc=%q", w.Code, w.Header().Get("Location"))
	}
	if w := doReq(hURL, http.MethodPost, "/flow/submit", submitBody, sid, sameOriginHdr); w.Code != http.StatusNotFound {
		t.Fatalf("URL mode accepted cookie-only POST /flow/submit: code=%d", w.Code)
	}
	if w := doReq(hURL, http.MethodGet, "/flow/trigger?type=button_click&path=%2Fdone", "", sid, sameOriginHdr); w.Code != http.StatusNotFound {
		t.Fatalf("URL mode accepted cookie-only GET /flow/trigger: code=%d", w.Code)
	}
	if w := doReq(hURL, http.MethodPost, "/event", `{"event_type":"input_focused","page_id":"`+formPg.ID+`"}`, sid, sameOriginHdr); w.Code != http.StatusNotFound {
		t.Fatalf("URL mode accepted cookie-only POST /event: code=%d", w.Code)
	}
	// URL mode flow & event routes with path token succeed cleanly after URL entry-link exchange.
	clickURL, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	wURLEntry := doReq(hURL, http.MethodGet, "/sso/"+clickURL, "", nil, nil)
	if wURLEntry.Code != http.StatusFound || !strings.HasPrefix(wURLEntry.Header().Get("Location"), "/login?state=") {
		t.Fatalf("URL mode path entry link = %d %q", wURLEntry.Code, wURLEntry.Header().Get("Location"))
	}
	urlPageTok := strings.TrimPrefix(wURLEntry.Header().Get("Location"), "/login?state=")
	if w := doReq(hURL, http.MethodGet, "/login?state="+urlPageTok, "", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("URL mode GET /login?state= code = %d", w.Code)
	}
	if w := doReq(hURL, http.MethodPost, "/event/"+urlPageTok, `{"event_type":"input_focused","page_id":"`+formPg.ID+`"}`, nil, nil); w.Code != http.StatusNoContent {
		t.Fatalf("URL mode POST /event/{token} code = %d", w.Code)
	}
	if w := doReq(hURL, http.MethodPost, "/flow/"+urlPageTok+"/submit", submitBody, nil, nil); w.Code != http.StatusOK {
		t.Fatalf("URL mode POST /flow/{token}/submit code = %d body=%s", w.Code, w.Body.String())
	}
	if sim, err := env.runner.SimulateRequest(ctx, ssURL.ID, domainsite.SimulateRequest{
		IP: "1.2.3.4", Path: "/flow/submit", Method: http.MethodPost, HasToken: true,
	}); err != nil || sim.StatusCode != http.StatusNotFound {
		t.Fatalf("SimulateRequest(URL mode POST /flow/submit) = %+v (%v), want 404", sim, err)
	}
	if sim, err := env.runner.SimulateRequest(ctx, ssURL.ID, domainsite.SimulateRequest{
		IP: "1.2.3.4", Path: "/event", Method: http.MethodPost, HasToken: true,
	}); err != nil || sim.StatusCode != http.StatusNotFound {
		t.Fatalf("SimulateRequest(URL mode POST /event) = %+v (%v), want 404", sim, err)
	}
	// Wrong HTTP method on flow endpoints must simulate as 404 (matching flowRoutesHandler).
	if sim, err := env.runner.SimulateRequest(ctx, ssURL.ID, domainsite.SimulateRequest{
		IP: "1.2.3.4", Path: "/flow/" + urlPageTok + "/submit", Method: http.MethodGet, HasToken: true,
	}); err != nil || sim.StatusCode != http.StatusNotFound {
		t.Fatalf("SimulateRequest(GET /flow/{tok}/submit) = %+v (%v), want 404", sim, err)
	}
	if sim, err := env.runner.SimulateRequest(ctx, ssURL.ID, domainsite.SimulateRequest{
		IP: "1.2.3.4", Path: "/r/Ab3dE5fG7hIj9kLmN2pQ", Method: http.MethodGet, HasToken: true,
	}); err != nil || sim.RedirectURL != "/login?state={page_token}" {
		t.Fatalf("SimulateRequest(URL mode /r/{tok}) = %+v (%v), want /login?state={page_token}", sim, err)
	}
	// URL-mode root redirect with business param ?t=1 alongside real ?state=<pageTok> must preserve state=<pageTok>.
	if wRoot := doReq(hURL, http.MethodGet, "/?t=1&state="+urlPageTok, "", nil, nil); wRoot.Code != http.StatusFound || wRoot.Header().Get("Location") != "/login?state="+urlPageTok {
		t.Fatalf("URL mode root redirect dropped configured param: code=%d loc=%q", wRoot.Code, wRoot.Header().Get("Location"))
	}
	// Upstream Set-Cookie matcher used by Cookie-mode reverse proxy filtering.
	if !isSetCookieNamed("sid=upstream123; Path=/; HttpOnly", pageSessionCookieName) || isSetCookieNamed("other_sid=1; Path=/", pageSessionCookieName) {
		t.Fatal("isSetCookieNamed failed to match exact cookie name")
	}
}
