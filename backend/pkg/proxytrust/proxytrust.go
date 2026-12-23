// Package proxytrust resolves client IPs behind operator-trusted reverse proxies.
package proxytrust

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
)

const (
	minIPv4PrefixBits = 8
	minIPv6PrefixBits = 16
)

type Trusted struct{ nets []netip.Prefix }

func (t Trusted) Empty() bool { return len(t.nets) == 0 }

func Parse(spec string) (Trusted, error) {
	var t Trusted
	for _, part := range strings.Split(spec, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(part); err == nil {
			t.nets = append(t.nets, prefix.Masked())
			continue
		}
		addr, err := netip.ParseAddr(part)
		if err != nil {
			return Trusted{}, fmt.Errorf("trusted proxy %q: want an IP or CIDR", part)
		}
		addr = addr.Unmap()
		t.nets = append(t.nets, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return t, nil
}

func ValidateSpec(spec string) error {
	trusted, err := Parse(spec)
	if err != nil {
		return err
	}
	for _, p := range trusted.nets {
		minBits := minIPv4PrefixBits
		if p.Addr().Is6() {
			minBits = minIPv6PrefixBits
		}
		if p.Bits() < minBits {
			return fmt.Errorf("trusted proxy %s is too broad: /%d < /%d", p, p.Bits(), minBits)
		}
	}
	return nil
}

func (t Trusted) Contains(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	for _, p := range t.nets {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func (t Trusted) ClientIP(remoteAddr string, h http.Header) string {
	return t.clientIP(remoteAddr, h, false)
}
func (t Trusted) ClientIPWithCF(remoteAddr string, h http.Header) string {
	return t.clientIP(remoteAddr, h, true)
}

func (t Trusted) untrustedIP(raw string) (string, bool) {
	if addr, ok := parseAddr(strings.TrimSpace(raw)); ok {
		if addr = addr.Unmap(); !t.Contains(addr) {
			return addr.String(), true
		}
	}
	return "", false
}

func (t Trusted) clientIP(remoteAddr string, header http.Header, trustCF bool) string {
	peer, ok := parseAddr(remoteAddr)
	if !ok {
		return remoteAddr
	}
	peer = peer.Unmap()
	if !t.Contains(peer) {
		return peer.String()
	}
	if trustCF {
		if ip, ok := t.untrustedIP(header.Get("CF-Connecting-IP")); ok {
			return ip
		}
	}
	if xffLines := header.Values("X-Forwarded-For"); len(xffLines) > 0 {
		for li := len(xffLines) - 1; li >= 0; li-- {
			entries := strings.Split(xffLines[li], ",")
			for i := len(entries) - 1; i >= 0; i-- {
				addr, ok := parseAddr(entries[i])
				if !ok {
					// Fail closed on malformed/spoofed XFF tokens rather than scanning further left.
					return peer.String()
				}
				addr = addr.Unmap()
				if !t.Contains(addr) {
					return addr.String()
				}
			}
		}
	}
	if ip, ok := t.untrustedIP(header.Get("X-Real-IP")); ok {
		return ip
	}
	return peer.String()
}

func RateLimitKey(addr netip.Addr) string {
	if addr = addr.Unmap(); !addr.IsValid() {
		return ""
	}
	if addr.Is4() {
		return addr.String()
	}
	if p, err := addr.Prefix(64); err == nil {
		return p.Masked().String()
	}
	return addr.String()
}

func parseAddr(raw string) (netip.Addr, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return netip.Addr{}, false
	}
	// r.RemoteAddr almost always carries a port (ip:port or [ipv6]:port); check
	// ParseAddrPort first when a port separator is present to avoid failing
	// ParseAddr and allocating an error on every incoming request.
	if hasPort := strings.HasPrefix(raw, "[") || strings.Count(raw, ":") == 1; hasPort {
		if ap, err := netip.ParseAddrPort(raw); err == nil {
			return ap.Addr(), true
		}
		if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
			if addr, err := netip.ParseAddr(raw[1 : len(raw)-1]); err == nil {
				return addr, true
			}
		}
	}
	if addr, err := netip.ParseAddr(raw); err == nil {
		return addr, true
	}
	if ap, err := netip.ParseAddrPort(raw); err == nil {
		return ap.Addr(), true
	}
	return netip.Addr{}, false
}
