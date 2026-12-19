package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func doGate(srv *Server, method, target string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func wantEnvelopeCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, status, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/problem+json") {
		t.Fatalf("content-type = %q, want problem+json", ct)
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil || body.Code != code {
		t.Fatalf("code = %q (err=%v), want %q", body.Code, err, code)
	}
}

func TestAPIGateCore(t *testing.T) {
	st, db := newTestStore(t)
	defer db.Close()
	srv := NewServerWithStore("/manage-test", st, nil, t.TempDir())
	defer srv.Close()

	// Default-deny without cookie, including unknown API paths.
	for _, target := range []string{
		"/manage-test/api/campaigns", "/manage-test/api/settings/llm",
		"/manage-test/api/audit-logs", "/manage-test/api/definitely-not-a-route",
	} {
		wantEnvelopeCode(t, doGate(srv, http.MethodGet, target, nil), http.StatusUnauthorized, "UNAUTHORIZED")
	}
	wantEnvelopeCode(t, doGate(srv, http.MethodPost, "/manage-test/api/definitely-not-a-route", nil), http.StatusUnauthorized, "UNAUTHORIZED")
	wantEnvelopeCode(t, doGate(srv, http.MethodGet, "/manage-test/api/auth/me", nil), http.StatusUnauthorized, "UNAUTHORIZED")
	wantEnvelopeCode(t, doGate(srv, http.MethodGet, "/manage-test/api/auth/login", nil), http.StatusUnauthorized, "UNAUTHORIZED")

	// Public outside-API routes stay reachable without a session.
	if rec := doGate(srv, http.MethodGet, "/healthz", nil); rec.Code != http.StatusOK {
		t.Fatalf("healthz = %d, want 200", rec.Code)
	}
	if rec := doGate(srv, http.MethodGet, "/robots.txt", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Disallow") {
		t.Fatalf("robots.txt = %d", rec.Code)
	}
	rec := doGate(srv, http.MethodGet, "/manage-test/", nil)
	if (rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable) || strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("SPA fallback = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	// Authenticated access, 404/405 probing, and logout eviction.
	cookie := loginAsAdmin(t, srv, st)
	for _, target := range []string{"/manage-test/api/auth/me", "/manage-test/api/campaigns", "/manage-test/api/settings/llm"} {
		if r := doGate(srv, http.MethodGet, target, cookie); r.Code != http.StatusOK {
			t.Fatalf("%s = %d, want 200 (%s)", target, r.Code, r.Body.String())
		}
	}
	wantEnvelopeCode(t, doGate(srv, http.MethodGet, "/manage-test/api/nope-not-a-thing", cookie), http.StatusNotFound, "NOT_FOUND")
	if r := doGate(srv, http.MethodPut, "/manage-test/api/persons", cookie); r.Code != http.StatusMethodNotAllowed || r.Header().Get("Allow") == "" {
		t.Fatalf("wrong method = %d Allow=%q, want 405+Allow", r.Code, r.Header().Get("Allow"))
	}

	if err := st.RevokeSessionByToken(context.Background(), cookie.Value); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if r := doGate(srv, http.MethodPost, "/manage-test/api/auth/logout", cookie); r.Code != http.StatusNoContent {
		t.Fatalf("logout = %d, want 204", r.Code)
	}
	wantEnvelopeCode(t, doGate(srv, http.MethodGet, "/manage-test/api/campaigns", cookie), http.StatusUnauthorized, "UNAUTHORIZED")
}
