package auth

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAuthLoopbackBehindProxyRateLimitedAndVerifyScopedPerIP(t *testing.T) {
	h, _, user, pass := newAuthTestEnv(t)

	// 1. Loopback RemoteAddr with X-Forwarded-For must NOT bypass login rate limiting.
	got429 := false
	for i := 0; i < 35; i++ {
		req := httptest.NewRequest(http.MethodPost, "/manage-test/api/auth/login",
			strings.NewReader(`{"username":"wrong-user","password":"wrong-password"}`))
		req.RemoteAddr = "127.0.0.1:54321"
		req.Header.Set("X-Forwarded-For", "203.0.113.55")
		rec := httptest.NewRecorder()
		h.Login(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Fatal("expected loopback request with X-Forwarded-For to hit rate limit (429)")
	}

	// 2. Per-username verify throttling from attacker IP A must NOT lock out legitimate admin on IP B.
	for i := 0; i < 12; i++ {
		rec := doLogin(h, "198.51.100.11:4000", `{"username":"`+user+`","password":"bad-password"}`, true)
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("unexpected status from attacker IP: %d", rec.Code)
		}
	}
	legit := doLogin(h, "198.51.100.99:5000", `{"username":"`+user+`","password":"`+pass+`"}`, true)
	if legit.Code != http.StatusOK {
		t.Fatalf("legitimate admin from separate IP was locked out: status=%d body=%s", legit.Code, legit.Body.String())
	}

	// 3. Distributed multi-IP spraying still hits the global per-account verification ceiling.
	now := time.Now()
	lim := newLoginLimiter()
	blockedGlobal := false
	for i := 0; i < maxVerifyPerAccountGlobalWindow+5; i++ {
		ip := fmt.Sprintf("198.51.%d.%d", i/250, (i%250)+1)
		if ok, _ := lim.allowVerify(ip, ip, "admin", now); !ok {
			blockedGlobal = true
			break
		}
	}
	if !blockedGlobal {
		t.Fatal("expected distributed multi-IP requests to hit global per-account verify limit")
	}
}
