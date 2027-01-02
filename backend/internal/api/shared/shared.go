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

	"phishguard/internal/api/response"
	"phishguard/internal/logutil"
	"phishguard/internal/ratelimit"
	"phishguard/internal/service/events"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
	"phishguard/pkg/msg"
	"phishguard/pkg/proxytrust"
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
	Active       bool
	AllowSending bool
}

func WithActor(ctx context.Context, user store.User) context.Context {
	return context.WithValue(ctx, actorContextKey{}, user)
}
func ActorFromContext(ctx context.Context) (store.User, bool) {
	u, ok := ctx.Value(actorContextKey{}).(store.User)
	return u, ok
}
func ActorName(ctx context.Context, fallback string) string {
	if u, ok := ActorFromContext(ctx); ok && strings.TrimSpace(u.Username) != "" {
		return strings.TrimSpace(u.Username)
	}
	if u, ok := InternalActorFromContext(ctx); ok && strings.TrimSpace(u.Username) != "" {
		return strings.TrimSpace(u.Username)
	}
	return fallback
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

type trustedProxyState struct {
	parsed    proxytrust.Trusted
	spec      string
	origin    string
	flagSpec  string
	storedSet bool
}

var (
	trustedProxyMu        sync.Mutex
	trustedProxies        atomic.Pointer[trustedProxyState]
	warnedForwardedHeader sync.Once
	loopbackTrusted, _    = proxytrust.Parse("127.0.0.1,::1")
	DefaultExportGuard    = NewExportGuard(exportRequestsPerMinute, exportMaxConcurrent)
)

func loadTrustedProxyState() trustedProxyState {
	if st := trustedProxies.Load(); st != nil {
		return *st
	}
	return trustedProxyState{origin: TrustedProxiesFromDefault}
}

func updateTrustedProxyState(fn func(*trustedProxyState) error) error {
	trustedProxyMu.Lock()
	defer trustedProxyMu.Unlock()
	next := loadTrustedProxyState()
	if err := fn(&next); err != nil {
		return err
	}
	trustedProxies.Store(&next)
	return nil
}

func SetTrustedProxies(spec string) error {
	return updateTrustedProxyState(func(st *trustedProxyState) error {
		parsed, err := proxytrust.Parse(spec)
		if err != nil {
			return err
		}
		st.parsed, st.spec, st.origin, st.flagSpec = parsed, spec, TrustedProxiesFromFlag, spec
		return nil
	})
}

func SetTrustedProxiesFromSettings(spec string) error {
	return updateTrustedProxyState(func(st *trustedProxyState) error {
		parsed, err := proxytrust.Parse(spec)
		if err != nil {
			return err
		}
		st.parsed, st.spec, st.origin, st.storedSet = parsed, spec, TrustedProxiesFromSettings, true
		return nil
	})
}

func ResetTrustedProxiesToDefault() {
	_ = updateTrustedProxyState(func(st *trustedProxyState) error {
		st.parsed, st.spec, st.origin = proxytrust.Trusted{}, "", TrustedProxiesFromDefault
		return nil
	})
}
func TrustedProxiesSpec() string { return loadTrustedProxyState().spec }
func TrustedProxiesFlag() string { return loadTrustedProxyState().flagSpec }
func TrustedProxiesStored() bool { return loadTrustedProxyState().storedSet }
func MarkTrustedProxiesStored(stored bool) {
	_ = updateTrustedProxyState(func(st *trustedProxyState) error {
		st.storedSet = stored
		return nil
	})
}
func TrustedProxiesOrigin() string {
	if origin := loadTrustedProxyState().origin; origin != "" {
		return origin
	}
	return TrustedProxiesFromDefault
}
func TrustedProxiesConfigured() bool {
	st := trustedProxies.Load()
	return st != nil && !st.parsed.Empty()
}

func IsTrustedProxyPeer(r *http.Request) bool {
	if r == nil {
		return false
	}
	st := trustedProxies.Load()
	if st == nil || st.parsed.Empty() {
		return false
	}
	peer, err := netip.ParseAddr(PeerIP(r))
	if err != nil {
		return false
	}
	return st.parsed.Contains(peer.Unmap())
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
	if r == nil {
		return ""
	}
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
	if !TrustedProxiesConfigured() && r.Header.Get("X-Forwarded-For") != "" {
		warnedForwardedHeader.Do(func() {
			logutil.Warnf("X-Forwarded-For present (socket peer %s) but no trusted proxy is configured; using socket peer.", PeerIP(r))
		})
	}
	if st := trustedProxies.Load(); st != nil {
		return st.parsed.ClientIP(r.RemoteAddr, r.Header)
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
	if st := trustedProxies.Load(); st != nil && st.parsed.Contains(peer) {
		return true
	}
	return false
}

// ── Audit & Diff ───────────────────────────────────────────────────────

type auditStore interface {
	WriteAudit(ctx context.Context, actorUserID, actorUsername, action, resourceType, resourceID, metadataJSON, ip, userAgent string) error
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
	actorID, actorName := a.currentActor(r)
	if label := MCPProvenanceFromContext(r.Context()); label != "" {
		suffix := " via mcp:" + label
		actorID += suffix
		if actorName != "" {
			actorName += suffix
		}
	}
	if err := a.store.WriteAudit(r.Context(), actorID, actorName, action, resourceType, resourceID, metadataJSON, ClientIP(r), r.UserAgent()); err != nil {
		logutil.Errorf("write audit log %s %s/%s: %v", action, resourceType, resourceID, err)
		return
	}
	if a.broker != nil {
		a.broker.Publish(events.Event{Topic: events.TopicAudit, Type: events.TypeAuditNew})
	}
}

func (a *AuditLogger) currentActor(r *http.Request) (string, string) {
	if user, ok := ActorFromContext(r.Context()); ok {
		return user.ID, user.Username
	}
	return "", ""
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

func ParseBool(raw string, fallback bool) bool {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func BoolParam(r *http.Request, key string, fallback bool) bool {
	return ParseBool(r.URL.Query().Get(key), fallback)
}

func ReadBoolSetting(ctx context.Context, st store.Store, key, field string, fallback bool) bool {
	if st == nil {
		return fallback
	}
	raw, ok, err := st.GetSystemSetting(ctx, key)
	if err != nil || !ok {
		return fallback
	}
	var m map[string]*bool
	if json.Unmarshal([]byte(raw), &m) == nil && m[field] != nil {
		return *m[field]
	}
	return fallback
}

type (
	ipBucket struct {
		tokens float64
		last   time.Time
	}
	ExportGuard struct {
		mu          sync.Mutex
		buckets     *ratelimit.Map[*ipBucket]
		rate, burst float64
		lastGC      time.Time
		sem         chan struct{}
	}
)

func NewExportGuard(requestsPerMinute, maxConcurrent int) *ExportGuard {
	return &ExportGuard{
		buckets: ratelimit.NewMap[*ipBucket](exportMaxBuckets), rate: float64(requestsPerMinute) / 60.0,
		burst: float64(requestsPerMinute), lastGC: time.Now(), sem: make(chan struct{}, maxConcurrent),
	}
}

func (g *ExportGuard) allow(key string) bool {
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	expired := func(b *ipBucket) bool { return now.Sub(b.last) > exportBucketIdle }
	if now.Sub(g.lastGC) > exportGCInterval {
		g.buckets.EvictExpired(expired)
		g.lastGC = now
	}
	b, ok := g.buckets.Get(key)
	if !ok {
		b = &ipBucket{tokens: g.burst, last: now}
		g.buckets.Put(key, b)
		g.buckets.Evict(expired, nil)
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

// RunInReadSnapshot executes fn inside a read-only database snapshot transaction,
// preventing concurrent inserts/deletes from duplicating, skipping, or truncating
// rows across multi-page exports.
func RunInReadSnapshot(ctx context.Context, st store.ReadTxRunner, fn func(ctx context.Context) error) error {
	if st != nil {
		return st.RunInReadTx(ctx, fn)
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
