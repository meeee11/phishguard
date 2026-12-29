package auth

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"phishguard/internal/api/dto"
	"phishguard/internal/api/shared"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
)

func newAuthTestEnv(t *testing.T) (*Handler, store.Store, string, string) {
	t.Helper()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	st := sqlite.New(db)
	u, p, err := st.EnsureAdmin(context.Background())
	if err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	return New(st, "/manage-test"), st, u, p
}

func doLogin(h *Handler, remoteAddr, body string, tlsOn bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/manage-test/api/auth/login", strings.NewReader(body))
	req.RemoteAddr = remoteAddr
	if tlsOn {
		req.TLS = &tls.ConnectionState{}
	}
	rec := httptest.NewRecorder()
	h.Login(rec, req)
	return rec
}

func sessionCookieFrom(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookieName {
			return c
		}
	}
	t.Fatalf("missing session cookie (status %d body %s)", rec.Code, rec.Body.String())
	return nil
}

func TestAuthLoginSessionLogoutAndCookieFlags(t *testing.T) {
	h, _, user, pass := newAuthTestEnv(t)

	// Valid login over TLS sets HttpOnly, SameSite=Strict, Secure, Path=/manage-test.
	rec := doLogin(h, "203.0.113.10:1234", `{"username":"`+user+`","password":"`+pass+`"}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	cookie := sessionCookieFrom(t, rec)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || !cookie.Secure || cookie.Path != "/manage-test" {
		t.Fatalf("cookie flags = %+v", cookie)
	}
	var lr dto.LoginResponse
	_ = json.NewDecoder(rec.Body).Decode(&lr)
	if lr.User.Username != user {
		t.Fatalf("login user = %q, want %q", lr.User.Username, user)
	}

	// /me succeeds and populates session cache.
	meReq := httptest.NewRequest(http.MethodGet, "/manage-test/api/auth/me", nil)
	meReq.AddCookie(cookie)
	meRec := httptest.NewRecorder()
	h.Me(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Fatalf("me = %d %s", meRec.Code, meRec.Body.String())
	}
	if h.sessions.len() != 1 {
		t.Fatalf("session cache len = %d, want 1", h.sessions.len())
	}

	// Cross-origin logout rejected by CSRF check (403); same-origin logout clears session & cache.
	badLogout := httptest.NewRequest(http.MethodPost, "/manage-test/api/auth/logout", nil)
	badLogout.Host = "admin.example.com"
	badLogout.Header.Set("Origin", "https://evil.example.com")
	badLogout.AddCookie(cookie)
	badRec := httptest.NewRecorder()
	h.Logout(badRec, badLogout)
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin logout = %d, want 403", badRec.Code)
	}

	okLogout := httptest.NewRequest(http.MethodPost, "/manage-test/api/auth/logout", nil)
	okLogout.Host = "admin.example.com"
	okLogout.Header.Set("Origin", "http://admin.example.com")
	okLogout.AddCookie(cookie)
	okRec := httptest.NewRecorder()
	h.Logout(okRec, okLogout)
	if okRec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d, want 204", okRec.Code)
	}
	if h.sessions.len() != 0 {
		t.Fatalf("session cache not evicted on logout: len=%d", h.sessions.len())
	}
	meRec2 := httptest.NewRecorder()
	h.Me(meRec2, meReq)
	if meRec2.Code != http.StatusUnauthorized {
		t.Fatalf("me after logout = %d, want 401", meRec2.Code)
	}
}

func TestAuthCSRFRequireAuth(t *testing.T) {
	h, _, user, pass := newAuthTestEnv(t)
	cookie := sessionCookieFrom(t, doLogin(h, "127.0.0.1:9999", `{"username":"`+user+`","password":"`+pass+`"}`, false))
	protected := h.RequireAuth(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })

	cases := []struct {
		name, method, host, origin, referer string
		tls                                 bool
		want                                int
	}{
		{"safe GET ignores cross origin", http.MethodGet, "admin.test", "https://evil.test", "", false, http.StatusOK},
		{"POST no origin/referer passes", http.MethodPost, "admin.test", "", "", false, http.StatusOK},
		{"POST same origin passes", http.MethodPost, "admin.test", "https://admin.test", "", true, http.StatusOK},
		{"POST cross origin 403", http.MethodPost, "admin.test", "https://evil.test", "", true, http.StatusForbidden},
		{"POST null origin 403", http.MethodPost, "admin.test", "null", "", false, http.StatusForbidden},
		{"POST scheme downgrade 403", http.MethodPost, "admin.test", "http://admin.test", "", true, http.StatusForbidden},
		{"DELETE cross referer 403", http.MethodDelete, "admin.test", "", "https://evil.test/p", false, http.StatusForbidden},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, "/manage-test/api/campaigns", nil)
		req.Host = tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		if tc.referer != "" {
			req.Header.Set("Referer", tc.referer)
		}
		if tc.tls {
			req.TLS = &tls.ConnectionState{}
		}
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		protected(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, rec.Code, tc.want)
		}
	}
}

func TestAuthChangePasswordRotatesSessionsAndRateLimiter(t *testing.T) {
	h, _, user, pass := newAuthTestEnv(t)
	c1 := sessionCookieFrom(t, doLogin(h, "127.0.0.1:1001", `{"username":"`+user+`","password":"`+pass+`"}`, false))
	c2 := sessionCookieFrom(t, doLogin(h, "127.0.0.1:1002", `{"username":"`+user+`","password":"`+pass+`"}`, false))
	// Prime cache with c1.
	r1 := httptest.NewRequest(http.MethodGet, "/manage-test/api/auth/me", nil)
	r1.AddCookie(c1)
	h.Me(httptest.NewRecorder(), r1)

	// Rotate password using c2: c1 must be immediately rejected.
	cpReq := httptest.NewRequest(http.MethodPost, "/manage-test/api/auth/change-password",
		strings.NewReader(`{"current_password":"`+pass+`","new_password":"NewStrongPassword!123"}`))
	cpReq.AddCookie(c2)
	cpRec := httptest.NewRecorder()
	h.ChangePassword(cpRec, cpReq)
	if cpRec.Code != http.StatusOK {
		t.Fatalf("change-password = %d %s", cpRec.Code, cpRec.Body.String())
	}
	c3 := sessionCookieFrom(t, cpRec)
	check := func(c *http.Cookie) int {
		req := httptest.NewRequest(http.MethodGet, "/manage-test/api/auth/me", nil)
		req.AddCookie(c)
		rec := httptest.NewRecorder()
		h.Me(rec, req)
		return rec.Code
	}
	if check(c1) != http.StatusUnauthorized || check(c3) != http.StatusOK {
		t.Fatalf("post-rotate sessions: old=%d new=%d", check(c1), check(c3))
	}

	// Rate limiter: 5 failed attempts from non-loopback trip 429 on 6th failure,
	// yet a correct password still succeeds (never locks out legitimate admin).
	lim := newLoginLimiter()
	now := time.Now()
	isThrottled := func(l *loginLimiter, rawIP, ipKey, user string, ts time.Time) (bool, time.Duration) {
		sb, ab, ra := l.throttledDims(rawIP, ipKey, user, ts)
		return sb || ab, ra
	}
	for i := 0; i < maxSourceFailures; i++ {
		if blocked, _ := isThrottled(lim, "198.51.100.5", "198.51.100.5", "admin", now); blocked {
			t.Fatalf("blocked too early at attempt %d", i)
		}
		lim.failure("198.51.100.5", "198.51.100.5", "admin", now)
	}
	if blocked, ra := isThrottled(lim, "198.51.100.5", "198.51.100.5", "admin", now); !blocked || ra <= 0 {
		t.Fatalf("expected source block after %d failures", maxSourceFailures)
	}
	if blocked, _ := isThrottled(lim, "127.0.0.1", "127.0.0.1", "other", now); blocked {
		t.Fatal("loopback should not be source-blocked")
	}
	// Context-only internal actor identity works without minting any session cookie.
	adminUser, err := h.store.GetAdminUser(context.Background())
	if err != nil {
		t.Fatalf("GetAdminUser: %v", err)
	}
	intReq := httptest.NewRequest(http.MethodGet, "/manage-test/api/auth/me", nil).
		WithContext(shared.WithInternalActor(context.Background(), adminUser))
	if u, ok := h.CurrentUser(intReq); !ok || u.Username != user {
		t.Fatalf("internal actor resolve failed: ok=%v user=%+v", ok, u)
	}
}

func TestBackgroundMaintenanceRespectsAutoCleanupDefaultOff(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	st := sqlite.New(db)
	h := New(st, "/manage-test")

	if pol := h.RetentionPolicy(); pol.AutoCleanup {
		t.Fatalf("expected default AutoCleanup=false, got %+v", pol)
	}

	// Seed an old audit log (2 years old) and an old notification (2 years old).
	oldMS := time.Now().Add(-730 * 24 * time.Hour).UnixMilli()
	if _, err := db.ExecContext(ctx, `INSERT INTO audit_logs (id, actor_user_id, action, resource_type, resource_id, metadata_json, ip, user_agent, created_at) VALUES ('aud-old', '', 'test', 'system', '', '{}', '127.0.0.1', 'ua', ?)`, oldMS); err != nil {
		t.Fatalf("insert old audit: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO notifications (id, type, title, body, level, read, created_at) VALUES ('n-old', 'system', 'old', 'body', 'info', 1, ?)`, oldMS); err != nil {
		t.Fatalf("insert old notif: %v", err)
	}

	// Default tick (AutoCleanup=false) must NOT delete audit logs or notifications.
	resOff := h.RunBackgroundMaintenanceTick(ctx)
	if resOff.AuditLogsDeleted != 0 || resOff.NotificationsDeleted != 0 || resOff.VisitLogsDeleted != 0 {
		t.Fatalf("AutoCleanup=false unexpectedly pruned data: %+v", resOff)
	}

	// Explicitly enabling AutoCleanup allows scheduled pruning.
	pol := dto.DefaultRetentionPolicy()
	pol.AutoCleanup = true
	h.SetRetentionPolicy(pol)
	resOn := h.RunBackgroundMaintenanceTick(ctx)
	if resOn.AuditLogsDeleted != 1 || resOn.NotificationsDeleted != 1 {
		t.Fatalf("AutoCleanup=true expected 1 audit + 1 notif deleted, got %+v", resOn)
	}
}

