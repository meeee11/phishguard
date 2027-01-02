// Package guard provides sharded victim-facing ingress rate limits, manual IP bans,
// mailbox blocklists, and an in-memory protection event log.
package guard

import (
	"fmt"
	"maps"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"phishguard/internal/api/shared"
	"phishguard/internal/ratelimit"
	"phishguard/internal/secret"
)

const (
	EntryC2Callback   = "c2_callback"
	EntryAnonVisitLog = "anon_visit_log"
	EntryFormSubmit   = "form_submit"
	EntryEmailBlock   = "email_block"
	DimPayload        = "payload"
	DimTarget         = "target"
	DimIP             = "ip"
	RuleC2Payload     = "c2.payload"
	RuleC2IP          = "c2.ip"
	RuleAnonVisitIP   = "anon_visit_log.ip"
	RuleFormTarget    = "form_submit.target"
	RuleFormIP        = "form_submit.ip"

	maxEvents         = 200
	DefaultMaxBuckets = 4096
	bucketIdleTTL     = time.Hour
	bucketShards      = 64

	bucketKeyString uint8 = 0
	bucketKeyV4     uint8 = 1
	bucketKeyV6     uint8 = 2
)

const (
	dropC2 = iota
	dropAnon
	dropForm
	dropEmail
)

var dropEntryNames = [4]string{EntryC2Callback, EntryAnonVisitLog, EntryFormSubmit, EntryEmailBlock}

type Rule struct {
	Enabled   bool `json:"enabled"`
	Max       int  `json:"max"`
	WindowSec int  `json:"window_sec"`
	BlockSec  int  `json:"block_sec"`
}

type Config struct {
	C2 struct {
		Payload Rule `json:"payload"`
		IP      Rule `json:"ip"`
	} `json:"c2"`
	AnonVisitLog struct {
		Record bool `json:"record"`
		IP     Rule `json:"ip"`
	} `json:"anon_visit_log"`
	FormSubmit struct {
		Target Rule `json:"target"`
		IP     Rule `json:"ip"`
	} `json:"form_submit"`
}

func DefaultConfig() Config {
	r := func(m int) Rule { return Rule{Enabled: true, Max: m, WindowSec: 600, BlockSec: 3600} }
	var c Config
	c.C2.Payload, c.C2.IP = r(30), r(300)
	c.AnonVisitLog.Record, c.AnonVisitLog.IP = true, r(600)
	c.FormSubmit.Target, c.FormSubmit.IP = r(10), r(200)
	return c
}

func (c Config) Validate() error {
	for _, x := range []struct {
		name string
		r    Rule
		min  int
	}{
		{RuleC2Payload, c.C2.Payload, 10}, {RuleC2IP, c.C2.IP, 100},
		{RuleAnonVisitIP, c.AnonVisitLog.IP, 60}, {RuleFormTarget, c.FormSubmit.Target, 3}, {RuleFormIP, c.FormSubmit.IP, 30},
	} {
		if x.r.Max < x.min || x.r.Max > 1_000_000 {
			return fmt.Errorf("%s: max %d outside [%d,1000000]", x.name, x.r.Max, x.min)
		}
		if x.r.WindowSec < 60 || x.r.WindowSec > 3600 {
			return fmt.Errorf("%s: window_sec %d outside [60,3600]", x.name, x.r.WindowSec)
		}
		if x.r.BlockSec < 60 || x.r.BlockSec > 86400 {
			return fmt.Errorf("%s: block_sec %d outside [60,86400]", x.name, x.r.BlockSec)
		}
	}
	if c.C2.IP.Max < c.C2.Payload.Max {
		return fmt.Errorf("%s: ip max %d below payload max %d", RuleC2IP, c.C2.IP.Max, c.C2.Payload.Max)
	}
	if c.FormSubmit.IP.Max < c.FormSubmit.Target.Max {
		return fmt.Errorf("%s: ip max %d below target max %d", RuleFormIP, c.FormSubmit.IP.Max, c.FormSubmit.Target.Max)
	}
	return nil
}

