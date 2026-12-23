package main

import (
	"net"
	"strings"
	"testing"
)

func TestSelectLANIPsFiltersVirtualAndPrefersPrimaryIPv4(t *testing.T) {
	ifaces := []netIfaceInfo{
		{Name: "Loopback", Flags: net.FlagUp | net.FlagLoopback, IPs: []net.IP{net.ParseIP("127.0.0.1")}},
		{Name: "Clash", Flags: net.FlagUp | net.FlagPointToPoint, IPs: []net.IP{net.ParseIP("198.18.0.1"), net.ParseIP("fdfe:dcba:9876::1")}},
		{Name: "VMware Network Adapter VMnet1", Flags: net.FlagUp, IPs: []net.IP{net.ParseIP("192.168.133.1")}},
		{Name: "VMware Network Adapter VMnet8", Flags: net.FlagUp, IPs: []net.IP{net.ParseIP("192.168.186.1")}},
		{Name: "Meta", Flags: net.FlagUp, IPs: []net.IP{net.ParseIP("198.18.0.1")}},
		{Name: "WLAN", Flags: net.FlagUp, IPs: []net.IP{
			net.ParseIP("240a:42b2:3c00:9fc6:696e:e031:ccb:df1f"),
			net.ParseIP("240a:42b2:3c00:9fc6:29f0:7efe:2837:c502"),
			net.ParseIP("10.241.0.205"),
		}},
		{Name: "Ethernet", Flags: net.FlagUp, IPs: []net.IP{net.ParseIP("192.168.1.50")}},
	}

	ips, hidden := selectLANIPs(ifaces, net.ParseIP("10.241.0.205"), 2)
	if hidden != 0 {
		t.Fatalf("expected hidden=0, got %d", hidden)
	}
	if len(ips) != 2 || ips[0].String() != "10.241.0.205" || ips[1].String() != "192.168.1.50" {
		t.Fatalf("unexpected LAN IPs: %v", ips)
	}
}

func TestSelectLANIPsFallsBackToGlobalIPv6WithBrackets(t *testing.T) {
	ifaces := []netIfaceInfo{
		{Name: "eth0", Flags: net.FlagUp, IPs: []net.IP{
			net.ParseIP("fdfe:dcba:9876::1"),
			net.ParseIP("240a:42b2:3c00:9fc6::10"),
		}},
	}
	ips, _ := selectLANIPs(ifaces, nil, 2)
	if len(ips) != 1 || ips[0].String() != "240a:42b2:3c00:9fc6::10" {
		t.Fatalf("expected single global IPv6, got %v", ips)
	}
	joined := net.JoinHostPort(ips[0].String(), "8080")
	if joined != "[240a:42b2:3c00:9fc6::10]:8080" {
		t.Fatalf("expected bracketed IPv6 host:port, got %q", joined)
	}
}

func TestRenderStartupBannerBoxAlignment(t *testing.T) {
	out := renderStartupBanner(bannerOptions{
		Scheme:        "http",
		BindAddr:      "0.0.0.0:8080",
		AdminPath:     "/manage-abc123",
		AdminUser:     "admin-573a1a0e66f3",
		AdminPassword: "secret-password-value",
		DataDir:       "data",
		VersionLabel:  "v2.17.0 (c378b6b)",
		OwnsConsole:   true,
		Color:         true,
		AccessURLs: [][2]string{
			{"本机 Local", "http://127.0.0.1:8080/manage-abc123/"},
			{"局域网 LAN", "http://10.241.0.205:8080/manage-abc123/"},
		},
	})

	lines := strings.Split(out, "\n")
	var boxWidths []int
	for _, line := range lines {
		if strings.Contains(line, "╭") || strings.Contains(line, "│") || strings.Contains(line, "╰") {
			boxWidths = append(boxWidths, displayWidth(line))
		}
	}
	if len(boxWidths) != 4 {
		t.Fatalf("expected 4 header box lines, got %d", len(boxWidths))
	}
	for i := 1; i < len(boxWidths); i++ {
		if boxWidths[i] != boxWidths[0] {
			t.Fatalf("misaligned header box widths: %v\n%s", boxWidths, out)
		}
	}

	// Verify all key-value values align at the exact same starting display column.
	var valueCols []int
	for _, marker := range []string{"http://127.0.0.1:8080", "http://10.241.0.205:8080", "admin-573a1a0e66f3", "secret-password-value", "0.0.0.0:8080"} {
		found := false
		for _, line := range lines {
			if idx := strings.Index(line, marker); idx >= 0 {
				valueCols = append(valueCols, displayWidth(line[:idx]))
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing expected value %q in banner:\n%s", marker, out)
		}
	}
	for i := 1; i < len(valueCols); i++ {
		if valueCols[i] != valueCols[0] {
			t.Fatalf("misaligned value columns: %v\n%s", valueCols, out)
		}
	}
}
