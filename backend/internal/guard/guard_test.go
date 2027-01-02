package guard

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"phishguard/internal/ratelimit"
)

func (sb *shardedBuckets) Get(composite string) (*ratelimit.FixedWindow, bool) {
	rule, key, ok := strings.Cut(composite, "|")
	if sb == nil || !ok {
		return nil, false
	}
	bk := bucketKeyForRule(rule, key)
	sh := &sb.shards[bk.shardIndex()]
	sh.mu.Lock()
	b, found := sh.entries[bk]
	sh.mu.Unlock()
	return b, found
}

func (g *Guard) bucketCap() int {
	if sb := g.buckets.Load(); sb != nil && sb.cap.Load() > 0 {
		return int(sb.cap.Load())
	}
	return DefaultMaxBuckets
}

func newTestGuard(max, windowSec, blockSec int) *Guard {
	g := New()
	g.mu.Lock()
	g.cfg.C2.Payload = Rule{Enabled: true, Max: max, WindowSec: windowSec, BlockSec: blockSec}
	g.cfg.C2.IP = Rule{Enabled: true, Max: max * 10, WindowSec: windowSec, BlockSec: blockSec}
	g.cfg.AnonVisitLog.IP = Rule{Enabled: true, Max: max * 20, WindowSec: windowSec, BlockSec: blockSec}
	g.cfg.FormSubmit.Target = Rule{Enabled: true, Max: max, WindowSec: windowSec, BlockSec: blockSec}
	g.cfg.FormSubmit.IP = Rule{Enabled: true, Max: max * 10, WindowSec: windowSec, BlockSec: blockSec}
	g.syncConfigLocked()
	g.mu.Unlock()
	return g
}

func c2PayloadAllowed(g *Guard, payloadID string) bool {
	if g == nil {
		return true
	}
	ok, _, _ := g.CheckC2Payload(payloadID)
	return ok
}

func c2IPAllowed(g *Guard, ip string) bool {
	if g == nil {
		return true
	}
	ok, _, _ := g.CheckC2IP(ip)
	return ok
}

func TestRateLimitTripUnbanAndWindowReset(t *testing.T) {
	g := newTestGuard(2, 60, 3600)
	if !c2PayloadAllowed(g, "p1") || !c2PayloadAllowed(g, "p1") || c2PayloadAllowed(g, "p1") || c2PayloadAllowed(g, "p1") {
		t.Fatal("expected trip on 3rd hit and continued block on 4th")
	}
	if !c2PayloadAllowed(g, "other") || len(g.Events()) != 1 || g.Stats()[EntryC2Callback] != 2 {
		t.Fatalf("unexpected isolation/event/stats: events=%+v stats=%+v", g.Events(), g.Stats())
	}
	if !g.Unban(RuleC2Payload, "p1") || !c2PayloadAllowed(g, "p1") || g.Unban(RuleC2Payload, "p1") {
		t.Fatal("Unban semantics failed")
	}
	b, _ := g.buckets.Load().Get(RuleC2Payload + "|p1")
	b.WindowStart = time.Now().Add(-2 * time.Minute)
	if !c2PayloadAllowed(g, "p1") {
		t.Fatal("expired window must reset")
	}
}

