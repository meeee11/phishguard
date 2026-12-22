package auth

import (
	"context"
	"crypto/sha256"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/auth"
	"fishtool/internal/doctime"
	"fishtool/internal/logutil"
	"fishtool/internal/ratelimit"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/msg"
)

const (
	SessionCookieName         = "fishtool_session"
	sessionTTL                = 12 * time.Hour
	sessionCleanupInterval    = time.Hour
	sessionCleanupGrace       = 24 * time.Hour
	sessionCleanupBatch       = 1000
	sessionCleanupMaxBatches  = 10
	sessionCacheTTL           = 30 * time.Second
	sessionCacheMaxEntries    = 256
	sessionCacheShards        = 16
	loginAttemptWindow        = 5 * time.Minute
	accountBlockDuration      = 15 * time.Minute
	sourceBlockDuration       = time.Minute
	maxSourceFailures         = 5
	maxAccountFailures        = 20
	maxVerifyPerSourceWindow  = 50
	maxVerifyPerAccountWindow = 30
	verifyConcurrency         = 4
	verifyAcquireTimeout      = 500 * time.Millisecond
	maxLimiterEntries         = 4096
)

type (
	RetentionPolicy struct {
		AutoCleanup      bool `json:"auto_cleanup"`
		AuditLogDays     int  `json:"audit_log_days"`
		VisitLogDays     int  `json:"visit_log_days"`
		EventArchiveDays int  `json:"event_archive_days"`
		NotificationDays int  `json:"notification_days"`
	}
	RetentionRunResult struct {
		SessionsDeleted      int64 `json:"sessions_deleted"`
		NotificationsDeleted int64 `json:"notifications_deleted"`
		AuditLogsDeleted     int64 `json:"audit_logs_deleted"`
		VisitLogsDeleted     int64 `json:"visit_logs_deleted"`
		EventsArchived       int64 `json:"events_archived"`
	}
	Handler struct {
		store            store.Store
		adminPath        string
		limiter          *loginLimiter
		sessions         *sessionCache
		verifySlots      chan struct{}
		retentionMu      sync.RWMutex
		retention        RetentionPolicy
		cleanupWG        sync.WaitGroup
		onSessionRevoked func(userID, rawToken string)
	}
)

func DefaultRetentionPolicy() RetentionPolicy {
	return RetentionPolicy{AutoCleanup: false, AuditLogDays: 365, VisitLogDays: 180, EventArchiveDays: 90, NotificationDays: 30}
}

func New(st store.Store, adminPath string) *Handler {
	return &Handler{
		store: st, adminPath: adminPath, limiter: newLoginLimiter(),
		sessions: &sessionCache{}, verifySlots: make(chan struct{}, verifyConcurrency),
	}
}

func (h *Handler) SetOnSessionRevoked(fn func(userID, rawToken string)) {
	if h != nil {
		h.onSessionRevoked = fn
	}
}

func (h *Handler) SetRetentionPolicy(p RetentionPolicy) {
	if h != nil {
		h.retentionMu.Lock()
		h.retention = p
		h.retentionMu.Unlock()
	}
}

func (h *Handler) RetentionPolicy() RetentionPolicy {
	def := DefaultRetentionPolicy()
	if h == nil {
		return def
	}
	h.retentionMu.RLock()
	p := h.retention
	h.retentionMu.RUnlock()
	for _, kv := range [4][2]*int{{&p.AuditLogDays, &def.AuditLogDays}, {&p.VisitLogDays, &def.VisitLogDays}, {&p.EventArchiveDays, &def.EventArchiveDays}, {&p.NotificationDays, &def.NotificationDays}} {
		if *kv[0] <= 0 {
			*kv[0] = *kv[1]
		}
	}
	return p
}

func (h *Handler) WaitCleanup() {
	if h != nil {
		h.cleanupWG.Wait()
	}
}

func (h *Handler) acquireVerifySlot(ctx context.Context) bool {
	timer := time.NewTimer(verifyAcquireTimeout)
	defer timer.Stop()
	select {
	case h.verifySlots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	case <-timer.C:
		return false
	}
}

