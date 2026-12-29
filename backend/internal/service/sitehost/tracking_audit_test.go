package sitehost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domainsite "phishguard/internal/domain/site"
)

func TestAuditWave2_CompletedDebriefRenderAndScannerSubmitAndInvalidUATokenPreserve(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	ss, camp, target, sc, formPg, donePg := setupTrackingFixture(t, env)
	donePg.HTMLContent = `<p>Done {{.target.Email}} {{.flow.user}}</p>`
	if _, err := env.st.UpdateScenarioPage(ctx, donePg); err != nil {
		t.Fatal(err)
	}
	sc.CompletionPath = "/done"
	if _, err := env.st.UpdateScenario(ctx, sc); err != nil {
		t.Fatal(err)
	}
	env.runner.flowEngine.InvalidateScenarioCache()

	_, h := entryLinkFixture(t, env, ss, domainsite.EntryLinkConfig{
		Enabled: true, SessionMode: domainsite.EntryLinkSessionCookie, URLParam: "state",
		Formats: map[string]string{"default": "{entry}?state={token}"},
	})

	// 1. Short/empty UA bot must NOT consume MarkTokenSeen, so real human click afterward still records link_clicked.
	clickRaw, _ := mintToken(t, env.st, camp.ID, target.ID, "click")
	botReq := httptest.NewRequest(http.MethodGet, "http://site.test/login?state="+clickRaw, nil)
	botReq.Header.Set("User-Agent", "curl/8.0")
	botW := httptest.NewRecorder()
	h.ServeHTTP(botW, botReq)

	humanReq := httptest.NewRequest(http.MethodGet, "http://site.test/login?state="+clickRaw, nil)
	humanReq.Header.Set("User-Agent", "Mozilla/5.0 Chrome/124.0")
	humanW := httptest.NewRecorder()
	h.ServeHTTP(humanW, humanReq)
	if humanW.Code != http.StatusFound {
		t.Fatalf("human entry code=%d", humanW.Code)
	}
	if !strings.Contains(humanW.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("missing no-store on Cookie-issuing redirect: %q", humanW.Header().Get("Cache-Control"))
	}
	var sid *http.Cookie
	for _, c := range humanW.Result().Cookies() {
		if c.Name == pageSessionCookieName {
			sid = c
		}
	}
	if sid == nil {
		t.Fatal("missing sid cookie")
	}

	env.runner.writerPtr.Load().flush()
	evs, _, _ := env.st.ListCampaignEvents(ctx, camp.ID, 0, 0)
	humanClicks := 0
	for _, e := range evs {
		if e.EventType == "link_clicked" && e.ScannerSuspected == 0 && e.InvalidTokenSuspected == 0 {
			humanClicks++
		}
	}
	if humanClicks != 1 {
		t.Fatalf("short-UA bot consumed MarkTokenSeen: human link_clicked=%d, want 1", humanClicks)
	}

	// 2. Open entry page, submit form -> session completes -> visiting /done renders with session vars + st:true (not anonymous!).
	pageReq := httptest.NewRequest(http.MethodGet, "http://site.test/login", nil)
	pageReq.Header.Set("User-Agent", "Mozilla/5.0 Chrome/124.0")
	pageReq.AddCookie(sid)
	pageW := httptest.NewRecorder()
	h.ServeHTTP(pageW, pageReq)
	if !strings.Contains(pageW.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("tracked HTML missing Cache-Control no-store: %q", pageW.Header().Get("Cache-Control"))
	}

	subReq := httptest.NewRequest(http.MethodPost, "http://site.test/flow/submit", strings.NewReader(`{"event_type":"form_submitted","page_id":"`+formPg.ID+`","fields":{"user":"bob"}}`))
	subReq.Header.Set("User-Agent", "Mozilla/5.0 Chrome/124.0")
	subReq.Header.Set("Origin", "http://site.test")
	subReq.Header.Set("Sec-Fetch-Site", "same-origin")
	subReq.Header.Set("Content-Type", "application/json")
	subReq.AddCookie(sid)
	subW := httptest.NewRecorder()
	h.ServeHTTP(subW, subReq)
	if subW.Code != http.StatusOK || !strings.Contains(subW.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("submit failed or missing no-store: %d %q", subW.Code, subW.Header().Get("Cache-Control"))
	}

	doneReq := httptest.NewRequest(http.MethodGet, "http://site.test/done", nil)
	doneReq.Header.Set("User-Agent", "Mozilla/5.0 Chrome/124.0")
	doneReq.AddCookie(sid)
	doneW := httptest.NewRecorder()
	h.ServeHTTP(doneW, doneReq)
	if doneW.Code != http.StatusOK {
		t.Fatalf("completed /done code=%d", doneW.Code)
	}
	doneBody := doneW.Body.String()
	if !strings.Contains(doneBody, target.Email) || !strings.Contains(doneBody, "bob") || !strings.Contains(doneBody, `"st":true`) {
		t.Fatalf("completed debrief page fell back to anonymous render: %s", doneBody)
	}

	// 3. Cookie-mode GET /flow/trigger without ANY same-origin indicator (no Sec-Fetch-Site, Origin, Referer, X-Requested-With) is rejected.
	trigReq := httptest.NewRequest(http.MethodGet, "http://site.test/flow/trigger?type=button_click&path=%2Fdone", nil)
	trigReq.Header.Set("User-Agent", "Mozilla/5.0 Chrome/124.0")
	trigReq.AddCookie(sid)
	trigW := httptest.NewRecorder()
	h.ServeHTTP(trigW, trigReq)
	if trigW.Code != http.StatusForbidden {
		t.Fatalf("headerless Cookie-mode GET /flow/trigger = %d, want 403", trigW.Code)
	}
}

func TestAuditWave2_SanitizeLinkEventStripsTokens(t *testing.T) {
	cleaned, href := sanitizeLinkEventMetadata(`{"href":"https://site.test/step2?state=secretTok1234567890&foo=bar&t=tok2"}`, "state")
	if strings.Contains(cleaned, "secretTok1234567890") || strings.Contains(href, "tok2") || !strings.Contains(href, "foo=bar") {
		t.Fatalf("sanitizeLinkEventMetadata leaked token or broke query: cleaned=%s href=%s", cleaned, href)
	}
}
