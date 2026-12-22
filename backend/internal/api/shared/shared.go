package shared

import (
	"context"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fishtool/internal/api/response"
	"fishtool/internal/logutil"
	"fishtool/internal/service/events"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/msg"
	"fishtool/pkg/proxytrust"
)

const (
	MaxBatchSize               = 500
	maxPage                    = 1_000_000
	ExportPageSize             = 1000
	exportRequestsPerMinute    = 5
	exportMaxConcurrent        = 2
	exportBucketIdle           = 10 * time.Minute
	exportGCInterval           = 5 * time.Minute
	exportMaxBuckets           = 4096
	TrustedProxiesFromFlag     = "flag"
	TrustedProxiesFromSettings = "settings"
	TrustedProxiesFromDefault  = "default"
)

type (
	actorContextKey         struct{}
	internalActorContextKey struct{}
	mcpProvenanceContextKey struct{}
	mcpPolicyContextKey     struct{}
	trustLoopbackCFKey      struct{}
	trustCFPeerKey          struct{}
	sessionExpiryContextKey struct{}
)

type MCPPolicy struct {
	Active          bool
	AllowSending    bool
	ReadOnly        bool
	AllowedGroups   []string
	ExpectedPattern string
}

func WithActor(ctx context.Context, user store.User) context.Context {
	return context.WithValue(ctx, actorContextKey{}, user)
}
func ActorFromContext(ctx context.Context) (store.User, bool) {
	u, ok := ctx.Value(actorContextKey{}).(store.User)
	return u, ok
}
func WithInternalActor(ctx context.Context, user store.User) context.Context {
	return context.WithValue(ctx, internalActorContextKey{}, user)
}
func InternalActorFromContext(ctx context.Context) (store.User, bool) {
	u, ok := ctx.Value(internalActorContextKey{}).(store.User)
	return u, ok
}
func WithMCPPolicy(ctx context.Context, p MCPPolicy) context.Context {
	p.Active = true
	return context.WithValue(ctx, mcpPolicyContextKey{}, p)
}
func MCPPolicyFromContext(ctx context.Context) MCPPolicy {
	p, _ := ctx.Value(mcpPolicyContextKey{}).(MCPPolicy)
	return p
}
func MCPDisallowSending(ctx context.Context) bool {
	p := MCPPolicyFromContext(ctx)
	return p.Active && !p.AllowSending
}
func WithMCPProvenance(ctx context.Context, tokenLabel string) context.Context {
	return context.WithValue(ctx, mcpProvenanceContextKey{}, tokenLabel)
}
func MCPProvenanceFromContext(ctx context.Context) string {
	s, _ := ctx.Value(mcpProvenanceContextKey{}).(string)
	return s
}
func WithTrustLoopbackCF(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), trustLoopbackCFKey{}, true))
}
func WithTrustTunnelCF(r *http.Request, bindAddr string) *http.Request {
	ctx := context.WithValue(r.Context(), trustLoopbackCFKey{}, true)
	if addr, err := netip.ParseAddr(strings.TrimSpace(bindAddr)); err == nil {
		addr = addr.Unmap()
		if !addr.IsUnspecified() && !addr.IsLoopback() {
			ctx = context.WithValue(ctx, trustCFPeerKey{}, addr)
		}
	}
	return r.WithContext(ctx)
}
func WithSessionExpiry(ctx context.Context, exp time.Time) context.Context {
	return context.WithValue(ctx, sessionExpiryContextKey{}, exp)
}
func SessionExpiryFromContext(ctx context.Context) (time.Time, bool) {
	t, ok := ctx.Value(sessionExpiryContextKey{}).(time.Time)
	return t, ok && !t.IsZero()
}

var (
	trustedProxies          atomic.Pointer[proxytrust.Trusted]
	trustedProxiesFlagSpec  atomic.Value
	trustedProxiesStoredSet atomic.Value
	trustedProxiesSpec      atomic.Value
	trustedProxiesOrigin    atomic.Value
	warnedForwardedHeader   sync.Once
	loopbackTrusted, _      = proxytrust.Parse("127.0.0.1,::1")
	DefaultExportGuard      = NewExportGuard(exportRequestsPerMinute, exportMaxConcurrent)
)