func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		if !sameOrigin(r) {
			response.WriteAppError(w, r, apperr.NewForbiddenKey(msg.M("auth.csrf_rejected", nil)))
			return
		}
		if h.store == nil {
			crud.Fail(apperr.NewServiceUnavailableKey(msg.M("error.not_configured", nil)))
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		req := crud.MustDecode[struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}](r)
		ip, ipKey, username := shared.ClientIP(r), shared.ClientIPKey(r), strings.ToLower(strings.TrimSpace(req.Username))
		limIP := rateLimitRawIP(r, ip)
		now := time.Now()
		// Enforce source-IP lockout BEFORE password verification to block online brute-force,
		// while preserving account availability for a legitimate admin on another IP.
		if srcBlocked, _, retryAfter := h.limiter.throttledDims(limIP, ipKey, username, now); srcBlocked {
			_ = h.store.WriteAudit(r.Context(), "", "auth_login_locked", "user", "", "{}", ip, r.UserAgent())
			writeLoginThrottled(w, r, retryAfter)
			return
		}
		if ok, retryAfter := h.limiter.allowVerify(limIP, ipKey, username, now); !ok {
			_ = h.store.WriteAudit(r.Context(), "", "auth_login_verify_rate", "user", "", "{}", ip, r.UserAgent())
			writeLoginThrottled(w, r, retryAfter)
			return
		}
		user, lookupErr := h.store.GetUserByUsername(r.Context(), req.Username)
		if !h.acquireVerifySlot(r.Context()) {
			_ = h.store.WriteAudit(r.Context(), "", "auth_login_verify_busy", "user", "", "{}", ip, r.UserAgent())
			writeLoginThrottled(w, r, verifyAcquireTimeout)
			return
		}
		verified := false
		if lookupErr != nil {
			auth.VerifyDummyPassword(req.Password)
		} else {
			verified = auth.VerifyPassword(req.Password, user.PasswordHash)
		}
		<-h.verifySlots
		if !verified {
			h.rejectLogin(w, r, ip, ipKey, username, "auth_login_failed")
			return
		}
		if user.Status != "active" {
			h.rejectLogin(w, r, ip, ipKey, username, "auth_login_disabled")
			return
		}
		h.limiter.success(ipKey, username)
		h.issueSession(w, r, user, "auth_login")
	})
}

func (h *Handler) rejectLogin(w http.ResponseWriter, r *http.Request, ip, ipKey, username, auditAction string) {
	now := time.Now()
	limIP := rateLimitRawIP(r, ip)
	_ = h.store.WriteAudit(r.Context(), "", auditAction, "user", "", "{}", ip, r.UserAgent())
	srcBlocked, acctBlocked, retryAfter := h.limiter.throttledDims(limIP, ipKey, username, now)
	h.limiter.failureExcluding(limIP, ipKey, username, now, srcBlocked, acctBlocked)
	if srcBlocked || acctBlocked {
		writeLoginThrottled(w, r, retryAfter)
		return
	}
	response.WriteAppError(w, r, apperr.NewUnauthorizedKey(msg.M("auth.invalid_credentials", nil)))
}

func (h *Handler) issueSession(w http.ResponseWriter, r *http.Request, user store.User, auditAction string) store.Session {
	token, session, err := h.store.CreateSession(r.Context(), user.ID, sessionTTL)
	if err != nil {
		crud.Internal(w, r, "session failed", err)
		return store.Session{}
	}
	h.writeIssuedSession(w, r, user, auditAction, token, session)
	return session
}

