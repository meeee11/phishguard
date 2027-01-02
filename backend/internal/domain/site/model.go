package site

import (
	"cmp"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"phishguard/internal/doctime"
	"phishguard/internal/util"
	"phishguard/pkg/safeweb"
)

type (
	ServingMode   string
	ServiceStatus string
	Scheme        string
)

const (
	ServingModePort, ServingModeDomain                                 ServingMode   = "port", "domain"
	ServiceStatusRunning, ServiceStatusStopped                         ServiceStatus = "running", "stopped"
	SchemeHTTP, SchemeHTTPS                                            Scheme        = "http", "https"
	MaxAssetBytes                                                                    = 10 << 20
	DefaultPrefixOpen, DefaultPrefixClick, DefaultPrefixQR                           = "o", "r", "qr"
	DefaultPrefixFlow, DefaultPrefixEvent, DefaultPrefixAssets                       = "flow", "event", "assets"
	FallbackModeNotFound, FallbackModeRedirect, FallbackModeHTML                     = "not_found", "redirect", "html"
	DeniedActionFallback, DeniedActionNotFound, DeniedActionRedirect                 = "fallback", "not_found", "redirect"
	MountKindScenario, MountKindStaticText, MountKindRedirect                        = "scenario", "static_text", "redirect"
	IngressModeDirect, IngressModeReverseProxy                                       = "direct", "reverse_proxy"
	IngressModeQuickTunnel, IngressModeNamedTunnel                                   = "quick_tunnel", "named_tunnel"
	MaxResponseHeaders, MaxRouteMounts, MaxPolicyRules                               = 32, 32, 256
	MaxFallbackHTMLBytes, MaxMountBodyBytes                                          = 64 * 1024, 64 * 1024
	MaxCallbackRules, MaxCallbackRedactKeys, MaxCallbackCaptureHeaders               = 32, 32, 16
	DefaultCallbackBodyBytes, MaxCallbackBodyBytes                                   = 4096, 16384
	DefaultCallbackRatePerMin, MaxCallbackRatePerMin                                 = 120, 1200
	MaxCallbackResponseBytes                                                         = 16384
	maxPrefixLen, maxPrefixDepth, maxMountPrefixLen, maxMountDepth                   = 64, 3, 128, 6
	maxHeaderNameLen, maxHeaderValueLen, maxRegionRunes                              = 128, 2048, 64
	maxContentTypeLen                                                                = 128
)