type Event struct {
	ID        string    `json:"id"`
	At        time.Time `json:"at"`
	Entry     string    `json:"entry"`
	Dimension string    `json:"dimension"`
	Rule      string    `json:"rule"`
	Key       string    `json:"key"`
	Hits      int       `json:"hits"`
	Until     time.Time `json:"until"`
	Manual    bool      `json:"manual"`
	Note      string    `json:"note,omitempty"`
	Released  bool      `json:"released"`
	Active    bool      `json:"active"`
}

type ManualBan struct {
	IP        string    `json:"ip"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at,omitempty"`
	Until     time.Time `json:"until,omitempty"`
	Permanent bool      `json:"permanent,omitempty"`
}

func (b ManualBan) activeAt(now time.Time) bool {
	return b.Permanent || b.Until.After(now)
}

type cidrManualBan struct {
	prefix netip.Prefix
	ban    ManualBan
}

type manualSnapshot struct {
	exact map[ipKey]ManualBan
	cidrs []cidrManualBan
}

// NormalizeManualBanTarget parses a single IPv4/IPv6 address or CIDR prefix and returns its canonical string form.
func NormalizeManualBanTarget(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	if !strings.Contains(s, "/") {
		if host, _, err := net.SplitHostPort(s); err == nil && host != "" {
			s = host
		}
		addr, err := netip.ParseAddr(s)
		if err != nil {
			return "", false
		}
		return addr.Unmap().String(), true
	}
	pfx, err := netip.ParsePrefix(s)
	if err != nil {
		return "", false
	}
	addr := pfx.Addr().Unmap()
	bits := pfx.Bits()
	if pfx.Addr().Is4In6() && bits >= 96 {
		bits -= 96
	}
	if !addr.IsValid() || bits < 0 || bits > addr.BitLen() {
		return "", false
	}
	return netip.PrefixFrom(addr, bits).Masked().String(), true
}

func manualBanKey(target string) string {
	if strings.Contains(target, "/") {
		if canon, ok := NormalizeManualBanTarget(target); ok {
			return canon
		}
		return strings.TrimSpace(target)
	}
	return shared.IPKey(target)
}

type FormSubmitDecision struct {
	Allowed, Tripped bool
	Rule, Key        string
	Hits             int
}

type ipKey struct {
	v4   [4]byte
	v6   [8]byte
	raw  string
	kind uint8
}

type parsedIP struct {
	key  ipKey
	addr netip.Addr
}

func parseIPFast(ip string) parsedIP {
	if ip == "" {
		return parsedIP{}
	}
	v6 := func(addr netip.Addr) parsedIP {
		a16 := addr.As16()
		return parsedIP{key: ipKey{v6: [8]byte(a16[:8]), kind: bucketKeyV6}, addr: addr}
	}
	if addr, err := netip.ParseAddr(ip); err == nil {
		if addr = addr.Unmap(); addr.Is4() {
			return parsedIP{key: ipKey{v4: addr.As4(), kind: bucketKeyV4}, addr: addr}
		} else if addr.Is6() {
			return v6(addr)
		}
	}
	if strings.HasSuffix(ip, "/64") {
		if pfx, err := netip.ParsePrefix(ip); err == nil && pfx.Bits() == 64 {
			if addr := pfx.Addr().Unmap(); addr.Is6() {
				return v6(addr)
			}
		}
	}
	return parsedIP{key: ipKey{raw: ip, kind: bucketKeyString}}
}

func (p parsedIP) canonicalKey() string {
	switch p.key.kind {
	case bucketKeyV4:
		return p.addr.String()
	case bucketKeyV6:
		if pfx, err := p.addr.Prefix(64); err == nil {
			return pfx.Masked().String()
		}
		return p.addr.String()
	default:
		return p.key.raw
	}
}

type bucketKey struct {
	rule string
	ip   ipKey
}

func fnvBytes(h uint32, b []byte) uint32 {
	for _, c := range b {
		h = (h ^ uint32(c)) * 16777619
	}
	return h
}