func applyTrustedProxies(spec, origin string) error {
	parsed, err := proxytrust.Parse(spec)
	if err != nil {
		return err
	}
	trustedProxies.Store(&parsed)
	trustedProxiesSpec.Store(spec)
	trustedProxiesOrigin.Store(origin)
	return nil
}

func SetTrustedProxies(spec string) error {
	if err := applyTrustedProxies(spec, TrustedProxiesFromFlag); err != nil {
		return err
	}
	trustedProxiesFlagSpec.Store(spec)
	return nil
}

func SetTrustedProxiesFromSettings(spec string) error {
	if err := applyTrustedProxies(spec, TrustedProxiesFromSettings); err != nil {
		return err
	}
	trustedProxiesStoredSet.Store(true)
	return nil
}

func ResetTrustedProxiesToDefault()        { _ = applyTrustedProxies("", TrustedProxiesFromDefault) }
func TrustedProxiesSpec() string           { s, _ := trustedProxiesSpec.Load().(string); return s }
func TrustedProxiesFlag() string           { s, _ := trustedProxiesFlagSpec.Load().(string); return s }
func TrustedProxiesStored() bool           { b, _ := trustedProxiesStoredSet.Load().(bool); return b }
func MarkTrustedProxiesStored(stored bool) { trustedProxiesStoredSet.Store(stored) }
func TrustedProxiesOrigin() string {
	if origin, _ := trustedProxiesOrigin.Load().(string); origin != "" {
		return origin
	}
	return TrustedProxiesFromDefault
}
func TrustedProxiesConfigured() bool { p := trustedProxies.Load(); return p != nil && !p.Empty() }

func IsTrustedProxyPeer(r *http.Request) bool {
	if r == nil {
		return false
	}
	p := trustedProxies.Load()
	if p == nil || p.Empty() {
		return false
	}
	peer, err := netip.ParseAddr(PeerIP(r))
	if err != nil {
		return false
	}
	return p.Contains(peer.Unmap())
}

func peerTrustedForTunnelCF(r *http.Request, peer netip.Addr) bool {
	if r == nil {
		return false
	}
	if ok, _ := r.Context().Value(trustLoopbackCFKey{}).(bool); !ok {
		return false
	}
	if peer.IsLoopback() {
		return true
	}
	extra, ok := r.Context().Value(trustCFPeerKey{}).(netip.Addr)
	return ok && extra == peer
}

func ClientIP(r *http.Request) string {
	if r != nil {
		if peer, err := netip.ParseAddr(PeerIP(r)); err == nil {
			peer = peer.Unmap()
			if peerTrustedForTunnelCF(r, peer) {
				if peer.IsLoopback() {
					return loopbackTrusted.ClientIPWithCF(r.RemoteAddr, r.Header)
				}
				if pt, err := proxytrust.Parse(peer.String()); err == nil {
					return pt.ClientIPWithCF(r.RemoteAddr, r.Header)
				}
			}
		}
	}
	if !TrustedProxiesConfigured() && r.Header.Get("X-Forwarded-For") != "" {
		warnedForwardedHeader.Do(func() {
			logutil.Warnf("X-Forwarded-For present (socket peer %s) but no trusted proxy is configured; using socket peer.", PeerIP(r))
		})
	}
	if p := trustedProxies.Load(); p != nil {
		return p.ClientIP(r.RemoteAddr, r.Header)
	}
	return (proxytrust.Trusted{}).ClientIP(r.RemoteAddr, r.Header)
}

func ClientIPKey(r *http.Request) string { return IPKey(ClientIP(r)) }
func IPKey(ip string) string {
	if addr, err := netip.ParseAddr(ip); err == nil {
		return proxytrust.RateLimitKey(addr)
	}
	return ip
}
func PeerIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
func RequestIsTLS(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		return false
	}
	peer, err := netip.ParseAddr(PeerIP(r))
	if err != nil {
		return false
	}
	peer = peer.Unmap()
	if peerTrustedForTunnelCF(r, peer) {
		return true
	}
	if p := trustedProxies.Load(); p != nil && p.Contains(peer) {
		return true
	}
	return false
}