var (
	assetNameRE      = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,119}$`)
	routeSegmentRE   = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?$`)
	httpTokenRE      = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+\\-.^_`|~]+$")
	paramNameRE      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	allowedCBMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"}

	defaultRoutePrefixes = RoutePrefixes{
		Open: DefaultPrefixOpen, Click: DefaultPrefixClick, QR: DefaultPrefixQR,
		Flow: DefaultPrefixFlow, Event: DefaultPrefixEvent, Assets: DefaultPrefixAssets,
	}
	forbiddenResponseHeaders = map[string]bool{
		"connection": true, "keep-alive": true, "proxy-authenticate": true, "proxy-authorization": true,
		"te": true, "trailer": true, "transfer-encoding": true, "upgrade": true,
		"content-length": true, "content-encoding": true, "host": true, "set-cookie": true, "location": true,
		"vary": true,
	}
	staticReservedPrefixSegments = map[string]bool{"favicon.ico": true, "healthz": true, ".well-known": true}
	DefaultVictimRoutePrefixes   = []string{DefaultPrefixAssets, DefaultPrefixEvent, "favicon.ico", DefaultPrefixFlow, "healthz", DefaultPrefixOpen, DefaultPrefixQR, DefaultPrefixClick}
)

type SiteService struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	BindAddr         string          `json:"bind_addr"`
	Port             int             `json:"port"`
	ServingMode      string          `json:"serving_mode"`
	Scheme           string          `json:"scheme"`
	Hostnames        []string        `json:"hostnames"`
	ScenarioID       string          `json:"scenario_id"`
	ScenarioName     string          `json:"scenario_name,omitempty"`
	PublicURL        string          `json:"public_url"`
	FaviconAssetID   string          `json:"favicon_asset_id"`
	Status           string          `json:"status"`
	Config           Config          `json:"config,omitempty"`
	HasCFTunnelToken bool            `json:"has_cf_tunnel_token,omitempty"`
	TunnelState      string          `json:"tunnel_state,omitempty"`
	TunnelMode       string          `json:"tunnel_mode,omitempty"`
	TunnelURL        string          `json:"tunnel_url,omitempty"`
	Requests         int64           `json:"requests"`
	Submissions      int64           `json:"submissions"`
	StartedAt        string          `json:"started_at,omitempty"`
	CreatedAt        doctime.Instant `json:"created_at"`
	UpdatedAt        doctime.Instant `json:"updated_at"`
}

// EffectiveScheme returns "https" when Scheme is explicitly HTTPS, otherwise "http".
func (s SiteService) EffectiveScheme() string {
	if strings.EqualFold(strings.TrimSpace(s.Scheme), string(SchemeHTTPS)) {
		return string(SchemeHTTPS)
	}
	return string(SchemeHTTP)
}

// BaseURL computes the site's externally reachable base URL (without trailing slash).
// When fallbackLoopback is true, wildcard/empty bind addresses resolve to 127.0.0.1
// (suitable for local preview); when false, wildcard addresses return "".
func (s SiteService) BaseURL(fallbackLoopback bool) string {
	if pub := strings.TrimRight(strings.TrimSpace(s.PublicURL), "/"); pub != "" {
		return pub
	}
	if s.ServingMode == string(ServingModeDomain) && len(s.Hostnames) > 0 {
		if host := strings.TrimSpace(s.Hostnames[0]); host != "" {
			return s.EffectiveScheme() + "://" + host
		}
	}
	host := strings.TrimSpace(s.BindAddr)
	trimmed := strings.Trim(host, "[]")
	isWildcard := trimmed == "*" || (trimmed != "" && net.ParseIP(trimmed) != nil && net.ParseIP(trimmed).IsUnspecified())
	if trimmed == "" {
		if !fallbackLoopback {
			return ""
		}
		host = "127.0.0.1"
	} else if isWildcard {
		if !fallbackLoopback {
			return ""
		}
		host = "127.0.0.1"
	}
	if s.Port <= 0 {
		return ""
	}
	return s.EffectiveScheme() + "://" + net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(s.Port))
}

type Stats struct {
	Total           int   `json:"total"`
	Running         int   `json:"running"`
	Requests        int64 `json:"requests"`
	RequestsWeek    int64 `json:"requests_week"`
	Submissions     int64 `json:"submissions"`
	SubmissionsWeek int64 `json:"submissions_week"`
}

type SiteVisitLog struct {
	ID            string          `json:"id"`
	SiteServiceID string          `json:"site_service_id"`
	IP            string          `json:"ip"`
	UserAgent     string          `json:"user_agent"`
	Referer       string          `json:"referer"`
	Path          string          `json:"path"`
	TargetEmail   string          `json:"target_email,omitempty"`
	PersonID      string          `json:"person_id,omitempty"`
	CreatedAt     doctime.Instant `json:"created_at"`
	Method        string          `json:"method"`
	Status        int             `json:"status"`
	DurationMs    int64           `json:"duration_ms"`
	Bytes         int             `json:"bytes"`
	Host          string          `json:"host"`
	XFF           string          `json:"xff,omitempty"`
	Tracked       bool            `json:"tracked"`
}

type TimelineItem struct {
	CreatedAt    doctime.Instant `json:"created_at"`
	Source       string          `json:"source"`
	EventType    string          `json:"event_type,omitempty"`
	Path         string          `json:"path,omitempty"`
	Email        string          `json:"email,omitempty"`
	IP           string          `json:"ip,omitempty"`
	UserAgent    string          `json:"user_agent,omitempty"`
	Referer      string          `json:"referer,omitempty"`
	Tracked      bool            `json:"tracked"`
	Method       string          `json:"method,omitempty"`
	Status       int             `json:"status,omitempty"`
	DurationMs   int64           `json:"duration_ms,omitempty"`
	Bytes        int             `json:"bytes,omitempty"`
	Host         string          `json:"host,omitempty"`
	XFF          string          `json:"xff,omitempty"`
	MetadataJSON string          `json:"metadata_json,omitempty"`
}

type CertStatus struct {
	Hostname string `json:"hostname"`
	Source   string `json:"source"`
	NotAfter string `json:"not_after,omitempty"`
	DaysLeft int    `json:"days_left,omitempty"`
}

type SiteAsset struct {
	ID          string          `json:"id"`
	SiteID      string          `json:"site_id"`
	Name        string          `json:"name"`
	ContentType string          `json:"content_type"`
	SizeBytes   int64           `json:"size_bytes"`
	SHA256      string          `json:"sha256"`
	StorageName string          `json:"-"`
	CreatedAt   doctime.Instant `json:"created_at"`
}

type DeletionImpact struct {
	VisitLogs        int   `json:"visit_logs"`
	Assets           int   `json:"assets"`
	AssetBytes       int64 `json:"asset_bytes"`
	CampaignsBound   int   `json:"campaigns_bound"`
	CallbackCaptures int   `json:"callback_captures"`
}

type DashboardSummary struct {
	Total, RunningTotal int
	Recent              []SiteService
}

type CallbackCaptureRule struct {
	Path                string   `json:"path" mcp:"desc=Allowlisted callback path (exact like /cb/oauth or prefix wildcard like /cb/*)"`
	Methods             []string `json:"methods,omitempty" mcp:"optional;desc=Allowed HTTP methods (default GET, POST)"`
	CaptureBody         bool     `json:"capture_body,omitempty" mcp:"optional;desc=Capture request body (capped at max_body_bytes and auto-redacted)"`
	MaxBodyBytes        int      `json:"max_body_bytes,omitempty" mcp:"optional;desc=Max captured body bytes (default 4096, max 16384)"`
	CaptureHeaders      []string `json:"capture_headers,omitempty" mcp:"optional;desc=Explicit header names to capture (sensitive headers are auto-redacted)"`
	TokenParam          string   `json:"token_param,omitempty" mcp:"optional;desc=Query parameter name carrying target tracking token for attribution (default t)"`
	CORSAllowOrigin     string   `json:"cors_allow_origin,omitempty" mcp:"optional;desc=Optional CORS header: empty (off), *, reflect (echo Origin + credentials), or explicit https://origin"`
	ResponseStatus      int      `json:"response_status,omitempty" mcp:"optional;desc=HTTP response status (default 200 or 302 when redirect_url set)"`
	ResponseContentType string   `json:"response_content_type,omitempty" mcp:"optional;desc=Response Content-Type (default application/json)"`
	ResponseBody        string   `json:"response_body,omitempty" mcp:"optional;desc=Optional response body (default {\"ok\":true})"`
	RedirectURL         string   `json:"redirect_url,omitempty" mcp:"optional;desc=Optional 3xx redirect target after capturing callback"`
	Note                string   `json:"note,omitempty" mcp:"optional;desc=Operator label or drill note"`
}

type CallbackCaptureConfig struct {
	Enabled      bool                  `json:"enabled" mcp:"desc=Explicit switch enabling allowlisted callback capture on this site"`
	MaxPerMinute int                   `json:"max_per_minute,omitempty" mcp:"optional;desc=Per-site callback rate limit per minute (default 120, max 1200)"`
	RedactKeys   []string              `json:"redact_keys,omitempty" mcp:"optional;desc=Additional sensitive param/field keys to auto-redact"`
	Rules        []CallbackCaptureRule `json:"rules,omitempty" mcp:"optional;desc=Allowlisted callback path rules"`
}

type CallbackCapture struct {
	ID            string          `json:"id"`
	SiteServiceID string          `json:"site_service_id"`
	RulePath      string          `json:"rule_path"`
	Method        string          `json:"method"`
	RequestPath   string          `json:"request_path"`
	QueryJSON     string          `json:"query_json"`
	HeadersJSON   string          `json:"headers_json"`
	BodyPreview   string          `json:"body_preview"`
	BodyBytes     int             `json:"body_bytes"`
	BodyTruncated bool            `json:"body_truncated"`
	ContentType   string          `json:"content_type"`
	RedactedKeys  []string        `json:"redacted_keys,omitempty"`
	SourceIP      string          `json:"source_ip"`
	UserAgent     string          `json:"user_agent"`
	Referer       string          `json:"referer"`
	Origin        string          `json:"origin"`
	CampaignID    string          `json:"campaign_id,omitempty"`
	TargetID      string          `json:"target_id,omitempty"`
	TokenID       string          `json:"token_id,omitempty"`
	TargetEmail   string          `json:"target_email,omitempty"`
	Attributed    bool            `json:"attributed"`
	CreatedAt     doctime.Instant `json:"created_at"`
}

type Config struct {
	RoutePrefixes   RoutePrefixes         `json:"route_prefixes,omitempty,omitzero"`
	ResponseHeaders []HeaderKV            `json:"response_headers,omitempty"`
	Fallback        FallbackConfig        `json:"fallback,omitempty,omitzero"`
	AccessPolicy    AccessPolicy          `json:"access_policy,omitempty,omitzero"`
	Mounts          []RouteMount          `json:"mounts,omitempty"`
	Ingress         IngressConfig         `json:"ingress,omitempty,omitzero"`
	CallbackCapture CallbackCaptureConfig `json:"callback_capture,omitempty,omitzero"`
	EntryLink       EntryLinkConfig       `json:"entry_link,omitempty,omitzero"`
}

type RoutePrefixes struct {
	Open        string `json:"open,omitempty"`
	Click       string `json:"click,omitempty"`
	QR          string `json:"qr,omitempty"`
	Flow        string `json:"flow,omitempty"`
	Event       string `json:"event,omitempty"`
	Assets      string `json:"assets,omitempty"`
	HideHealthz bool   `json:"hide_healthz,omitempty"`
}

type HeaderKV struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type FallbackConfig struct {
	Mode             string `json:"mode,omitempty" mcp:"optional;enum=not_found|redirect|html"`
	RedirectURL      string `json:"redirect_url,omitempty"`
	StatusCode       int    `json:"status_code,omitempty"`
	HTML             string `json:"html,omitempty"`
	AfterCampaignEnd bool   `json:"after_campaign_end,omitempty"`
}

type AccessPolicy struct {
	AllowCIDRs        []string `json:"allow_cidrs,omitempty"`
	DenyCIDRs         []string `json:"deny_cidrs,omitempty"`
	AllowRegions      []string `json:"allow_regions,omitempty"`
	DenyRegions       []string `json:"deny_regions,omitempty"`
	ActiveFrom        int64    `json:"active_from,omitempty"`
	ActiveUntil       int64    `json:"active_until,omitempty"`
	OnDenied          string   `json:"on_denied,omitempty" mcp:"optional;enum=fallback|not_found|redirect"`
	DeniedRedirectURL string   `json:"denied_redirect_url,omitempty"`
}

type RouteMount struct {
	PathPrefix  string `json:"path_prefix"`
	Kind        string `json:"kind" mcp:"enum=scenario|static_text|redirect"`
	ScenarioID  string `json:"scenario_id,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Body        string `json:"body,omitempty"`
	RedirectURL string `json:"redirect_url,omitempty"`
	StatusCode  int    `json:"status_code,omitempty"`
}