func (k bucketKey) shardIndex() uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(k.rule); i++ {
		h = (h ^ uint32(k.rule[i])) * 16777619
	}
	h = (h ^ uint32(k.ip.kind)) * 16777619
	switch k.ip.kind {
	case bucketKeyV4:
		h = fnvBytes(h, k.ip.v4[:])
	case bucketKeyV6:
		h = fnvBytes(h, k.ip.v6[:])
	default:
		for i := 0; i < len(k.ip.raw); i++ {
			h = (h ^ uint32(k.ip.raw[i])) * 16777619
		}
	}
	return (h ^ (h >> 6)) & (bucketShards - 1)
}

type bucketShard struct {
	mu      sync.Mutex
	entries map[bucketKey]*ratelimit.FixedWindow
	_       [24]byte // cache-line padding to prevent false sharing
}

type shardedBuckets struct {
	shards      [bucketShards]bucketShard
	cap, count  atomic.Int64
	evictCursor atomic.Uint32
	evicting    atomic.Bool
}

func newShardedBuckets(capacity int) *shardedBuckets {
	if capacity <= 0 {
		capacity = DefaultMaxBuckets
	}
	sb := &shardedBuckets{}
	sb.cap.Store(int64(capacity))
	return sb
}

func isIPRule(rule string) bool {
	return rule == RuleFormIP || rule == RuleC2IP || rule == RuleAnonVisitIP
}

func bucketKeyForRule(rule, key string) bucketKey {
	if isIPRule(rule) {
		return bucketKey{rule: rule, ip: parseIPFast(key).key}
	}
	return bucketKey{rule: rule, ip: ipKey{raw: key, kind: bucketKeyString}}
}

func (sb *shardedBuckets) evictShard(sh *bucketShard, limit int64, bounded bool, match func(*ratelimit.FixedWindow) bool) {
	sh.mu.Lock()
	var removed int64
	excess := sb.count.Load() - limit
	if excess > 0 {
		for k, b := range sh.entries {
			if bounded && removed >= excess {
				break
			}
			if match == nil || match(b) {
				delete(sh.entries, k)
				removed++
			}
		}
	}
	sh.mu.Unlock()
	if removed > 0 {
		sb.count.Add(-removed)
	}
}

func (sb *shardedBuckets) evict(now time.Time, start uint32) {
	capVal := sb.cap.Load()
	if capVal <= 0 || sb.count.Load() <= capVal {
		return
	}
	// Fast path: try reclaiming idle/non-blocked entries from just the touched shard first.
	isIdle := func(b *ratelimit.FixedWindow) bool { return !b.Blocked(now) && now.Sub(b.WindowStart) > bucketIdleTTL }
	isUnblocked := func(b *ratelimit.FixedWindow) bool { return !b.Blocked(now) }
	sb.evictShard(&sb.shards[start&(bucketShards-1)], capVal, false, isIdle)
	if sb.count.Load() <= capVal {
		return
	}
	// Serialize multi-shard sweeps across goroutines to prevent 64-shard lock storms under flood,
	// and evict down to a 12.5% headroom low-watermark so subsequent inserts amortize cleanly.
	if !sb.evicting.CompareAndSwap(false, true) {
		sb.evictShard(&sb.shards[start&(bucketShards-1)], capVal, true, isUnblocked)
		return
	}
	defer sb.evicting.Store(false)

	lowWater := max(capVal-max(capVal/8, 1), 0)
	base := sb.evictCursor.Add(1)
	pass := func(limit int64, bounded bool, match func(*ratelimit.FixedWindow) bool) {
		for off := uint32(0); off < bucketShards && sb.count.Load() > limit; off++ {
			sb.evictShard(&sb.shards[(base+off)&(bucketShards-1)], limit, bounded, match)
		}
	}
	pass(lowWater, false, isIdle)
	if sb.count.Load() > capVal {
		pass(lowWater, true, isUnblocked)
	}
	if hardCap := max(capVal, capVal*2); sb.count.Load() > hardCap {
		pass(hardCap, true, nil)
	}
}