// ── Audit & Diff ───────────────────────────────────────────────────────

type auditStore interface {
	GetActiveSessionByToken(ctx context.Context, token string) (store.Session, error)
	GetUserByID(ctx context.Context, id string) (store.User, error)
	WriteAudit(ctx context.Context, actorUserID, action, resourceType, resourceID, metadataJSON, ip, userAgent string) error
}

type AuditLogger struct {
	store  auditStore
	broker *events.Broker
}

type AuditFn func(r *http.Request, action, resourceType, resourceID, metadataJSON string)

func NewAuditLogger(st auditStore) *AuditLogger { return &AuditLogger{store: st} }
func (a *AuditLogger) SetBroker(b *events.Broker) {
	if a != nil {
		a.broker = b
	}
}

func (a *AuditLogger) Write(r *http.Request, action, resourceType, resourceID, metadataJSON string) {
	if a == nil || a.store == nil {
		return
	}
	actorID := a.currentUserID(r)
	if label := MCPProvenanceFromContext(r.Context()); label != "" {
		actorID += " via mcp:" + label
	}
	if err := a.store.WriteAudit(r.Context(), actorID, action, resourceType, resourceID, metadataJSON, ClientIP(r), r.UserAgent()); err != nil {
		logutil.Errorf("write audit log %s %s/%s: %v", action, resourceType, resourceID, err)
		return
	}
	if a.broker != nil {
		a.broker.Publish(events.Event{Topic: events.TopicAudit, Type: events.TypeAuditNew})
	}
}

func (a *AuditLogger) currentUserID(r *http.Request) string {
	if user, ok := ActorFromContext(r.Context()); ok {
		return user.ID
	}
	cookie, err := r.Cookie("fishtool_session")
	if err != nil || cookie.Value == "" {
		return ""
	}
	session, err := a.store.GetActiveSessionByToken(r.Context(), cookie.Value)
	if err != nil {
		return ""
	}
	if user, err := a.store.GetUserByID(r.Context(), session.UserID); err == nil && user.Status == "active" {
		return user.ID
	}
	return ""
}