type IngressConfig struct {
	TunnelMode          string `json:"tunnel_mode,omitempty" mcp:"optional;enum=direct|reverse_proxy|quick_tunnel|named_tunnel"`
	TrustProxyHeader    bool   `json:"trust_proxy_header,omitempty"`
	TunnelAutoStart     bool   `json:"tunnel_auto_start,omitempty"`
	TunnelProtocol      string `json:"tunnel_protocol,omitempty" mcp:"optional;enum=http2|quic"`
	TunnelSyncPublicURL bool   `json:"tunnel_sync_public_url,omitempty"`
}

type VhostPortsConfig struct {
	HTTPPort int `json:"http_port"`
	TLSPort  int `json:"tls_port"`
}

type SimulateRequest struct {
	IP        string `json:"ip"`
	Path      string `json:"path"`
	Method    string `json:"method,omitempty"`
	UserAgent string `json:"user_agent,omitempty"`
	HasToken  bool   `json:"has_token,omitempty"`
	At        int64  `json:"at,omitempty"`
}

type SimulateResult struct {
	Allowed         bool       `json:"allowed"`
	Action          string     `json:"action"`
	Reason          string     `json:"reason,omitempty"`
	MatchedRule     string     `json:"matched_rule,omitempty"`
	TargetPath      string     `json:"target_path,omitempty"`
	StatusCode      int        `json:"status_code"`
	RedirectURL     string     `json:"redirect_url,omitempty"`
	GeoLocation     string     `json:"geo_location,omitempty"`
	ResponseHeaders []HeaderKV `json:"response_headers,omitempty"`
}

