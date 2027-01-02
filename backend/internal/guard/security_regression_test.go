package guard

import "testing"

// R3-26: Guard.Unban must release IPv6 /64 block events when called with a concrete IPv6 address.
func TestUnbanReleasesIPv6Slash64BlockEvent(t *testing.T) {
	g := New()
	g.mu.Lock()
	g.cfg.FormSubmit.IP = Rule{Enabled: true, Max: 1, WindowSec: 60, BlockSec: 300}
	g.syncConfigLocked()
	g.mu.Unlock()
	_ = g.CheckFormSubmit("", "2001:db8:1:2::10")
	dec := g.CheckFormSubmit("", "2001:db8:1:2::10")
	if dec.Allowed || !dec.Tripped {
		t.Fatalf("expected second submit to trip IPv6 /64 rule, got %+v", dec)
	}
	if !g.Unban(RuleFormIP, "2001:db8:1:2::10") {
		t.Fatal("expected Unban with concrete IPv6 address to succeed")
	}
	evs := g.Events()
	if len(evs) == 0 || !evs[0].Released {
		t.Fatalf("expected IPv6 /64 event to be marked Released=true, got %+v", evs)
	}
}