type AuditChange struct {
	Field  string `json:"field"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

func maskPresent(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
		return ""
	}
	return "***"
}

func AuditChangeDiff(name string, before, after map[string]any) string {
	keys := make(map[string]struct{}, len(before)+len(after))
	for k := range before {
		keys[k] = struct{}{}
	}
	for k := range after {
		keys[k] = struct{}{}
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	changes := make([]AuditChange, 0)
	for _, k := range sorted {
		bv, av := before[k], after[k]
		if reflect.DeepEqual(bv, av) {
			continue
		}
		lk := strings.ToLower(strings.TrimSpace(k))
		for _, tok := range []string{"password", "secret", "token", "private_key", "api_key", "apikey", "passphrase"} {
			if strings.Contains(lk, tok) {
				bv, av = maskPresent(bv), maskPresent(av)
				break
			}
		}
		changes = append(changes, AuditChange{Field: k, Before: bv, After: av})
	}
	payload := map[string]any{}
	if strings.TrimSpace(name) != "" {
		payload["name"] = name
	}
	if len(changes) > 0 {
		payload["changes"] = changes
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func AuditJSONDiff(name, beforeJSON, afterJSON string) string {
	parse := func(s string) map[string]any {
		m := map[string]any{}
		if strings.TrimSpace(s) != "" {
			_ = json.Unmarshal([]byte(s), &m)
		}
		return m
	}
	return AuditChangeDiff(name, parse(beforeJSON), parse(afterJSON))
}

// ── Pagination, Batch, & Export Guard ──────────────────────────────────

func NormalizeBatchIDs(ids []string, max int) []string {
	if max <= 0 {
		max = MaxBatchSize
	}
	seen, out := make(map[string]struct{}, len(ids)), make([]string, 0, len(ids))
	for _, raw := range ids {
		if id := strings.TrimSpace(raw); id != "" {
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				out = append(out, id)
				if len(out) >= max {
					break
				}
			}
		}
	}
	return out
}

func SortContext(r *http.Request) context.Context {
	q := r.URL.Query()
	return store.WithSort(r.Context(), q.Get("sort_by"), q.Get("sort_dir"))
}

func PageParams(r *http.Request) (page, pageSize int) {
	q := r.URL.Query()
	page, _ = strconv.Atoi(q.Get("page"))
	pageSize, _ = strconv.Atoi(q.Get("page_size"))
	if page < 1 {
		page = 1
	} else if page > maxPage {
		page = maxPage
	}
	if pageSize < 1 {
		pageSize = 20
	} else if pageSize > 100 {
		pageSize = 100
	}
	return
}

func BoolParam(r *http.Request, key string, fallback bool) bool {
	switch strings.TrimSpace(strings.ToLower(r.URL.Query().Get(key))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

type (
	ipBucket struct {
		tokens float64
		last   time.Time
	}
	ExportGuard struct {
		mu          sync.Mutex
		buckets     map[string]*ipBucket
		rate, burst float64
		lastGC      time.Time
		sem         chan struct{}
	}
)

func NewExportGuard(requestsPerMinute, maxConcurrent int) *ExportGuard {
	return &ExportGuard{
		buckets: make(map[string]*ipBucket), rate: float64(requestsPerMinute) / 60.0,
		burst: float64(requestsPerMinute), lastGC: time.Now(), sem: make(chan struct{}, maxConcurrent),
	}
}

func (g *ExportGuard) allow(key string) bool {
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	sweep := func() {
		for k, b := range g.buckets {
			if now.Sub(b.last) > exportBucketIdle {
				delete(g.buckets, k)
			}
		}
	}
	if now.Sub(g.lastGC) > exportGCInterval {
		sweep()
		g.lastGC = now
	}
	b := g.buckets[key]
	if b == nil {
		if len(g.buckets) >= exportMaxBuckets {
			sweep()
		}
		if len(g.buckets) >= exportMaxBuckets {
			var oldestKey string
			var oldest time.Time
			first := true
			for k, v := range g.buckets {
				if first || v.last.Before(oldest) {
					oldestKey, oldest, first = k, v.last, false
				}
			}
			if !first {
				delete(g.buckets, oldestKey)
			}
		}
		b = &ipBucket{tokens: g.burst, last: now}
		g.buckets[key] = b
	} else {
		b.tokens, b.last = math.Min(g.burst, b.tokens+now.Sub(b.last).Seconds()*g.rate), now
	}
	if b.tokens >= 1 {
		b.tokens--
		return true
	}
	return false
}

func ForEachPage[T any](fetch func(page int) ([]T, int, error), fn func([]T) error) error {
	for page := 1; ; page++ {
		rows, _, err := fetch(page)
		if err != nil || len(rows) == 0 {
			return err
		}
		if err := fn(rows); err != nil {
			return err
		}
		if len(rows) < ExportPageSize {
			return nil
		}
	}
}

// RunInReadSnapshot executes fn inside a read-only database snapshot transaction
// when the store supports ReadTxRunner, preventing concurrent inserts/deletes
// from duplicating, skipping, or truncating rows across multi-page exports.
func RunInReadSnapshot(ctx context.Context, st any, fn func(ctx context.Context) error) error {
	if rtx, ok := st.(store.ReadTxRunner); ok {
		return rtx.RunInReadTx(ctx, fn)
	}
	return fn(ctx)
}

func (g *ExportGuard) BeginExport(w http.ResponseWriter, r *http.Request) (func(), bool) {
	if !g.allow(ClientIPKey(r)) {
		w.Header().Set("Retry-After", "60")
		response.WriteAppError(w, r, apperr.NewTooManyRequestsKey(msg.M("error.rate_limited", nil)))
		return nil, false
	}
	select {
	case g.sem <- struct{}{}:
		return func() { <-g.sem }, true
	default:
		w.Header().Set("Retry-After", "5")
		response.WriteAppError(w, r, apperr.NewServiceUnavailableKey(msg.M("error.export_busy", nil)))
		return nil, false
	}
}

func BeginExport(w http.ResponseWriter, r *http.Request) (func(), bool) {
	return DefaultExportGuard.BeginExport(w, r)
}