func TestManualBanIPv6CIDRPermanentFormSubmitAndBlocklist(t *testing.T) {
	g := newTestGuard(2, 60, 60)
	// Permanent ban (duration <= 0) for IPv6 /64
	g.AddManualBan("2001:db8:1:2::10", "abuse", 0)
	if c2IPAllowed(g, "2001:db8:1:2::10") || g.AllowAnonVisitLog("2001:db8:1:2::ffff:1") || !c2IPAllowed(g, "2001:db8:1:3::1") {
		t.Fatal("IPv6 /64 manual ban matching failed")
	}
	if bans := g.ManualBans(); len(bans) != 1 || !bans[0].Permanent {
		t.Fatalf("permanent manual ban failed: %+v", bans)
	}
	if !g.RemoveManualBan("2001:db8:1:2::10") || !c2IPAllowed(g, "2001:db8:1:2::10") {
		t.Fatal("RemoveManualBan failed")
	}
	// Timed CIDR ban
	g.AddManualBan("203.0.113.0/24", "scanner subnet", 2*time.Hour)
	if c2IPAllowed(g, "203.0.113.42") || !c2IPAllowed(g, "203.0.114.42") {
		t.Fatal("CIDR manual ban matching failed")
	}
	if !g.RemoveManualBan("203.0.113.0/24") || !c2IPAllowed(g, "203.0.113.42") {
		t.Fatal("RemoveManualBan CIDR failed")
	}

	for i := 0; i < 2; i++ {
		if d := g.CheckFormSubmit("a@corp.test", "198.51.100.10"); !d.Allowed || d.Tripped {
			t.Fatalf("form hit %d blocked: %+v", i+1, d)
		}
	}
	if d := g.CheckFormSubmit("a@corp.test", "198.51.100.10"); d.Allowed || !d.Tripped || d.Rule != RuleFormTarget {
		t.Fatalf("expected form target trip: %+v", d)
	}
	if !g.CheckFormSubmit("b@corp.test", "198.51.100.10").Allowed {
		t.Fatal("sibling behind same NAT blocked")
	}

	g.SetBlockedEmails([]string{"  Junk@Example.Test ", ""})
	if !g.EmailBlocked("junk@example.test") || !g.EmailBlocked("JUNK@EXAMPLE.TEST") || g.EmailBlocked("other@example.test") || g.Stats()[EntryEmailBlock] != 2 {
		t.Fatal("email blocklist normalization/counting failed")
	}
	g.AddBlockedEmail("vip@example.test")
	if !g.EmailBlocked("vip@example.test") {
		t.Fatal("AddBlockedEmail failed")
	}
	g.RemoveBlockedEmail("vip@example.test")
	if g.EmailBlocked("vip@example.test") {
		t.Fatal("RemoveBlockedEmail failed")
	}
}

func TestConfigValidateBoundsAndNilSafety(t *testing.T) {
	base := DefaultConfig()
	if err := base.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	bad := base
	bad.C2.Payload.Max = 5
	if bad.Validate() == nil {
		t.Fatal("accepted payload max below floor")
	}
	bad = base
	bad.C2.IP.Max = bad.C2.Payload.Max - 1
	if bad.Validate() == nil {
		t.Fatal("accepted IP max below payload max")
	}

	g := newTestGuard(1, 60, 60)
	g.SetMaxBuckets(64)
	c2PayloadAllowed(g, "blocked")
	c2PayloadAllowed(g, "blocked")
	for i := 0; i < 500; i++ {
		c2PayloadAllowed(g, "flood-"+strconv.Itoa(i))
	}
	if got := int(g.buckets.Load().count.Load()); got > 64 {
		t.Fatalf("bucket count %d > cap 64", got)
	}
	if _, ok := g.buckets.Load().Get(RuleC2Payload + "|blocked"); !ok {
		t.Fatal("actively blocking bucket was evicted")
	}
	if (&Guard{}).bucketCap() != DefaultMaxBuckets {
		t.Fatal("zero-value Guard must use DefaultMaxBuckets")
	}
	var nilG *Guard
	if !c2IPAllowed(nilG, "1.1.1.1") || !c2PayloadAllowed(nilG, "p") || !nilG.AllowAnonVisitLog("1.1.1.1") || nilG.EmailBlocked("a@b") || nilG.Unban(RuleC2IP, "x") {
		t.Fatal("nil Guard contract violated")
	}
}

func TestCheckC2DecisionDistinguishesRateLimitAndManualBan(t *testing.T) {
	g := newTestGuard(2, 60, 60)
	if ok, _, _ := g.CheckC2Payload("p-check"); !ok {
		t.Fatal("first payload hit should be allowed")
	}
	if ok, _, _ := g.CheckC2Payload("p-check"); !ok {
		t.Fatal("second payload hit should be allowed")
	}
	allowed, retry, banned := g.CheckC2Payload("p-check")
	if allowed || banned || retry != 60*time.Second {
		t.Fatalf("rate limited payload decision = allowed=%v retry=%v banned=%v", allowed, retry, banned)
	}
	g.AddManualBan("198.51.100.77", "test", 1)
	allowed, _, banned = g.CheckC2IP("198.51.100.77")
	if allowed || !banned {
		t.Fatalf("manual ban decision = allowed=%v banned=%v", allowed, banned)
	}
}