func (h *Handler) writeIssuedSession(w http.ResponseWriter, r *http.Request, user store.User, auditAction, token string, session store.Session) {
	expiresAt := time.Now().Add(sessionTTL)
	if session.ExpiresAt.Valid() {
		expiresAt = session.ExpiresAt.Time
	}
	cookie := SessionCookie(token, expiresAt, h.adminPath)
	cookie.Secure = shared.RequestIsTLS(r)
	http.SetCookie(w, cookie)
	_ = h.store.WriteAudit(r.Context(), user.ID, auditAction, "user", user.ID, "{}", shared.ClientIP(r), r.UserAgent())
	response.WriteJSON(w, http.StatusOK, dto.LoginResponse{
		User: dto.AuthUserSummary{ID: user.ID, Username: user.Username}, ExpiresAt: session.ExpiresAt,
	})
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		response.WriteAppError(w, r, apperr.NewForbiddenKey(msg.M("auth.csrf_rejected", nil)))
		return
	}
	token, ok := SessionToken(r)
	if !ok {
		response.WriteUnauthorized(w, r)
		return
	}
	if h.store != nil {
		_ = h.store.RevokeSessionByToken(r.Context(), token)
		h.sessions.drop(token)
	}
	if h.onSessionRevoked != nil {
		h.onSessionRevoked("", token)
	}
	cookie := ExpiredSessionCookie(h.adminPath)
	cookie.Secure = shared.RequestIsTLS(r)
	http.SetCookie(w, cookie)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	user, exp, ok := h.currentUserWithExpiry(r)
	if !ok {
		response.WriteUnauthorized(w, r)
		return
	}
	var expiresAt doctime.Instant
	if !exp.IsZero() {
		expiresAt = doctime.New(exp)
	}
	response.WriteJSON(w, http.StatusOK, dto.AuthMeResponse{User: dto.AuthUserSummary{ID: user.ID, Username: user.Username}, ExpiresAt: expiresAt})
}

func (h *Handler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		user, ok := h.CurrentUser(r)
		if !ok {
			response.WriteUnauthorized(w, r)
			return
		}
		req := crud.MustDecode[dto.ChangePasswordRequest](r)
		crud.ReqVal(req.CurrentPassword != "", "auth.current_password_wrong")
		crud.ReqVal(len(req.NewPassword) >= 8, "auth.password_min_length")
		crud.ReqVal(len(req.NewPassword) <= 128, "auth.password_max_length")
		crud.ReqVal(req.NewPassword != req.CurrentPassword, "auth.password_same")
		fresh, err := h.store.GetUserByID(r.Context(), user.ID)
		crud.CheckInt(err, "load user failed")
		ip, ipKey, uname := shared.ClientIP(r), shared.ClientIPKey(r), strings.ToLower(strings.TrimSpace(fresh.Username))
		limIP := rateLimitRawIP(r, ip)
		now := time.Now()
		if srcBlocked, _, retryAfter := h.limiter.throttledDims(limIP, ipKey, uname, now); srcBlocked {
			writeLoginThrottled(w, r, retryAfter)
			return
		}
		if ok, retryAfter := h.limiter.allowVerify(limIP, ipKey, uname, now); !ok {
			writeLoginThrottled(w, r, retryAfter)
			return
		}
		if !h.acquireVerifySlot(r.Context()) {
			if r.Context().Err() == nil {
				writeLoginThrottled(w, r, 5*time.Second)
			}
			return
		}
		defer func() { <-h.verifySlots }()
		if !auth.VerifyPassword(req.CurrentPassword, fresh.PasswordHash) {
			h.limiter.failure(limIP, ipKey, uname, now)
			crud.Fail(apperr.NewValidationKey(msg.M("auth.current_password_wrong", nil)))
		}
		h.limiter.success(ipKey, uname)
		newHash, err := auth.HashPassword(req.NewPassword)
		crud.CheckInt(err, "hash password failed")
		crud.CheckInt(h.store.UpdateUserPassword(r.Context(), fresh.ID, newHash), "update password failed")
		revokeCtx, cancelRevoke := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		defer cancelRevoke()
		token, newSession, err := h.store.CreateSession(revokeCtx, fresh.ID, sessionTTL)
		if err != nil {
			if rerr := h.store.RevokeUserSessionsExcept(revokeCtx, fresh.ID, ""); rerr != nil {
				logutil.Warnf("auth: revoke all sessions after password change session error: %v", rerr)
			}
			h.sessions.dropAll()
			if h.onSessionRevoked != nil {
				h.onSessionRevoked(fresh.ID, "")
			}
			crud.CheckInt(err, "session failed")
		}
		if rerr := h.store.RevokeUserSessionsExcept(revokeCtx, fresh.ID, newSession.ID); rerr != nil {
			logutil.Warnf("auth: revoke other sessions after password change: %v", rerr)
		}
		// Flush session cache AFTER DB revocation and BEFORE writing HTTP response.
		h.sessions.dropAll()
		if h.onSessionRevoked != nil {
			h.onSessionRevoked(fresh.ID, "")
		}
		h.writeIssuedSession(w, r, fresh, "password_changed", token, newSession)
	})
}

