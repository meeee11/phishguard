// Package safeweb mitigates SSRF by blocking outbound requests to non-public IP ranges.
package safeweb

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	dnsLookupTimeout           = 5 * time.Second
	ProxyResponseHeaderTimeout = 10 * time.Second
)

var (
	// alwaysBlockedPrefixes covers cloud metadata, link-local, CGNAT, multicast,
	// unspecified, NAT64, Teredo, 6to4, and reserved ranges blocked even when
	// AllowPrivate is enabled for local/intranet drills.
	alwaysBlockedPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("224.0.0.0/4"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("::/128"),
		netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("ff00::/8"),
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001::/32"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("::/96"),
		netip.MustParsePrefix("fec0::/10"),
		netip.MustParsePrefix("::ffff:0:0:0/96"),
		netip.MustParsePrefix("fd00:ec2::254/128"),
	}
	ErrBlockedURL   = errors.New("blocked: URL target is not a public address")
	sharedTransport = NewOutboundTransport(OutboundPolicy{})
	transportMu     sync.Mutex
	transportCache  = map[transportCacheKey]*http.Transport{}
)

type transportCacheKey struct {
	allowPrivate          bool
	dialTimeout           time.Duration
	responseHeaderTimeout time.Duration
}

func cachedOutboundTransport(p OutboundPolicy) *http.Transport {
	if p.DisableKeepAlives || p.TLSServerName != "" {
		return NewOutboundTransport(p)
	}
	if !p.AllowPrivate && p.ResponseHeaderTimeout == 0 && p.DialTimeout == 0 {
		return sharedTransport
	}
	key := transportCacheKey{
		allowPrivate:          p.AllowPrivate,
		dialTimeout:           p.DialTimeout,
		responseHeaderTimeout: p.ResponseHeaderTimeout,
	}
	transportMu.Lock()
	defer transportMu.Unlock()
	if tr, ok := transportCache[key]; ok {
		return tr
	}
	if len(transportCache) >= 32 {
		// Prevent unbounded idle-connection leaks on uncached overflow transports.
		p.DisableKeepAlives = true
		return NewOutboundTransport(p)
	}
	tr := NewOutboundTransport(p)
	transportCache[key] = tr
	return tr
}

// OutboundPolicy defines unified SSRF, TLS, redirect, and timeout settings for
// server-initiated outbound HTTP/TCP connections (LLM, webhooks, proxy, probes).
type OutboundPolicy struct {
	AllowPrivate          bool
	HTTPSOnly             bool
	DisableRedirects      bool
	DisableKeepAlives     bool
	Timeout               time.Duration
	DialTimeout           time.Duration
	ResponseHeaderTimeout time.Duration
	TLSServerName         string
}

// IsAlwaysBlockedAddr reports whether addr falls in metadata, link-local, CGNAT,
// multicast, unspecified, or reserved translation ranges that are never safe to dial.
// Loopback addresses (127.0.0.0/8, ::1) are governed by allowPrivate rather than
// always-blocked prefixes (note ::/96 structurally contains ::1).
func IsAlwaysBlockedAddr(addr netip.Addr) bool {
	ip := addr.Unmap()
	if !ip.IsValid() || ip.Zone() != "" || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return true
	}
	if ip.IsLoopback() {
		return false
	}
	return slices.ContainsFunc(alwaysBlockedPrefixes, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// IsAllowedAddr reports whether addr is permitted under the given AllowPrivate policy.
// Cloud metadata and link-local addresses are ALWAYS blocked.
func IsAllowedAddr(addr netip.Addr, allowPrivate bool) bool {
	ip := addr.Unmap()
	if IsAlwaysBlockedAddr(ip) {
		return false
	}
	if !allowPrivate && (ip.IsLoopback() || ip.IsPrivate()) {
		return false
	}
	return true
}

// ResolveHost resolves host (literal IP or DNS name) and enforces IsAllowedAddr
// on every returned address.
func ResolveHost(ctx context.Context, host string, allowPrivate bool) ([]netip.Addr, error) {
	if host = strings.Trim(strings.TrimSpace(host), "[]"); host == "" {
		return nil, errors.New("empty host")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if addr.Zone() != "" || !IsAllowedAddr(addr, allowPrivate) {
			return nil, fmt.Errorf("%w: %s", ErrBlockedURL, addr)
		}
		return []netip.Addr{addr}, nil
	}
	lookupCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		lookupCtx, cancel = context.WithTimeout(ctx, dnsLookupTimeout)
		defer cancel()
	}
	addrs, err := net.DefaultResolver.LookupNetIP(lookupCtx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("resolve host %q: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("resolve host %q: no IP addresses returned", host)
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		a = a.Unmap()
		if !IsAllowedAddr(a, allowPrivate) {
			return nil, fmt.Errorf("%w: %s -> %s", ErrBlockedURL, host, a)
		}
		out = append(out, a)
	}
	return out, nil
}

// NewOutboundTransport constructs an http.Transport whose DialContext validates
// every resolved IP against policy before connecting (immune to DNS rebinding).
func NewOutboundTransport(p OutboundPolicy) *http.Transport {
	dialTimeout := p.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = 10 * time.Second
	}
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			addrs, err := ResolveHost(ctx, host, p.AllowPrivate)
			if err != nil {
				return nil, err
			}
			var dialErr error
			for _, a := range addrs {
				if conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(a.String(), port)); err == nil {
					return conn, nil
				} else {
					dialErr = err
				}
			}
			if dialErr == nil {
				dialErr = fmt.Errorf("%w: no dialable address for %s", ErrBlockedURL, host)
			}
			return nil, dialErr
		},
		DisableKeepAlives:     p.DisableKeepAlives,
		ResponseHeaderTimeout: p.ResponseHeaderTimeout,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if p.TLSServerName != "" {
		tr.TLSClientConfig = &tls.Config{ServerName: p.TLSServerName, MinVersion: tls.VersionTLS12}
	}
	return tr
}