func fastEmailKey(email string) string {
	n := len(email)
	if n == 0 {
		return ""
	}
	if email[0] > ' ' && email[n-1] > ' ' {
		allLower := true
		for i := 0; i < n; i++ {
			if c := email[i]; c >= 0x80 || (c >= 'A' && c <= 'Z') {
				allLower = false
				break
			}
		}
		if allLower {
			return email
		}
	}
	return strings.ToLower(strings.TrimSpace(email))
}

type Guard struct {
	mu            sync.Mutex
	cfg           Config
	cfgSnap       atomic.Pointer[Config]
	buckets       atomic.Pointer[shardedBuckets]
	manual        map[string]ManualBan
	manualSnap    atomic.Pointer[manualSnapshot]
	events        []Event
	drops         [4]atomic.Int64
	blockedEmails map[string]struct{}
	blockedSnap   atomic.Pointer[map[string]struct{}]
	onChange      func()
}

func New() *Guard {
	cfg := DefaultConfig()
	g := &Guard{cfg: cfg, manual: map[string]ManualBan{}, blockedEmails: map[string]struct{}{}}
	g.cfgSnap.Store(&cfg)
	g.buckets.Store(newShardedBuckets(DefaultMaxBuckets))
	return g
}

func (g *Guard) syncConfigLocked() { cp := g.cfg; g.cfgSnap.Store(&cp) }

func (g *Guard) syncManualLocked() {
	if len(g.manual) == 0 {
		g.manualSnap.Store(nil)
		return
	}
	snap := &manualSnapshot{exact: make(map[ipKey]ManualBan, len(g.manual))}
	for k, ban := range g.manual {
		if strings.Contains(k, "/") {
			if pfx, err := netip.ParsePrefix(k); err == nil {
				snap.cidrs = append(snap.cidrs, cidrManualBan{prefix: pfx.Masked(), ban: ban})
				continue
			}
		}
		snap.exact[parseIPFast(k).key] = ban
	}
	g.manualSnap.Store(snap)
}

func (g *Guard) syncBlockedLocked() {
	if len(g.blockedEmails) == 0 {
		g.blockedSnap.Store(nil)
		return
	}
	cp := maps.Clone(g.blockedEmails)
	g.blockedSnap.Store(&cp)
}

func (g *Guard) loadConfig() Config {
	if p := g.cfgSnap.Load(); p != nil {
		return *p
	}
	g.mu.Lock()
	cfg := g.cfg
	g.mu.Unlock()
	return cfg
}

func (g *Guard) mutate(fn func() bool) bool {
	g.mu.Lock()
	changed := fn()
	cb := g.onChange
	g.mu.Unlock()
	if changed && cb != nil {
		cb()
	}
	return changed
}

func (g *Guard) SetMaxBuckets(n int) {
	if g == nil || n <= 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if sb := g.buckets.Load(); sb != nil {
		sb.cap.Store(int64(n))
		return
	}
	g.buckets.Store(newShardedBuckets(n))
}