func (h *Handler) CurrentUser(r *http.Request) (store.User, bool) {
	u, _, ok := h.currentUserWithExpiry(r)
	return u, ok
}

func (h *Handler) VerifyActiveSession(ctx context.Context, rawToken string) bool {
	if h == nil || h.store == nil || rawToken == "" {
		return false
	}
	session, err := h.store.GetActiveSessionByToken(ctx, rawToken)
	if err != nil {
		return false
	}
	user, err := h.store.GetUserByID(ctx, session.UserID)
	return err == nil && user.Status == "active"
}

func (h *Handler) currentUserWithExpiry(r *http.Request) (store.User, time.Time, bool) {
	if actor, ok := shared.InternalActorFromContext(r.Context()); ok {
		return actor, time.Now().Add(time.Minute), true
	}
	if h.store == nil {
		return store.User{}, time.Time{}, false
	}
	token, ok := SessionToken(r)
	if !ok {
		return store.User{}, time.Time{}, false
	}
	if user, exp, ok := h.sessions.getWithExpiry(token); ok {
		return user, exp, true
	}
	epoch := h.sessions.revokeEpoch.Load()
	session, err := h.store.GetActiveSessionByToken(r.Context(), token)
	if err != nil {
		return store.User{}, time.Time{}, false
	}
	user, err := h.store.GetUserByID(r.Context(), session.UserID)
	if err != nil || user.Status != "active" {
		return store.User{}, time.Time{}, false
	}
	exp := time.Now().Add(sessionCacheTTL)
	if session.ExpiresAt.Valid() {
		exp = session.ExpiresAt.Time
	}
	h.sessions.putIfEpoch(token, user, exp, epoch)
	return user, exp, true
}

func rateLimitRawIP(r *http.Request, ip string) string {
	if shared.IsTrustedProxyPeer(r) {
		return ""
	}
	return ip
}

// VerifyCurrentUserPassword verifies the currently authenticated user's password
// using the same rate limiter, PBKDF2 concurrency semaphore, and audit logging as Login.
func (h *Handler) VerifyCurrentUserPassword(r *http.Request, password string) (string, error) {
	if h == nil || h.store == nil {
		return "", apperr.NewServiceUnavailableKey(msg.M("error.not_configured", nil))
	}
	user, ok := h.CurrentUser(r)
	if !ok {
		return "", apperr.NewUnauthorizedKey(msg.M("error.unauthorized", nil))
	}
	fresh, err := h.store.GetUserByID(r.Context(), user.ID)
	if err != nil {
		return "", apperr.NewInternal("load user failed", err)
	}
	ip, ipKey, uname := shared.ClientIP(r), shared.ClientIPKey(r), strings.ToLower(strings.TrimSpace(fresh.Username))
	limIP := rateLimitRawIP(r, ip)
	now := time.Now()
	if srcBlocked, _, retryAfter := h.limiter.throttledDims(limIP, ipKey, uname, now); srcBlocked {
		_ = h.store.WriteAudit(r.Context(), fresh.ID, "auth_reauth_locked", "user", fresh.ID, "{}", ip, r.UserAgent())
		return "", apperr.NewTooManyRequestsKey(msg.M("auth.too_many_attempts", msg.Params{"seconds": max(int(retryAfter.Seconds()), 1)}))
	}
	if ok, retryAfter := h.limiter.allowVerify(limIP, ipKey, uname, now); !ok {
		_ = h.store.WriteAudit(r.Context(), fresh.ID, "auth_reauth_rate", "user", fresh.ID, "{}", ip, r.UserAgent())
		return "", apperr.NewTooManyRequestsKey(msg.M("auth.too_many_attempts", msg.Params{"seconds": max(int(retryAfter.Seconds()), 1)}))
	}
	if !h.acquireVerifySlot(r.Context()) {
		return "", apperr.NewTooManyRequestsKey(msg.M("auth.too_many_attempts", msg.Params{"seconds": 5}))
	}
	verified := auth.VerifyPassword(password, fresh.PasswordHash)
	<-h.verifySlots
	if !verified {
		h.limiter.failure(limIP, ipKey, uname, now)
		_ = h.store.WriteAudit(r.Context(), fresh.ID, "auth_reauth_failed", "user", fresh.ID, "{}", ip, r.UserAgent())
		return "", apperr.NewForbiddenKey(msg.M("updater.wrong_password", nil))
	}
	h.limiter.success(ipKey, uname)
	return fresh.Username, nil
}