type ConfigError struct{ Field, Message string }

func (e *ConfigError) Error() string { return e.Message }

func NormalizeHostname(raw string) string {
	n := len(raw)
	if n == 0 {
		return ""
	}
	if raw[0] > ' ' && raw[n-1] > ' ' && raw[n-1] != '.' {
		clean := true
		for i := 0; i < n && clean; i++ {
			c := raw[i]
			clean = c != ':' && c < 0x80 && !(c >= 'A' && c <= 'Z')
		}
		if clean {
			return raw
		}
	}
	host := strings.TrimSpace(raw)
	if strings.IndexByte(host, ':') >= 0 {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
	}
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

func NormalizeHostnames(in []string) []string {
	return dedupeStrings(in, NormalizeHostname, nil, false)
}
func ValidAssetName(name string) bool { return assetNameRE.MatchString(name) }

func (c *Config) Normalize() {
	if c == nil {
		return
	}
	p, a := &c.RoutePrefixes, &c.AccessPolicy
	p.Open, p.Click, p.QR = normalizePrefix(p.Open), normalizePrefix(p.Click), normalizePrefix(p.QR)
	p.Flow, p.Event, p.Assets = normalizePrefix(p.Flow), normalizePrefix(p.Event), normalizePrefix(p.Assets)
	for i := range c.ResponseHeaders {
		c.ResponseHeaders[i].Name, c.ResponseHeaders[i].Value = trimHT(c.ResponseHeaders[i].Name), trimHT(c.ResponseHeaders[i].Value)
	}
	if len(c.ResponseHeaders) == 0 {
		c.ResponseHeaders = nil
	}
	c.Fallback.Mode, c.Fallback.RedirectURL = lowerTrim(c.Fallback.Mode), strings.TrimSpace(c.Fallback.RedirectURL)
	a.AllowCIDRs, a.DenyCIDRs = dedupeStrings(a.AllowCIDRs, trimHT, nil, true), dedupeStrings(a.DenyCIDRs, trimHT, nil, true)
	a.AllowRegions, a.DenyRegions = dedupeStrings(a.AllowRegions, trimHT, nil, true), dedupeStrings(a.DenyRegions, trimHT, nil, true)
	a.OnDenied, a.DeniedRedirectURL = lowerTrim(a.OnDenied), strings.TrimSpace(a.DeniedRedirectURL)
	for i := range c.Mounts {
		m := &c.Mounts[i]
		m.PathPrefix, m.Kind = normalizeMountPrefix(m.PathPrefix), lowerTrim(m.Kind)
		m.ScenarioID, m.ContentType, m.RedirectURL = strings.TrimSpace(m.ScenarioID), trimHT(m.ContentType), strings.TrimSpace(m.RedirectURL)
	}
	if len(c.Mounts) == 0 {
		c.Mounts = nil
	}
	c.Ingress.TunnelMode, c.Ingress.TunnelProtocol = lowerTrim(c.Ingress.TunnelMode), lowerTrim(c.Ingress.TunnelProtocol)
	c.CallbackCapture.Normalize()
	c.EntryLink.Normalize()
}

func (cb *CallbackCaptureConfig) Normalize() {
	if cb == nil {
		return
	}
	cb.RedactKeys = dedupeStrings(cb.RedactKeys, lowerTrim, nil, true)
	for i := range cb.Rules {
		r := &cb.Rules[i]
		r.Path = normalizeCallbackPath(r.Path)
		r.Methods = dedupeStrings(r.Methods, func(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }, nil, true)
		r.CaptureHeaders = dedupeStrings(r.CaptureHeaders, trimHT, strings.ToLower, true)
		r.TokenParam = strings.TrimSpace(r.TokenParam)
		r.CORSAllowOrigin = strings.TrimSpace(r.CORSAllowOrigin)
		r.ResponseContentType = trimHT(r.ResponseContentType)
		r.RedirectURL = strings.TrimSpace(r.RedirectURL)
		r.Note = strings.TrimSpace(r.Note)
	}
	if len(cb.Rules) == 0 {
		cb.Rules = nil
	}
}

func normalizeCallbackPath(raw string) string {
	s := trimHT(raw)
	if s == "" {
		return ""
	}
	wildcard := strings.HasSuffix(s, "/*")
	if wildcard {
		s = strings.TrimSuffix(s, "/*")
	}
	s = "/" + strings.Trim(s, "/")
	if wildcard {
		if s == "/" {
			return "/*"
		}
		return s + "/*"
	}
	return s
}

func (c Config) IsDefault() bool {
	if c.EntryLink.Enabled || len(c.EntryLink.Formats) > 0 || c.EntryLink.SessionMode != "" || c.EntryLink.URLParam != "" {
		return false
	}
	if len(c.ResponseHeaders) > 0 || len(c.Mounts) > 0 || c.EffectivePrefixes() != defaultRoutePrefixes ||
		c.CallbackCapture.Enabled || len(c.CallbackCapture.Rules) > 0 || len(c.CallbackCapture.RedactKeys) > 0 || c.CallbackCapture.MaxPerMinute != 0 {
		return false
	}
	f, a, in := c.Fallback, c.AccessPolicy, c.Ingress
	switch {
	case !slices.Contains([]string{"", FallbackModeNotFound}, lowerTrim(f.Mode)),
		strings.TrimSpace(f.RedirectURL) != "" || f.StatusCode != 0 || f.HTML != "" || f.AfterCampaignEnd,
		hasNonEmptyItem(a.AllowCIDRs, a.DenyCIDRs, a.AllowRegions, a.DenyRegions),
		a.ActiveFrom != 0 || a.ActiveUntil != 0 || strings.TrimSpace(a.DeniedRedirectURL) != "",
		!slices.Contains([]string{"", DeniedActionFallback}, lowerTrim(a.OnDenied)),
		!slices.Contains([]string{"", IngressModeDirect}, lowerTrim(in.TunnelMode)),
		!slices.Contains([]string{"", "http2"}, lowerTrim(in.TunnelProtocol)):
		return false
	}
	return !in.TrustProxyHeader && !in.TunnelAutoStart && !in.TunnelSyncPublicURL
}

func (c Config) EffectivePrefixes() RoutePrefixes {
	p := c.RoutePrefixes
	p.Open, p.Click, p.QR = cmp.Or(normalizePrefix(p.Open), DefaultPrefixOpen), cmp.Or(normalizePrefix(p.Click), DefaultPrefixClick), cmp.Or(normalizePrefix(p.QR), DefaultPrefixQR)
	p.Flow, p.Event, p.Assets = cmp.Or(normalizePrefix(p.Flow), DefaultPrefixFlow), cmp.Or(normalizePrefix(p.Event), DefaultPrefixEvent), cmp.Or(normalizePrefix(p.Assets), DefaultPrefixAssets)
	return p
}

func (c Config) ReservedPrefixes() []string {
	p := c.EffectivePrefixes()
	raw := []string{p.Assets, p.Event, "favicon.ico", p.Flow, p.Open, p.QR, p.Click}
	if !p.HideHealthz {
		raw = append(raw, "healthz")
	}
	out := dedupeStrings(raw, func(s string) string { return s }, strings.ToLower, false)
	slices.Sort(out)
	return out
}

func (c Config) ValidatePrefixes() error {
	p := c.EffectivePrefixes()
	entries := [6][2]string{{"open", p.Open}, {"click", p.Click}, {"qr", p.QR}, {"flow", p.Flow}, {"event", p.Event}, {"assets", p.Assets}}
	for i, e := range entries {
		label := "route prefix " + e[0]
		if e[1] == "" {
			return newConfigError("config.route_prefixes", "%s cannot be empty", label)
		}
		segs, err := validatePathSegments("config.route_prefixes", label, e[1], len(e[1]), maxPrefixLen, maxPrefixDepth)
		if err != nil {
			return err
		}
		if staticReservedPrefixSegments[strings.ToLower(segs[0])] {
			return newConfigError("config.route_prefixes", "%s collides with reserved segment %q", label, segs[0])
		}
		ai := strings.ToLower(e[1])
		for _, prev := range entries[:i] {
			aj := strings.ToLower(prev[1])
			if ai == aj {
				return newConfigError("config.route_prefixes", "duplicate route prefix %q used by %s and %s", prev[1], prev[0], e[0])
			}
			if prefixesOverlap(ai, aj) {
				return newConfigError("config.route_prefixes", "overlapping route prefixes %q (%s) and %q (%s)", prev[1], prev[0], e[1], e[0])
			}
		}
	}
	return nil
}

func (c Config) Validate() error {
	cp := c
	cp.ResponseHeaders, cp.Mounts = slices.Clone(c.ResponseHeaders), slices.Clone(c.Mounts)
	cp.CallbackCapture.Rules = slices.Clone(c.CallbackCapture.Rules)
	cp.CallbackCapture.RedactKeys = slices.Clone(c.CallbackCapture.RedactKeys)
	if len(c.EntryLink.Formats) > 0 {
		cp.EntryLink.Formats = make(map[string]string, len(c.EntryLink.Formats))
		for name, tpl := range c.EntryLink.Formats {
			cp.EntryLink.Formats[name] = tpl
		}
	}
	cp.Normalize()
	if err := cp.ValidatePrefixes(); err != nil {
		return err
	}
	if err := cp.validateResponseHeaders(); err != nil {
		return err
	}
	switch f := cp.Fallback; {
	case !slices.Contains([]string{"", FallbackModeNotFound, FallbackModeRedirect, FallbackModeHTML}, f.Mode):
		return newConfigError("config.fallback", "invalid fallback mode %q", f.Mode)
	case f.StatusCode != 0 && (f.StatusCode < 200 || f.StatusCode > 599):
		return newConfigError("config.fallback", "fallback status_code must be between 200 and 599")
	case f.StatusCode != 0 && f.Mode == FallbackModeRedirect && (f.StatusCode < 300 || f.StatusCode > 399):
		return newConfigError("config.fallback", "redirect fallback status_code must be between 300 and 399")
	case f.Mode == FallbackModeRedirect && f.RedirectURL == "":
		return newConfigError("config.fallback", "redirect_url is required when fallback mode is redirect")
	case f.RedirectURL != "" && !safeweb.ValidRedirectTarget(f.RedirectURL):
		return newConfigError("config.fallback", "invalid or blocked fallback redirect_url %q", f.RedirectURL)
	case len(f.HTML) > MaxFallbackHTMLBytes:
		return newConfigError("config.fallback", "fallback html exceeds %d bytes", MaxFallbackHTMLBytes)
	}
	if err := cp.validateAccessPolicy(); err != nil {
		return err
	}
	if err := cp.validateMounts(); err != nil {
		return err
	}
	if err := cp.validateCallbackCapture(); err != nil {
		return err
	}
	if err := cp.validateEntryLink(); err != nil {
		return err
	}
	switch in := cp.Ingress; {
	case !slices.Contains([]string{"", IngressModeDirect, IngressModeReverseProxy, IngressModeQuickTunnel, IngressModeNamedTunnel}, in.TunnelMode):
		return newConfigError("config.ingress", "invalid tunnel_mode %q", in.TunnelMode)
	case !slices.Contains([]string{"", "http2", "quic"}, in.TunnelProtocol):
		return newConfigError("config.ingress", "invalid tunnel_protocol %q", in.TunnelProtocol)
	}
	return nil
}

func (c Config) validateResponseHeaders() error {
	if len(c.ResponseHeaders) > MaxResponseHeaders {
		return newConfigError("config.response_headers", "at most %d custom response headers are allowed", MaxResponseHeaders)
	}
	seen := make(map[string]bool, len(c.ResponseHeaders))
	for _, h := range c.ResponseHeaders {
		lower := strings.ToLower(h.Name)
		switch {
		case h.Name == "":
			return newConfigError("config.response_headers", "response header name is required")
		case len(h.Name) > maxHeaderNameLen || !httpTokenRE.MatchString(h.Name):
			return newConfigError("config.response_headers", "invalid response header name %q", h.Name)
		case forbiddenResponseHeaders[lower]:
			return newConfigError("config.response_headers", "response header %q is forbidden", h.Name)
		case seen[lower]:
			return newConfigError("config.response_headers", "duplicate response header %q", h.Name)
		case len(h.Value) > maxHeaderValueLen:
			return newConfigError("config.response_headers", "response header %q value exceeds %d bytes", h.Name, maxHeaderValueLen)
		case containsControlBytes(h.Value):
			return newConfigError("config.response_headers", "response header %q value contains forbidden control characters", h.Name)
		}
		seen[lower] = true
	}
	return nil
}

func (c Config) validateAccessPolicy() error {
	a := c.AccessPolicy
	for _, l := range []struct {
		name  string
		items []string
		cidr  bool
	}{{"allow_cidrs", a.AllowCIDRs, true}, {"deny_cidrs", a.DenyCIDRs, true}, {"allow_regions", a.AllowRegions, false}, {"deny_regions", a.DenyRegions, false}} {
		if len(l.items) > MaxPolicyRules {
			return newConfigError("config.access_policy", "%s exceeds maximum of %d entries", l.name, MaxPolicyRules)
		}
		for _, raw := range l.items {
			if l.cidr {
				if strings.Contains(raw, "/") {
					if _, err := netip.ParsePrefix(raw); err != nil {
						return newConfigError("config.access_policy", "invalid CIDR %q in %s", raw, l.name)
					}
				} else if _, err := netip.ParseAddr(raw); err != nil {
					return newConfigError("config.access_policy", "invalid IP %q in %s", raw, l.name)
				}
			} else if utf8.RuneCountInString(raw) > maxRegionRunes || containsControlBytes(raw) {
				return newConfigError("config.access_policy", "invalid region %q in %s", raw, l.name)
			}
		}
	}
	switch {
	case a.ActiveFrom < 0 || a.ActiveUntil < 0:
		return newConfigError("config.access_policy", "active_from and active_until must be non-negative UTC milliseconds")
	case a.ActiveFrom > 0 && a.ActiveUntil > 0 && a.ActiveUntil <= a.ActiveFrom:
		return newConfigError("config.access_policy", "active_until must be after active_from")
	case !slices.Contains([]string{"", DeniedActionFallback, DeniedActionNotFound, DeniedActionRedirect}, a.OnDenied):
		return newConfigError("config.access_policy", "invalid on_denied action %q", a.OnDenied)
	case a.OnDenied == DeniedActionRedirect && a.DeniedRedirectURL == "":
		return newConfigError("config.access_policy", "denied_redirect_url is required when on_denied is redirect")
	case a.DeniedRedirectURL != "" && !safeweb.ValidRedirectTarget(a.DeniedRedirectURL):
		return newConfigError("config.access_policy", "invalid or blocked denied_redirect_url %q", a.DeniedRedirectURL)
	}
	return nil
}

func (c Config) validateMounts() error {
	if len(c.Mounts) > MaxRouteMounts {
		return newConfigError("config.mounts", "at most %d route mounts are allowed", MaxRouteMounts)
	}
	reserved, seen := append(c.ReservedPrefixes(), ".well-known"), make(map[string]RouteMount, len(c.Mounts))
	for _, m := range c.Mounts {
		if m.PathPrefix == "" || m.PathPrefix == "/" || !strings.HasPrefix(m.PathPrefix, "/") {
			return newConfigError("config.mounts", "mount path_prefix must be a non-root path like /oa or /robots.txt")
		}
		if _, err := validatePathSegments("config.mounts", fmt.Sprintf("mount path_prefix %q", m.PathPrefix), strings.TrimPrefix(m.PathPrefix, "/"), len(m.PathPrefix), maxMountPrefixLen, maxMountDepth); err != nil {
			return err
		}
		trimmed := strings.ToLower(strings.TrimPrefix(m.PathPrefix, "/"))
		if idx := slices.IndexFunc(reserved, func(rp string) bool { return prefixesOverlap(trimmed, strings.ToLower(rp)) }); idx >= 0 {
			return newConfigError("config.mounts", "mount %q collides with reserved route prefix %q", m.PathPrefix, reserved[idx])
		}
		if _, dup := seen[trimmed]; dup {
			return newConfigError("config.mounts", "duplicate mount path_prefix %q", m.PathPrefix)
		}
		for existingPath, existingMount := range seen {
			if (m.Kind == MountKindScenario || existingMount.Kind == MountKindScenario) && prefixesOverlap(trimmed, existingPath) {
				return newConfigError("config.mounts", "mount %q overlaps scenario mount %q", m.PathPrefix, existingMount.PathPrefix)
			}
		}
		seen[trimmed] = m
		switch {
		case m.Kind == MountKindScenario && m.ScenarioID == "":
			return newConfigError("config.mounts", "mount %q requires scenario_id", m.PathPrefix)
		case m.Kind == MountKindStaticText && len(m.Body) > MaxMountBodyBytes:
			return newConfigError("config.mounts", "mount %q body exceeds %d bytes", m.PathPrefix, MaxMountBodyBytes)
		case m.Kind == MountKindStaticText && (len(m.ContentType) > maxContentTypeLen || containsControlBytes(m.ContentType)):
			return newConfigError("config.mounts", "mount %q has invalid content_type", m.PathPrefix)
		case m.Kind == MountKindStaticText && m.StatusCode != 0 && (m.StatusCode < 200 || m.StatusCode > 599):
			return newConfigError("config.mounts", "mount %q status_code must be between 200 and 599", m.PathPrefix)
		case m.Kind == MountKindRedirect && (m.RedirectURL == "" || !safeweb.ValidRedirectTarget(m.RedirectURL)):
			return newConfigError("config.mounts", "mount %q has invalid or blocked redirect_url", m.PathPrefix)
		case m.Kind == MountKindRedirect && m.StatusCode != 0 && (m.StatusCode < 300 || m.StatusCode > 399):
			return newConfigError("config.mounts", "redirect mount %q status_code must be between 300 and 399", m.PathPrefix)
		case !slices.Contains([]string{MountKindScenario, MountKindStaticText, MountKindRedirect}, m.Kind):
			return newConfigError("config.mounts", "mount %q has invalid kind %q", m.PathPrefix, m.Kind)
		}
	}
	return nil
}

func (c Config) validateCallbackCapture() error {
	cb := c.CallbackCapture
	if cb.MaxPerMinute < 0 || cb.MaxPerMinute > MaxCallbackRatePerMin {
		return newConfigError("config.callback_capture", "max_per_minute must be between 0 and %d", MaxCallbackRatePerMin)
	}
	if len(cb.RedactKeys) > MaxCallbackRedactKeys {
		return newConfigError("config.callback_capture", "at most %d custom redact_keys are allowed", MaxCallbackRedactKeys)
	}
	for _, k := range cb.RedactKeys {
		if len(k) > 64 || containsControlBytes(k) {
			return newConfigError("config.callback_capture", "invalid redact key %q", k)
		}
	}
	if len(cb.Rules) > MaxCallbackRules {
		return newConfigError("config.callback_capture", "at most %d callback capture rules are allowed", MaxCallbackRules)
	}
	reserved, seen := append(c.ReservedPrefixes(), ".well-known"), make(map[string]bool, len(cb.Rules))
	for _, m := range c.Mounts {
		if mp := strings.TrimPrefix(m.PathPrefix, "/"); mp != "" {
			reserved = append(reserved, mp)
		}
	}
	for _, r := range cb.Rules {
		if r.Path == "" || r.Path == "/" || r.Path == "/*" || !strings.HasPrefix(r.Path, "/") {
			return newConfigError("config.callback_capture", "callback rule path must be a non-root path like /cb/oauth or /cb/*")
		}
		basePath := strings.TrimSuffix(r.Path, "/*")
		trimmed := strings.TrimPrefix(basePath, "/")
		if _, err := validatePathSegments("config.callback_capture", fmt.Sprintf("callback path %q", r.Path), trimmed, len(r.Path), maxMountPrefixLen, maxMountDepth); err != nil {
			return err
		}
		lowerTrimmed := strings.ToLower(trimmed)
		if idx := slices.IndexFunc(reserved, func(rp string) bool { return prefixesOverlap(lowerTrimmed, strings.ToLower(rp)) }); idx >= 0 {
			return newConfigError("config.callback_capture", "callback path %q collides with reserved route prefix %q", r.Path, reserved[idx])
		}
		normKey := strings.ToLower(r.Path)
		if seen[normKey] {
			return newConfigError("config.callback_capture", "duplicate callback path %q", r.Path)
		}
		seen[normKey] = true
		for _, m := range r.Methods {
			if !slices.Contains(allowedCBMethods, m) {
				return newConfigError("config.callback_capture", "callback rule %q has unsupported method %q", r.Path, m)
			}
		}
		if r.MaxBodyBytes < 0 || r.MaxBodyBytes > MaxCallbackBodyBytes {
			return newConfigError("config.callback_capture", "callback rule %q max_body_bytes must be between 0 and %d", r.Path, MaxCallbackBodyBytes)
		}
		if len(r.CaptureHeaders) > MaxCallbackCaptureHeaders {
			return newConfigError("config.callback_capture", "callback rule %q exceeds maximum of %d capture_headers", r.Path, MaxCallbackCaptureHeaders)
		}
		for _, h := range r.CaptureHeaders {
			if len(h) > maxHeaderNameLen || !httpTokenRE.MatchString(h) {
				return newConfigError("config.callback_capture", "callback rule %q has invalid capture header %q", r.Path, h)
			}
		}
		if r.TokenParam != "" && !paramNameRE.MatchString(r.TokenParam) {
			return newConfigError("config.callback_capture", "callback rule %q has invalid token_param %q", r.Path, r.TokenParam)
		}
		if r.CORSAllowOrigin != "" && r.CORSAllowOrigin != "*" && !strings.EqualFold(r.CORSAllowOrigin, "reflect") {
			u, err := url.Parse(r.CORSAllowOrigin)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
				return newConfigError("config.callback_capture", "callback rule %q has invalid cors_allow_origin %q", r.Path, r.CORSAllowOrigin)
			}
		}
		if r.RedirectURL != "" && !safeweb.ValidRedirectTarget(r.RedirectURL) {
			return newConfigError("config.callback_capture", "callback rule %q has invalid or blocked redirect_url %q", r.Path, r.RedirectURL)
		}
		if r.ResponseStatus != 0 {
			if r.RedirectURL != "" && (r.ResponseStatus < 300 || r.ResponseStatus > 399) {
				return newConfigError("config.callback_capture", "callback rule %q redirect status must be 300-399", r.Path)
			}
			if r.RedirectURL == "" && (r.ResponseStatus < 200 || r.ResponseStatus > 599) {
				return newConfigError("config.callback_capture", "callback rule %q response_status must be 200-599", r.Path)
			}
		}
		if len(r.ResponseBody) > MaxCallbackResponseBytes {
			return newConfigError("config.callback_capture", "callback rule %q response_body exceeds %d bytes", r.Path, MaxCallbackResponseBytes)
		}
		if len(r.ResponseContentType) > maxContentTypeLen || containsControlBytes(r.ResponseContentType) {
			return newConfigError("config.callback_capture", "callback rule %q has invalid response_content_type", r.Path)
		}
	}
	return nil
}