type httpsOnlyRoundTripper struct {
	base http.RoundTripper
}

func (rt httpsOnlyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil || !strings.EqualFold(req.URL.Scheme, "https") {
		scheme := ""
		if req != nil && req.URL != nil {
			scheme = req.URL.Scheme
		}
		return nil, fmt.Errorf("%w: https required, got %q", ErrBlockedURL, scheme)
	}
	return rt.base.RoundTrip(req)
}

// NewOutboundClient constructs an http.Client governed by OutboundPolicy.
func NewOutboundClient(p OutboundPolicy) *http.Client {
	checkRedirect := SafeCheckRedirect(p.HTTPSOnly)
	if p.DisableRedirects {
		checkRedirect = NoRedirectCheck
	}
	var tr http.RoundTripper = cachedOutboundTransport(p)
	if p.HTTPSOnly {
		tr = httpsOnlyRoundTripper{base: tr}
	}
	return &http.Client{
		Transport:     tr,
		Timeout:       p.Timeout,
		CheckRedirect: checkRedirect,
	}
}

func ValidateURL(rawURL string) (*url.URL, error) {
	return ValidateURLContext(context.Background(), rawURL)
}

func ValidateURLContext(ctx context.Context, rawURL string) (*url.URL, error) {
	if strings.TrimSpace(rawURL) == "" {
		return nil, errors.New("empty URL")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse url: %w", err)
	}
	if s := strings.ToLower(u.Scheme); s != "http" && s != "https" {
		return nil, fmt.Errorf("scheme %q not allowed", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("missing host")
	}
	if _, err := resolvePublicHost(ctx, host); err != nil {
		return nil, err
	}
	return u, nil
}

func SafeCheckRedirect(httpsOnly bool) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if len(via) > 0 {
			prev := via[len(via)-1].URL
			if httpsOnly && !strings.EqualFold(req.URL.Scheme, "https") {
				return fmt.Errorf("%w: redirect downgraded to %s", ErrBlockedURL, req.URL.Scheme)
			}
			if strings.EqualFold(prev.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
				return fmt.Errorf("%w: HTTPS to HTTP redirect blocked", ErrBlockedURL)
			}
			if !strings.EqualFold(prev.Host, req.URL.Host) {
				req.Header.Del("Authorization")
				req.Header.Del("X-Api-Key")
				req.Header.Del("Cookie")
			}
		}
		return nil
	}
}

func NoRedirectCheck(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func NewClient() *http.Client { return NewClientWithTimeout(30 * time.Second) }
func NewClientWithTimeout(timeout time.Duration) *http.Client {
	return NewOutboundClient(OutboundPolicy{Timeout: timeout})
}
func NewStrictHTTPSClient(timeout time.Duration) *http.Client {
	return NewOutboundClient(OutboundPolicy{HTTPSOnly: true, Timeout: timeout})
}

func NewProxyTransport() *http.Transport {
	return NewOutboundTransport(OutboundPolicy{ResponseHeaderTimeout: ProxyResponseHeaderTimeout})
}

func ValidRedirectTarget(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\r\n\x00") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	sc := strings.ToLower(u.Scheme)
	if sc != "http" && sc != "https" {
		return false
	}
	host := strings.Trim(strings.TrimSpace(u.Hostname()), "[]")
	if host == "" || strings.ContainsAny(host, " \t\\%") {
		return false
	}
	lowerHost := strings.ToLower(strings.TrimSuffix(host, "."))
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") {
		return false
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Zone() == "" && IsAllowedAddr(addr, false)
	}
	return true
}

func resolvePublicHost(ctx context.Context, host string) ([]net.IP, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	addrs, err := ResolveHost(ctx, host, false)
	if err != nil {
		return nil, err
	}
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, net.IP(a.AsSlice()))
	}
	return out, nil
}