func (h *Handler) RequireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if actor, ok := shared.InternalActorFromContext(r.Context()); ok {
			next(w, r.WithContext(shared.WithActor(r.Context(), actor)))
			return
		}
		user, exp, ok := h.currentUserWithExpiry(r)
		if !ok {
			response.WriteUnauthorized(w, r)
			return
		}
		if !sameOrigin(r) {
			response.WriteForbidden(w, r)
			return
		}
		ctx := shared.WithActor(r.Context(), user)
		if !exp.IsZero() {
			ctx = shared.WithSessionExpiry(ctx, exp)
		}
		next(w, r.WithContext(ctx))
	}
}

func sameOrigin(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" &&
		!strings.EqualFold(sfs, "same-origin") && !strings.EqualFold(sfs, "none") {
		return false
	}
	reqTLS := shared.RequestIsTLS(r)
	check := func(raw string) bool {
		if raw == "" {
			return true
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || u.User != nil {
			return false
		}
		sc := strings.ToLower(u.Scheme)
		return (sc == "http" || sc == "https") && (!reqTLS || sc == "https") && strings.EqualFold(u.Host, r.Host)
	}
	return check(r.Header.Get("Origin")) && check(r.Header.Get("Referer"))
}

func SessionCookie(token string, expiresAt time.Time, path string) *http.Cookie {
	return &http.Cookie{
		Name: SessionCookieName, Value: token, Path: path, Expires: expiresAt,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	}
}

func ExpiredSessionCookie(path string) *http.Cookie {
	c := SessionCookie("", time.Unix(0, 0).UTC(), path)
	c.MaxAge = -1
	return c
}

func SessionToken(r *http.Request) (string, bool) {
	for _, line := range r.Header["Cookie"] {
		for rest := line; rest != ""; {
			part, next, found := strings.Cut(rest, ";")
			rest = next
			if !found {
				rest = ""
			}
			k, v, ok := strings.Cut(strings.Trim(part, " \t"), "=")
			if !ok || strings.Trim(k, " \t") != SessionCookieName {
				continue
			}
			v = strings.Trim(v, " \t")
			if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
				v = v[1 : len(v)-1]
			}
			if v == "" {
				return "", false
			}
			for i := 0; i < len(v); i++ {
				if v[i] < 0x20 || v[i] == 0x7f {
					return "", false
				}
			}
			return v, true
		}
	}
	return "", false
}

func (h *Handler) StartSessionCleanupLoop(ctx context.Context) {
	if h == nil || h.store == nil {
		return
	}
	h.cleanupWG.Add(1)
	go func() {
		defer h.cleanupWG.Done()
		ticker := time.NewTicker(sessionCleanupInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = h.RunBackgroundMaintenanceTick(ctx)
			}
		}
	}()
}

