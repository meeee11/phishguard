package safeweb

import (
	"context"
	"net/netip"
	"testing"
)

// R3-02: IPv6 zone identifiers must never bypass IsAlwaysBlockedAddr, IsAllowedAddr, or ResolveHost.
func TestIPv6ZoneIdentifiersAlwaysBlocked(t *testing.T) {
	zoned := []string{
		"fd00:ec2::254%eth0",
		"64:ff9b::198.51.100.1%eth0",
		"fec0::1%lo",
		"2002:c000:0201::1%eth0",
	}
	for _, raw := range zoned {
		addr, err := netip.ParseAddr(raw)
		if err != nil {
			t.Fatalf("ParseAddr(%q): %v", raw, err)
		}
		if !IsAlwaysBlockedAddr(addr) {
			t.Errorf("IsAlwaysBlockedAddr(%q) = false, want true", raw)
		}
		if IsAllowedAddr(addr, true) || IsAllowedAddr(addr, false) {
			t.Errorf("IsAllowedAddr(%q) allowed zoned IPv6 address", raw)
		}
		if _, err := ResolveHost(context.Background(), raw, true); err == nil {
			t.Errorf("ResolveHost(%q, allowPrivate=true) succeeded, want error", raw)
		}
	}
}
