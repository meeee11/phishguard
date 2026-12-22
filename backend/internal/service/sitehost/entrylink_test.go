package sitehost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/store"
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
	if !strings.Contains(body, "window.__pgt=") || !strings.Contains(body, pageRaw) {
		t.Fatalf("page HTML missing inline bootstrap token")
	}
	if !strings.Contains(body, "var _tp='state'") || !strings.Contains(body, "var _ck=false") {
		t.Fatalf("page JS not built for URL mode with custom param")
	}
	if !strings.Contains(body, "_nav") || !strings.Contains(body, "searchParams.set(_tp,_tk)") {
		t.Fatalf("page JS does not propagate the configured URL parameter")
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
	if !strings.Contains(body, "window.__pgt=") || !strings.Contains(body, ck.Value) {
		t.Fatalf("cookie-mode page does not inline its page token")
	}
	if !strings.Contains(body, "var _ck=true") {
		t.Fatalf("cookie-mode page JS does not set cookie-session mode")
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

	// Turning the feature off must not break natural links that were already sent:
	// token sniffing is format-agnostic and falls back to the default URL transport.
	ss, h = entryLinkFixture(t, env, ss, domainsite.EntryLinkConfig{})
	clickOld, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	wold := do(http.MethodGet, "/login?state="+clickOld, nil)
	if wold.Code != http.StatusFound || !strings.HasPrefix(wold.Header().Get("Location"), "/login?t=") {
		t.Fatalf("disabled entry_link old natural link code=%d loc=%q", wold.Code, wold.Header().Get("Location"))
	}
	clickOldPath, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	woldPath := do(http.MethodGet, "/sso/"+clickOldPath, nil)
	if woldPath.Code != http.StatusFound || !strings.HasPrefix(woldPath.Header().Get("Location"), "/login?t=") {
		t.Fatalf("disabled entry_link old path link code=%d loc=%q", woldPath.Code, woldPath.Header().Get("Location"))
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