// RunBackgroundMaintenanceTick cleans expired/revoked login auth sessions unconditionally,
// runs non-destructive SQLite planner/WAL maintenance, and only runs retention pruning/archiving
// of operational data when AutoCleanup is explicitly enabled.
func (h *Handler) RunBackgroundMaintenanceTick(ctx context.Context) RetentionRunResult {
	if h.RetentionPolicy().AutoCleanup {
		return h.RunRetentionNow(ctx)
	}
	res := RetentionRunResult{
		SessionsDeleted: h.drainBatched(ctx, h.store.DeleteStaleSessions, doctime.New(doctime.Now().Add(-sessionCleanupGrace))),
	}
	if vs, ok := h.store.(interface {
		IncrementalVacuum(context.Context, int) error
	}); ok {
		if err := vs.IncrementalVacuum(ctx, 200); err != nil {
			logutil.Warnf("sqlite periodic maintenance: %v", err)
		}
	}
	return res
}

func (h *Handler) drainBatched(ctx context.Context, fn func(context.Context, doctime.Instant, int) (int64, error), before doctime.Instant) int64 {
	var total int64
	for i := 0; i < sessionCleanupMaxBatches && ctx.Err() == nil; i++ {
		n, err := fn(ctx, before, sessionCleanupBatch)
		if err != nil || n <= 0 {
			break
		}
		total += n
		if n < sessionCleanupBatch {
			break
		}
	}
	return total
}

func (h *Handler) RunRetentionNow(ctx context.Context) RetentionRunResult {
	pol, now := h.RetentionPolicy(), doctime.Now()
	daysAgo := func(d int) doctime.Instant { return doctime.New(now.Add(-time.Duration(d) * 24 * time.Hour)) }
	res := RetentionRunResult{
		SessionsDeleted:      h.drainBatched(ctx, h.store.DeleteStaleSessions, doctime.New(now.Add(-sessionCleanupGrace))),
		NotificationsDeleted: h.drainBatched(ctx, h.store.PruneStaleNotifications, daysAgo(pol.NotificationDays)),
		AuditLogsDeleted:     h.drainBatched(ctx, h.store.PruneAuditLogs, daysAgo(pol.AuditLogDays)),
		VisitLogsDeleted:     h.drainBatched(ctx, h.store.PruneSiteVisitLogs, daysAgo(pol.VisitLogDays)),
	}
	if n, err := h.store.ArchiveEndedCampaignEvents(ctx, daysAgo(pol.EventArchiveDays)); err != nil {
		logutil.Warnf("archive ended campaign events: %v", err)
	} else if n > 0 {
		res.EventsArchived = n
		logutil.Infof("archived %d ended-campaign event(s) into campaign_events_archive", n)
	}
	if vs, ok := h.store.(interface {
		IncrementalVacuum(context.Context, int) error
	}); ok {
		if err := vs.IncrementalVacuum(ctx, 500); err != nil {
			logutil.Warnf("sqlite incremental vacuum: %v", err)
		}
	}
	return res
}

func writeLoginThrottled(w http.ResponseWriter, r *http.Request, retryAfter time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(retryAfter.Round(time.Second).Seconds()))))
	response.WriteAppError(w, r, apperr.NewTooManyRequestsKey(msg.M("auth.too_many_attempts", nil)))
}

// ── Lock-free Sharded Session Cache ────────────────────────────────────

type (
	sessionCacheEntry struct {
		user                  store.User
		sessionExpr, deadline time.Time
	}
	sessionShardMap map[[sha256.Size]byte]sessionCacheEntry
	sessionShard    struct {
		snap atomic.Pointer[sessionShardMap]
		mu   sync.Mutex
	}
	sessionCache struct {
		shards      [sessionCacheShards]sessionShard
		count       atomic.Int64
		revokeEpoch atomic.Uint64
	}
)

func sessionTokenHash(token string) [sha256.Size]byte {
	if len(token) <= 128 {
		var buf [128]byte
		return sha256.Sum256(buf[:copy(buf[:], token)])
	}
	h := sha256.New()
	_, _ = io.WriteString(h, token)
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return sum
}

func (c *sessionCache) shardFor(sum [sha256.Size]byte) *sessionShard {
	return &c.shards[sum[0]&(sessionCacheShards-1)]
}