func (g *Guard) ensureBuckets() *shardedBuckets {
	if sb := g.buckets.Load(); sb != nil {
		return sb
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if sb := g.buckets.Load(); sb != nil {
		return sb
	}
	sb := newShardedBuckets(DefaultMaxBuckets)
	g.buckets.Store(sb)
	return sb
}

func (g *Guard) SetOnChange(fn func()) {
	if g != nil {
		g.mu.Lock()
		g.onChange = fn
		g.mu.Unlock()
	}
}

func (g *Guard) Config() Config {
	if g == nil {
		return DefaultConfig()
	}
	return g.loadConfig()
}

func (g *Guard) UpdateConfig(cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	g.mutate(func() bool { g.cfg = cfg; g.syncConfigLocked(); return true })
	return nil
}

func (g *Guard) SetBlockedEmails(emails []string) {
	if g == nil {
		return
	}
	next := make(map[string]struct{}, len(emails))
	for _, raw := range emails {
		if key := strings.ToLower(strings.TrimSpace(raw)); key != "" {
			next[key] = struct{}{}
		}
	}
	g.mu.Lock()
	g.blockedEmails = next
	g.syncBlockedLocked()
	g.mu.Unlock()
}

func (g *Guard) AddBlockedEmail(email string) {
	key := strings.ToLower(strings.TrimSpace(email))
	if g == nil || key == "" {
		return
	}
	g.mutate(func() bool {
		if g.blockedEmails == nil {
			g.blockedEmails = map[string]struct{}{}
		}
		g.blockedEmails[key] = struct{}{}
		g.syncBlockedLocked()
		return true
	})
}

func (g *Guard) RemoveBlockedEmail(email string) {
	key := strings.ToLower(strings.TrimSpace(email))
	if g == nil || key == "" {
		return
	}
	g.mutate(func() bool {
		if _, ok := g.blockedEmails[key]; !ok {
			return false
		}
		delete(g.blockedEmails, key)
		g.syncBlockedLocked()
		return true
	})
}

// HasBlockedEmails reports via a lock-free atomic load whether any blocked emails are configured.
func (g *Guard) HasBlockedEmails() bool {
	return g != nil && g.blockedSnap.Load() != nil
}

func (g *Guard) EmailBlocked(email string) bool {
	if g == nil {
		return false
	}
	snap := g.blockedSnap.Load()
	if snap == nil {
		return false
	}
	if key := fastEmailKey(email); key != "" {
		if _, blocked := (*snap)[key]; blocked {
			g.drops[dropEmail].Add(1)
			return true
		}
	}
	return false
}

func (g *Guard) allowIP(rule string, r Rule, dropIdx int, ip string) bool {
	if ip == "" {
		return true
	}
	pip := parseIPFast(ip)
	if g.manualBlockedParsed(pip) {
		g.drops[dropIdx].Add(1)
		return false
	}
	allowed, _, _ := g.allowSharded(bucketKey{rule: rule, ip: pip.key}, rule, r, dropIdx, DimIP, "", &pip)
	return allowed
}

func c2RetryAfter(r Rule) time.Duration {
	if r.BlockSec > 0 {
		return time.Duration(r.BlockSec) * time.Second
	}
	if r.WindowSec > 0 {
		return time.Duration(r.WindowSec) * time.Second
	}
	return 5 * time.Second
}

// CheckC2IP returns whether an IP may reach C2, the retry delay when rate
// limited, and whether the block is an explicit manual ban (403 vs 429).
func (g *Guard) CheckC2IP(ip string) (allowed bool, retryAfter time.Duration, banned bool) {
	if g == nil || ip == "" {
		return true, 0, false
	}
	pip := parseIPFast(ip)
	if g.manualBlockedParsed(pip) {
		g.drops[dropC2].Add(1)
		return false, 0, true
	}
	rule := g.loadConfig().C2.IP
	ok, _, _ := g.allowSharded(bucketKey{rule: RuleC2IP, ip: pip.key}, RuleC2IP, rule, dropC2, DimIP, "", &pip)
	if ok {
		return true, 0, false
	}
	return false, c2RetryAfter(rule), false
}

// CheckC2Payload returns whether a payload may call back and the retry delay
// when its credential rate limit is tripped.
func (g *Guard) CheckC2Payload(payloadID string) (allowed bool, retryAfter time.Duration, banned bool) {
	if g == nil {
		return true, 0, false
	}
	rule := g.loadConfig().C2.Payload
	ok, _, _ := g.allowKey(RuleC2Payload, rule, dropC2, DimPayload, payloadID)
	if ok {
		return true, 0, false
	}
	return false, c2RetryAfter(rule), false
}

func (g *Guard) AllowAnonVisitLog(ip string) bool {
	if g == nil {
		return true
	}
	cfg := g.loadConfig()
	return cfg.AnonVisitLog.Record && g.allowIP(RuleAnonVisitIP, cfg.AnonVisitLog.IP, dropAnon, ip)
}

func (g *Guard) CheckFormSubmit(targetKey, ip string) FormSubmitDecision {
	if g == nil {
		return FormSubmitDecision{Allowed: true}
	}
	cfg := g.loadConfig()
	var pip parsedIP
	if ip != "" {
		pip = parseIPFast(ip)
		if g.manualBlockedParsed(pip) {
			g.drops[dropForm].Add(1)
			return FormSubmitDecision{Rule: "manual", Key: pip.canonicalKey()}
		}
	}
	if tk := strings.TrimSpace(targetKey); tk != "" {
		if allowed, tripped, hits := g.allowKey(RuleFormTarget, cfg.FormSubmit.Target, dropForm, DimTarget, tk); !allowed {
			return FormSubmitDecision{Tripped: tripped, Rule: RuleFormTarget, Key: tk, Hits: hits}
		}
	}
	if ip != "" {
		if allowed, tripped, hits := g.allowSharded(bucketKey{rule: RuleFormIP, ip: pip.key}, RuleFormIP, cfg.FormSubmit.IP, dropForm, DimIP, "", &pip); !allowed {
			return FormSubmitDecision{Tripped: tripped, Rule: RuleFormIP, Key: pip.canonicalKey(), Hits: hits}
		}
	}
	return FormSubmitDecision{Allowed: true}
}

func (g *Guard) allowKey(rule string, r Rule, dropIdx int, dim, key string) (bool, bool, int) {
	return g.allowSharded(bucketKey{rule: rule, ip: ipKey{raw: key, kind: bucketKeyString}}, rule, r, dropIdx, dim, key, nil)
}

func (g *Guard) allowSharded(bk bucketKey, rule string, r Rule, dropIdx int, dim, eventKey string, pip *parsedIP) (bool, bool, int) {
	if !r.Enabled {
		return true, false, 0
	}
	buckets, now, shardIdx := g.ensureBuckets(), time.Now(), bk.shardIndex()
	sh := &buckets.shards[shardIdx]

	sh.mu.Lock()
	b, ok := sh.entries[bk]
	inserted := !ok
	if !ok {
		if sh.entries == nil {
			sh.entries = make(map[bucketKey]*ratelimit.FixedWindow, 8)
		}
		b = &ratelimit.FixedWindow{WindowStart: now}
		sh.entries[bk] = b
	} else if b.Blocked(now) {
		hits := b.Count
		sh.mu.Unlock()
		g.drops[dropIdx].Add(1)
		return false, false, hits
	}
	hits := b.Bump(now, time.Duration(r.WindowSec)*time.Second)
	tripped := hits > r.Max
	var until time.Time
	if tripped {
		b.Block(now, time.Duration(r.BlockSec)*time.Second)
		until = b.BlockedUntil
	}
	sh.mu.Unlock()

	if inserted && buckets.count.Add(1) > buckets.cap.Load() {
		buckets.evict(now, shardIdx)
	}
	if tripped {
		ek := eventKey
		if ek == "" && pip != nil {
			ek = pip.canonicalKey()
		}
		g.mu.Lock()
		cb := g.recordEventLocked(Event{
			ID: newEventID(), At: now, Entry: dropEntryNames[dropIdx], Dimension: dim,
			Rule: rule, Key: ek, Hits: hits, Until: until,
		})
		g.mu.Unlock()
		if cb != nil {
			cb()
		}
		g.drops[dropIdx].Add(1)
		return false, true, hits
	}
	return true, false, hits
}

func (g *Guard) manualBlockedParsed(p parsedIP) bool {
	snap := g.manualSnap.Load()
	if snap == nil {
		return false
	}
	now := time.Now()
	if ban, ok := snap.exact[p.key]; ok {
		if ban.activeAt(now) {
			return true
		}
		k := p.canonicalKey()
		g.mu.Lock()
		if cur, exists := g.manual[k]; exists && !cur.activeAt(now) {
			delete(g.manual, k)
			g.syncManualLocked()
		}
		g.mu.Unlock()
	}
	if len(snap.cidrs) > 0 && p.addr.IsValid() {
		for _, c := range snap.cidrs {
			if c.prefix.Contains(p.addr) {
				if c.ban.activeAt(now) {
					return true
				}
				k := c.prefix.String()
				g.mu.Lock()
				if cur, exists := g.manual[k]; exists && !cur.activeAt(now) {
					delete(g.manual, k)
					g.syncManualLocked()
				}
				g.mu.Unlock()
			}
		}
	}
	return false
}

func (g *Guard) recordEventLocked(e Event) func() {
	if len(g.events) < maxEvents {
		g.events = append(g.events, e)
	} else {
		copy(g.events, g.events[1:])
		g.events[maxEvents-1] = e
	}
	return g.onChange
}

func newEventID() string {
	if id, err := secret.Token(128); err == nil {
		return id[:16]
	}
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

func (g *Guard) SetManualBans(list []ManualBan) {
	if g == nil {
		return
	}
	next, now := make(map[string]ManualBan, len(list)), time.Now()
	for _, ban := range list {
		if ban.IP == "" {
			continue
		}
		if !ban.Permanent && ban.Until.IsZero() {
			ban.Permanent = true
		}
		if ban.activeAt(now) {
			next[manualBanKey(ban.IP)] = ban
		}
	}
	g.mu.Lock()
	g.manual = next
	g.syncManualLocked()
	g.mu.Unlock()
}

// AddManualBan adds or updates a manual IP/CIDR ban. A non-positive duration d creates a permanent ban.
func (g *Guard) AddManualBan(ip, note string, d time.Duration) {
	if g == nil || strings.TrimSpace(ip) == "" {
		return
	}
	if d > 365*24*time.Hour {
		d = 365 * 24 * time.Hour
	}
	g.mu.Lock()
	now, key := time.Now(), manualBanKey(ip)
	if g.manual == nil {
		g.manual = map[string]ManualBan{}
	}
	ban := ManualBan{IP: strings.TrimSpace(ip), Note: note, CreatedAt: now}
	if d <= 0 {
		ban.Permanent = true
	} else {
		ban.Until = now.Add(d)
	}
	g.manual[key] = ban
	g.syncManualLocked()
	cb := g.onChange
	g.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (g *Guard) RemoveManualBan(ip string) bool {
	if g == nil {
		return false
	}
	return g.mutate(func() bool {
		key := manualBanKey(ip)
		if _, ok := g.manual[key]; !ok {
			if raw := strings.TrimSpace(ip); raw != key {
				if _, okRaw := g.manual[raw]; okRaw {
					key = raw
				} else {
					return false
				}
			} else {
				return false
			}
		}
		delete(g.manual, key)
		g.syncManualLocked()
		return true
	})
}

func (g *Guard) ManualBans() []ManualBan {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now, pruned := time.Now(), false
	out := make([]ManualBan, 0, len(g.manual))
	for ip, ban := range g.manual {
		if !ban.activeAt(now) {
			delete(g.manual, ip)
			pruned = true
			continue
		}
		out = append(out, ban)
	}
	if pruned {
		g.syncManualLocked()
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].IP < out[j].IP
	})
	return out
}

func (g *Guard) Unban(rule, key string) bool {
	if g == nil {
		return false
	}
	buckets := g.buckets.Load()
	if buckets == nil {
		return false
	}
	bk := bucketKeyForRule(rule, key)
	sh := &buckets.shards[bk.shardIndex()]
	sh.mu.Lock()
	b, ok := sh.entries[bk]
	if !ok || !b.Blocked(time.Now()) {
		sh.mu.Unlock()
		return false
	}
	b.ClearBlock()
	sh.mu.Unlock()
	eventKey := key
	if isIPRule(rule) {
		eventKey = parseIPFast(key).canonicalKey()
	}
	return g.mutate(func() bool { g.releaseEventsLocked(rule, eventKey); return true })
}

func (g *Guard) releaseEventsLocked(rule, key string) {
	for i := range g.events {
		if g.events[i].Rule == rule && g.events[i].Key == key {
			g.events[i].Released = true
		}
	}
}

func (g *Guard) Events() []Event {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	out := make([]Event, 0, len(g.events))
	for i := len(g.events) - 1; i >= 0; i-- {
		e := g.events[i]
		e.Active = !e.Released && e.Until.After(now)
		out = append(out, e)
	}
	return out
}

func (g *Guard) Stats() map[string]int64 {
	out := make(map[string]int64, 4)
	if g == nil {
		return out
	}
	for i, k := range dropEntryNames {
		if v := g.drops[i].Load(); v > 0 {
			out[k] = v
		}
	}
	return out
}
