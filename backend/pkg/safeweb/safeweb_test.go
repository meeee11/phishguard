package safeweb

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestValidateURL_SchemeAndSSRFBlocks(t *testing.T) {
	for _, tc := range []struct {
		url     string
		wantErr bool
	}{
		{"", true}, {"example.com/path", true}, {"ftp://example.com", true},
		{"file:///etc/passwd", true}, {"javascript:alert(1)", true}, {"http:///path", true},
		{"http://93.184.216.34/path", false}, {"HTTPS://93.184.216.34", false},
		{"http://8.8.8.8/", false}, {"http://1.1.1.1/", false}, {"http://203.0.113.1/", false},
	} {
		if _, err := ValidateURL(tc.url); (err != nil) != tc.wantErr {
			t.Fatalf("ValidateURL(%q) err=%v wantErr=%v", tc.url, err, tc.wantErr)
		}
	}

	blocked := []string{
		"http://127.0.0.1/", "http://127.1.2.3/", "http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/", "http://192.168.1.1/", "http://172.16.0.1/", "http://0.0.0.0/", "http://0.1.2.3/",
		"http://100.64.0.1/", "http://100.100.100.200/", "http://192.0.0.1/", "http://240.0.0.1/", "http://255.255.255.255/",
		"http://[::1]/", "http://[::ffff:127.0.0.1]/", "http://[::ffff:100.100.100.200]/",
		"http://[64:ff9b::127.0.0.1]/", "http://[64:ff9b:1::10.0.0.1]/", "http://[100::1]/",
		"http://[fe80::1]/", "http://[fc00::1]/", "http://[ff02::1]/",
	}
	for _, u := range blocked {
		_, err := ValidateURL(u)
		if err == nil || !errorsIs(err, ErrBlockedURL) {
			t.Fatalf("ValidateURL(%q) err=%v, want ErrBlockedURL", u, err)
		}
	}
}

func errorsIs(err, target error) bool {
	for cur := err; cur != nil; {
		if cur == target {
			return true
		}
		u, ok := cur.(interface{ Unwrap() error })
		if !ok {
			break
		}
		cur = u.Unwrap()
	}
	return err != nil && strings.Contains(err.Error(), target.Error())
}

func TestIsPublicIP_Table(t *testing.T) {
	for _, tc := range []struct {
		ip      string
		wantPub bool
	}{
		{"8.8.8.8", true}, {"1.1.1.1", true}, {"100.128.0.1", true}, {"172.32.0.1", true}, {"2606:4700:4700::1111", true},
		{"127.0.0.1", false}, {"0.0.0.0", false}, {"10.1.1.1", false}, {"100.64.0.1", false}, {"100.100.100.200", false},
		{"100.127.255.254", false}, {"192.168.0.1", false}, {"172.16.5.5", false}, {"169.254.1.1", false},
		{"224.0.0.1", false}, {"240.0.0.1", false}, {"255.255.255.255", false},
		{"::1", false}, {"::ffff:100.100.100.200", false}, {"64:ff9b::169.254.169.254", false}, {"100::1", false}, {"fe80::1", false},
	} {
		if got := IsAllowedAddr(netip.MustParseAddr(tc.ip), false); got != tc.wantPub {
			t.Fatalf("IsAllowedAddr(%s, false)=%v want %v", tc.ip, got, tc.wantPub)
		}
	}
}

func TestClientAndTransportPolicies(t *testing.T) {
	for _, c := range []*http.Client{NewClient(), NewClientWithTimeout(2 * time.Minute)} {
		if _, err := c.Get("http://127.0.0.1:9/"); err == nil || !strings.Contains(err.Error(), "blocked") {
			t.Fatalf("expected loopback dial block, got %v", err)
		}
	}
	if NewOutboundTransport(OutboundPolicy{}).ResponseHeaderTimeout != 0 {
		t.Fatal("NewOutboundTransport must not set ResponseHeaderTimeout")
	}
	if NewProxyTransport().ResponseHeaderTimeout != ProxyResponseHeaderTimeout {
		t.Fatal("NewProxyTransport must set ProxyResponseHeaderTimeout")
	}
	if NewClientWithTimeout(2*time.Minute).Transport.(*http.Transport).ResponseHeaderTimeout != 0 {
		t.Fatal("client transport must not set ResponseHeaderTimeout")
	}
}

func TestOutboundPolicyPrivateAndMetadataBoundary(t *testing.T) {
	// AllowPrivate=true permits loopback and RFC1918, but ALWAYS blocks cloud metadata/link-local/CGNAT.
	for _, okIP := range []string{"127.0.0.1", "10.0.0.5", "192.168.1.10", "::1", "8.8.8.8"} {
		if !IsAllowedAddr(netip.MustParseAddr(okIP), true) {
			t.Fatalf("IsAllowedAddr(%s, allowPrivate=true) = false, want true", okIP)
		}
	}
	for _, blocked := range []string{"169.254.169.254", "100.64.0.1", "0.0.0.0", "224.0.0.1", "fe80::1", "::ffff:169.254.169.254"} {
		if IsAllowedAddr(netip.MustParseAddr(blocked), true) {
			t.Fatalf("IsAllowedAddr(%s, allowPrivate=true) = true, want false (always blocked)", blocked)
		}
		if _, err := ResolveHost(context.Background(), blocked, true); !errorsIs(err, ErrBlockedURL) {
			t.Fatalf("ResolveHost(%s, allowPrivate=true) err=%v, want ErrBlockedURL", blocked, err)
		}
	}
	privCli := NewOutboundClient(OutboundPolicy{AllowPrivate: true, Timeout: 2 * time.Second})
	if _, err := privCli.Get("http://169.254.169.254/latest/meta-data/"); !errorsIs(err, ErrBlockedURL) {
		t.Fatalf("AllowPrivate client must still block metadata IP, got %v", err)
	}
}

func TestStrictHTTPSClientAndValidRedirectTargetHardening(t *testing.T) {
	cli := NewStrictHTTPSClient(2 * time.Second)
	if _, err := cli.Get("http://example.com/"); !errorsIs(err, ErrBlockedURL) {
		t.Fatalf("NewStrictHTTPSClient must reject plain http:// on hop 0, got %v", err)
	}
	for _, bad := range []string{
		"http://[fe80::1%25eth0]/",
		"http://[::ffff:127.0.0.1]/",
		"http://127.0.0.1/admin",
		"http://169.254.169.254/latest",
	} {
		if ValidRedirectTarget(bad) {
			t.Fatalf("ValidRedirectTarget(%q) = true, want false", bad)
		}
	}
	if !ValidRedirectTarget("https://example.com/ok") {
		t.Fatal("ValidRedirectTarget(https://example.com/ok) = false, want true")
	}
}