func (c *sessionCache) getWithExpiry(token string) (store.User, time.Time, bool) {
	sum := sessionTokenHash(token)
	sh := c.shardFor(sum)
	snap := sh.snap.Load()
	if snap == nil {
		return store.User{}, time.Time{}, false
	}
	e, ok := (*snap)[sum]
	if !ok {
		return store.User{}, time.Time{}, false
	}
	if now := time.Now(); now.After(e.deadline) || now.After(e.sessionExpr) {
		c.deleteHash(sh, sum)
		return store.User{}, time.Time{}, false
	}
	return e.user, e.sessionExpr, true
}

func (c *sessionCache) ensureCap(now time.Time, limit int64) {
	if c.count.Load() >= limit {
		c.evictExpired(now)
		if c.count.Load() >= limit {
			c.dropAll()
		}
	}
}

func (c *sessionCache) put(token string, user store.User, sessionExpr time.Time) {
	c.putIfEpoch(token, user, sessionExpr, c.revokeEpoch.Load())
}

func (c *sessionCache) putIfEpoch(token string, user store.User, sessionExpr time.Time, expectedEpoch uint64) {
	if c.revokeEpoch.Load() != expectedEpoch {
		return
	}
	now, sum := time.Now(), sessionTokenHash(token)
	c.ensureCap(now, sessionCacheMaxEntries)
	sh := c.shardFor(sum)
	sh.mu.Lock()
	if c.revokeEpoch.Load() != expectedEpoch {
		sh.mu.Unlock()
		return
	}
	old, existed := sh.snap.Load(), false
	next := make(sessionShardMap, 1)
	if old != nil {
		next = make(sessionShardMap, len(*old)+1)
		for k, v := range *old {
			next[k] = v
		}
		_, existed = (*old)[sum]
	}
	next[sum] = sessionCacheEntry{user: user, sessionExpr: sessionExpr, deadline: now.Add(sessionCacheTTL)}
	sh.snap.Store(&next)
	sh.mu.Unlock()
	if !existed && c.count.Add(1) > sessionCacheMaxEntries {
		c.ensureCap(now, sessionCacheMaxEntries+1)
	}
}

func (c *sessionCache) deleteHash(sh *sessionShard, sum [sha256.Size]byte) {
	sh.mu.Lock()
	old := sh.snap.Load()
	if old == nil {
		sh.mu.Unlock()
		return
	}
	if _, ok := (*old)[sum]; !ok {
		sh.mu.Unlock()
		return
	}
	if len(*old) <= 1 {
		sh.snap.Store(nil)
	} else {
		next := make(sessionShardMap, len(*old)-1)
		for k, v := range *old {
			if k != sum {
				next[k] = v
			}
		}
		sh.snap.Store(&next)
	}
	sh.mu.Unlock()
	c.count.Add(-1)
}

func (c *sessionCache) evictExpired(now time.Time) {
	var removed int64
	for i := range c.shards {
		sh := &c.shards[i]
		sh.mu.Lock()
		if old := sh.snap.Load(); old != nil && len(*old) > 0 {
			next := make(sessionShardMap, len(*old))
			for k, v := range *old {
				if !now.After(v.deadline) && !now.After(v.sessionExpr) {
					next[k] = v
				}
			}
			if diff := len(*old) - len(next); diff > 0 {
				if len(next) == 0 {
					sh.snap.Store(nil)
				} else {
					sh.snap.Store(&next)
				}
				removed += int64(diff)
			}
		}
		sh.mu.Unlock()
	}
	if removed > 0 {
		c.count.Add(-removed)
	}
}

func (c *sessionCache) drop(token string) {
	c.revokeEpoch.Add(1)
	sum := sessionTokenHash(token)
	c.deleteHash(c.shardFor(sum), sum)
}

func (c *sessionCache) dropAll() {
	c.revokeEpoch.Add(1)
	var removed int64
	for i := range c.shards {
		sh := &c.shards[i]
		sh.mu.Lock()
		if old := sh.snap.Load(); old != nil {
			removed += int64(len(*old))
			sh.snap.Store(nil)
		}
		sh.mu.Unlock()
	}
	if removed > 0 {
		c.count.Add(-removed)
	}
}