func validatePathSegments(field, label, trimmed string, fullLen, maxLen, maxDepth int) ([]string, error) {
	segments := strings.Split(trimmed, "/")
	switch {
	case fullLen > maxLen:
		return nil, newConfigError(field, "%s exceeds %d characters", label, maxLen)
	case strings.ContainsAny(trimmed, "\\?#%{} \t\r\n\x00"):
		return nil, newConfigError(field, "%s contains invalid characters", label)
	case len(segments) > maxDepth:
		return nil, newConfigError(field, "%s exceeds %d path segments", label, maxDepth)
	}
	for _, seg := range segments {
		if seg == "" || strings.Contains(seg, "..") || !routeSegmentRE.MatchString(seg) {
			return nil, newConfigError(field, "%s has invalid segment %q", label, seg)
		}
	}
	return segments, nil
}

func newConfigError(field, format string, args ...any) error {
	return &ConfigError{field, fmt.Sprintf(format, args...)}
}
func trimHT(s string) string          { return strings.Trim(s, " \t") }
func lowerTrim(s string) string       { return strings.ToLower(strings.TrimSpace(s)) }
func normalizePrefix(r string) string { return strings.Trim(trimHT(r), "/") }
func prefixesOverlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}
func containsControlBytes(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return (r < 0x20 && r != '\t') || r == 0x7f })
}
func hasNonEmptyItem(lists ...[]string) bool {
	return slices.ContainsFunc(lists, func(xs []string) bool {
		return slices.ContainsFunc(xs, func(s string) bool { return strings.TrimSpace(s) != "" })
	})
}

func normalizeMountPrefix(raw string) string {
	if s := trimHT(raw); s != "" {
		return "/" + strings.Trim(s, "/")
	}
	return ""
}

func dedupeStrings(in []string, norm, keyFn func(string) string, nilIfEmpty bool) []string {
	out := util.DedupeStringsBy(in, norm, keyFn)
	if nilIfEmpty && len(out) == 0 {
		return nil
	}
	return out
}
