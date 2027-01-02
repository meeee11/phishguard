package sitehost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domainsite "phishguard/internal/domain/site"
	flowengine "phishguard/internal/service/flow"
	"phishguard/internal/store"
)

// P1-10: ConfigureACME must pre-build and reuse acmeHTTPHandler (activating HTTP-01) and clear it on disable.
func TestACMEConfigPrebuildsAndClearsHTTPHandler(t *testing.T) {
	env := newTestEnv(t)
	env.runner.ConfigureACME(true, "ops@example.com")
	env.runner.vhostMu.RLock()
	h1 := env.runner.acmeHTTPHandler
	m1 := env.runner.acmeManager
	env.runner.vhostMu.RUnlock()
	if m1 == nil || h1 == nil {
		t.Fatal("expected acmeManager and acmeHTTPHandler to be initialized when ACME enabled")
	}
	// Repeated ConfigureACME with same email keeps the same handler instance.
	env.runner.ConfigureACME(true, "ops@example.com")
	env.runner.vhostMu.RLock()
	m2 := env.runner.acmeManager
	env.runner.vhostMu.RUnlock()
	if m2 != m1 {
		t.Fatal("expected identical ACME config to retain existing manager")
	}
	// Disabling clears both manager and handler.
	env.runner.ConfigureACME(false, "")
	env.runner.vhostMu.RLock()
	h3 := env.runner.acmeHTTPHandler
	m3 := env.runner.acmeManager
	env.runner.vhostMu.RUnlock()
	if m3 != nil || h3 != nil {
		t.Fatal("expected acmeManager and acmeHTTPHandler cleared on disable")
	}
}

// P1-14: checkSpecialPageAccess must fail closed on default ("") access policy when session is missing or inactive.
func TestCheckSpecialPageAccessFailClosed(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	sc, err := env.st.CreateScenario(ctx, store.Scenario{
		Name: "special-access", AccessPolicy: "", CompletionPath: "done", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	pEntry, err := env.st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "login", Title: "Login", PageType: "form", HTMLContent: "<form></form>", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	pRedirect, err := env.st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "go-out", Title: "Out", PageType: "redirect",
		ConfigJSON: `{"url":"https://example.com"}`, Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	sc.EntryPageID = pEntry.ID
	if sc, err = env.st.UpdateScenario(ctx, sc); err != nil {
		t.Fatal(err)
	}

	siteCtx := env.runner.siteCtx("site-1", compileSiteConfig(domainsite.Config{}))

	// 1. No session exists yet, accessing non-entry redirect page -> MUST redirect to entry page (not fail open!).
	req1 := httptest.NewRequest(http.MethodGet, "http://example.test/go-out?t=tok1234567890abcd", nil)
	rec1 := httptest.NewRecorder()
	if allowed := siteCtx.checkSpecialPageAccess(rec1, req1, sc, pRedirect, "tok1234567890abcd", ""); allowed {
		t.Fatal("expected checkSpecialPageAccess to block direct access to non-entry special page without session")
	}
	if rec1.Code != http.StatusFound || !strings.Contains(rec1.Header().Get("Location"), "/login") {
		t.Fatalf("expected redirect to /login, got %d loc=%q", rec1.Code, rec1.Header().Get("Location"))
	}

	// 2. Completed session accessing non-completion redirect page -> MUST redirect to CompletionPath (/done).
	if _, sess, err := env.eng.CreateSessionWithToken(ctx, "tokdone1234567890", sc.ID, "", "", pEntry.ID); err != nil {
		t.Fatal(err)
	} else if err := env.st.FinishFlowSession(ctx, sess.ID, "completed"); err != nil {
		t.Fatal(err)
	}
	env.eng.Cache.Delete(flowengine.TokenHash("tokdone1234567890"))
	req2 := httptest.NewRequest(http.MethodGet, "http://example.test/go-out?t=tokdone1234567890", nil)
	rec2 := httptest.NewRecorder()
	if allowed := siteCtx.checkSpecialPageAccess(rec2, req2, sc, pRedirect, "tokdone1234567890", ""); allowed {
		t.Fatal("expected checkSpecialPageAccess to block completed session from accessing non-completion special page")
	}
	if rec2.Code != http.StatusFound || !strings.Contains(rec2.Header().Get("Location"), "/done") {
		t.Fatalf("expected redirect to /done, got %d loc=%q", rec2.Code, rec2.Header().Get("Location"))
	}
}

// P2-13: compressedBody.write must preserve existing Vary values (such as Cookie) while adding Accept-Encoding.
func TestCompressedBodyPreservesExistingVaryHeader(t *testing.T) {
	body := []byte(strings.Repeat("<html><body>Hello phishing drill page content!</body></html>", 40))
	cb := newCompressedBody(body, true)
	if len(cb.gzip) == 0 {
		t.Fatal("expected test payload to compress")
	}
	req := httptest.NewRequest(http.MethodGet, "http://example.test/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	rec.Header().Set("Vary", "Cookie")
	cb.write(rec, req, http.StatusOK)

	joined := strings.Join(rec.Header().Values("Vary"), ", ")
	if !strings.Contains(joined, "Cookie") || !strings.Contains(joined, "Accept-Encoding") {
		t.Fatalf("expected Vary to contain both Cookie and Accept-Encoding, got %q", joined)
	}
}