func (c *sessionCache) len() int { return int(c.count.Load()) }

// ── Login Rate Limiter ─────────────────────────────────────────────────

type loginLimiter struct {
	mu       sync.Mutex
	attempts *ratelimit.Map[*ratelimit.FixedWindow]
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{attempts: ratelimit.NewMap[*ratelimit.FixedWindow](maxLimiterEntries)}
}

func isLoopback(ip string) bool {
	p := net.ParseIP(strings.TrimSpace(ip))
	return p != nil && p.IsLoopback()
}

func (l *loginLimiter) getOrNewLocked(key string) *ratelimit.FixedWindow {
	st, ok := l.attempts.Get(key)
	if !ok {
		st = &ratelimit.FixedWindow{}
		l.attempts.Put(key, st)
	}
	return st
}

func (l *loginLimiter) evictLocked(now time.Time) {
	l.attempts.Evict(
		func(w *ratelimit.FixedWindow) bool {
			return !w.Blocked(now) && now.Sub(w.LastSeen) > accountBlockDuration+loginAttemptWindow
		},
		func(w *ratelimit.FixedWindow) bool {
			return w.Blocked(now) || (!w.WindowStart.IsZero() && !w.WindowExpired(now, loginAttemptWindow) && w.Count >= maxVerifyPerAccountWindow)
		},
	)
}

func (l *loginLimiter) failure(rawIP, ipKey, username string, now time.Time) {
	l.failureExcluding(rawIP, ipKey, username, now, false, false)
}

func (l *loginLimiter) success(ip, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.attempts.Delete("ip:" + ip)
	if username != "" {
		l.attempts.Delete("user:" + username)
	}
}

func (l *loginLimiter) throttledDims(rawIP, ipKey, username string, now time.Time) (srcBlocked, acctBlocked bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	check := func(key string) bool {
		st, ok := l.attempts.Get(key)
		if !ok {
			return false
		}
		st.LastSeen = now
		if st.Blocked(now) {
			retryAfter = max(retryAfter, st.BlockedUntil.Sub(now))
			return true
		}
		if st.WindowExpired(now, loginAttemptWindow) {
			l.attempts.Delete(key)
		}
		return false
	}
	if !isLoopback(rawIP) {
		srcBlocked = check("ip:" + ipKey)
	}
	if username != "" {
		acctBlocked = check("user:" + username)
	}
	return srcBlocked, acctBlocked, retryAfter
}

func (l *loginLimiter) throttled(rawIP, ipKey, username string, now time.Time) (bool, time.Duration) {
	sb, ab, ra := l.throttledDims(rawIP, ipKey, username, now)
	return sb || ab, ra
}

func (l *loginLimiter) failureExcluding(rawIP, ipKey, username string, now time.Time, skipSource, skipAccount bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	bump := func(key string, limit int, dur time.Duration) {
		if st := l.getOrNewLocked(key); st.Bump(now, loginAttemptWindow) >= limit {
			st.Block(now, dur)
		}
	}
	if !skipSource && !isLoopback(rawIP) {
		bump("ip:"+ipKey, maxSourceFailures, sourceBlockDuration)
	}
	if !skipAccount && username != "" {
		bump("user:"+username, maxAccountFailures, accountBlockDuration)
	}
	l.evictLocked(now)
}

func (l *loginLimiter) allowVerify(rawIP, ipKey, username string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	blocked, retryAfter := false, time.Duration(0)
	count := func(key string, limit int) {
		st := l.getOrNewLocked(key)
		if st.Bump(now, loginAttemptWindow) > limit {
			blocked = true
			retryAfter = max(retryAfter, loginAttemptWindow-now.Sub(st.WindowStart))
		}
	}
	if !isLoopback(rawIP) {
		count("vrf-ip:"+ipKey, maxVerifyPerSourceWindow)
	}
	if username != "" {
		count("vrf-user:"+username, maxVerifyPerAccountWindow)
	}
	l.evictLocked(now)
	return !blocked, retryAfter
}