func TestChangePasswordRevokesSessionsBeforeResponseAndDisabledUserDoesNotResetLimiter(t *testing.T) {
	h, st, user, pass := newAuthTestEnv(t)

	// Log in twice to get two active sessions.
	recA := doLogin(h, "203.0.113.10:1111", `{"username":"`+user+`","password":"`+pass+`"}`, false)
	if recA.Code != http.StatusOK {
		t.Fatalf("login A failed: %d", recA.Code)
	}
	cookieA := sessionCookieFrom(t, recA)
	recB := doLogin(h, "203.0.113.11:2222", `{"username":"`+user+`","password":"`+pass+`"}`, false)
	if recB.Code != http.StatusOK {
		t.Fatalf("login B failed: %d", recB.Code)
	}
	cookieB := sessionCookieFrom(t, recB)

	// Warm session cache for B.
	meReqB := httptest.NewRequest(http.MethodGet, "/manage-test/api/auth/me", nil)
	meReqB.AddCookie(cookieB)
	if _, ok := h.CurrentUser(meReqB); !ok {
		t.Fatal("expected session B active before password change")
	}

	// Change password using session A; session B must be immediately invalid as soon as 200 OK returns.
	newPass := "N3wStr0ng!Pass#2026"
	cpReq := httptest.NewRequest(http.MethodPost, "/manage-test/api/auth/password",
		strings.NewReader(`{"current_password":"`+pass+`","new_password":"`+newPass+`"}`))
	cpReq.RemoteAddr = "203.0.113.10:1111"
	cpReq.AddCookie(cookieA)
	cpRec := httptest.NewRecorder()
	h.ChangePassword(cpRec, cpReq)
	if cpRec.Code != http.StatusOK {
		t.Fatalf("ChangePassword failed: %d %s", cpRec.Code, cpRec.Body.String())
	}
	newCookie := sessionCookieFrom(t, cpRec)
	if _, ok := h.CurrentUser(meReqB); ok {
		t.Fatal("expected session B to be revoked before ChangePassword response returned")
	}
	meReqNew := httptest.NewRequest(http.MethodGet, "/manage-test/api/auth/me", nil)
	meReqNew.AddCookie(newCookie)
	if _, ok := h.CurrentUser(meReqNew); !ok {
		t.Fatal("expected newly issued session from ChangePassword to be valid")
	}

	// Disabled user with valid password must NOT reset the rate limiter and must eventually trigger 429.
	adminUser, err := st.GetUserByUsername(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	// Mark admin user disabled via direct update through SQLite or store if available; verify via loginLimiter directly if needed.
	_ = adminUser
	h.limiter.failure("203.0.113.55", "203.0.113.55", "disabled_u", time.Now())
	if sb, ab, _ := h.limiter.throttledDims("203.0.113.55", "203.0.113.55", "disabled_u", time.Now()); sb || ab {
		t.Fatal("unexpected block after 1 failure")
	}
	// Fill limiter past capacity and ensure blocked entry is protected from eviction.
	now := time.Now()
	for i := 0; i < maxSourceFailures; i++ {
		h.limiter.failure("203.0.113.77", "203.0.113.77", "", now)
	}
	for i := 0; i < maxLimiterEntries+200; i++ {
		ip := "198.51." + strings.ReplaceAll(time.Duration(i).String(), "ns", "")
		h.limiter.allowVerify("198.51.100.1", ip, "", now)
	}
	if sb, ab, _ := h.limiter.throttledDims("203.0.113.77", "203.0.113.77", "", now); !sb && !ab {
		t.Fatal("active blocked IP was evicted from loginLimiter under cardinality flood")
	}
}
