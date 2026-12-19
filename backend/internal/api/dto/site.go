package dto

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strings"

	domainsite "fishtool/internal/domain/site"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/store"
	"fishtool/pkg/msg"
	"fishtool/pkg/validator"
)

type CreateSiteServiceRequest struct {
	Name           string             `json:"name" mcp:"desc=Site service display name"`
	BindAddr       string             `json:"bind_addr" mcp:"optional;desc=Listen IP address in port mode (recommend 0.0.0.0 for LAN/external reachability or 127.0.0.1 for local-only)"`
	Port           int                `json:"port" mcp:"optional;desc=Listen port 1-65535 (required in port mode; ignored in domain mode)"`
	ServingMode    string             `json:"serving_mode" mcp:"optional;enum=port|domain;desc=Serving mode (default port)"`
	Scheme         string             `json:"scheme" mcp:"optional;enum=http|https;desc=URL scheme (default https in domain mode, http in port mode)"`
	Hostnames      []string           `json:"hostnames" mcp:"optional;desc=Lowercase FQDNs served by this site (required in domain mode)"`
	PublicURL      string             `json:"public_url" mcp:"optional;desc=Recipient-reachable base URL substituted into {{.TrackingBaseURL}} (e.g. http://10.0.1.10:18088 or https://sso.example.com; required when bind_addr=0.0.0.0)"`
	ScenarioID     string             `json:"scenario_id" mcp:"optional;desc=Scenario ID bound to this site"`
	TrackBehaviors JSONText           `json:"track_behaviors" mcp:"optional;desc=Legacy site-wide default behavior override (prefer per-page track_behaviors in scenarios); JSON array subset of: focus, blur, input, heartbeat, page_leave, link_click, download, button_click"`
	Config         *domainsite.Config `json:"config,omitempty" mcp:"optional;desc=Advanced site configuration (custom route prefixes, response headers, fallback, access policy, extra mounts, ingress)"`
	CFTunnelToken  string             `json:"cf_tunnel_token,omitempty" mcp:"optional;desc=Optional Cloudflare Named Tunnel Connector Token (sealed with AES-256-GCM at rest, never returned)"`
}

func (r CreateSiteServiceRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	v.Required("name", r.Name)
	v.NoGarbledText("name", r.Name)
	ValidateServingFor(ctx, v, r.ServingMode, r.Scheme, r.Hostnames)
	if r.ServingMode == "" || r.ServingMode == string(domainsite.ServingModePort) {
		v.Range("port", r.Port, 1, 65535)
	}
	ValidateDetailFieldsFor(v, r.BindAddr, r.PublicURL, string(r.TrackBehaviors))
	if r.Config != nil {
		ValidateConfigFor(v, *r.Config)
	}
	ValidateCFTunnelTokenFor(v, r.CFTunnelToken)
	return v
}

func (r CreateSiteServiceRequest) SiteService() store.SiteService {
	mode, scheme, hostnames := normalizedServing(r.ServingMode, r.Scheme, r.Hostnames)
	var cfg domainsite.Config
	if r.Config != nil {
		cfg = *r.Config
		cfg.Normalize()
	}
	return store.SiteService{
		Name: r.Name, BindAddr: r.BindAddr, Port: r.Port, ServingMode: mode, Scheme: scheme,
		Hostnames: hostnames, PublicURL: r.PublicURL, ScenarioID: r.ScenarioID,
		TrackBehaviors: string(r.TrackBehaviors), Config: cfg,
	}
}

type UpdateSiteServiceRequest struct {
	Name               *string            `json:"name"`
	BindAddr           *string            `json:"bind_addr"`
	Port               *int               `json:"port"`
	ServingMode        *string            `json:"serving_mode" mcp:"enum=port|domain"`
	Scheme             *string            `json:"scheme" mcp:"enum=http|https"`
	Hostnames          *[]string          `json:"hostnames"`
	PublicURL          *string            `json:"public_url"`
	ScenarioID         *string            `json:"scenario_id"`
	TrackBehaviors     *JSONText          `json:"track_behaviors" mcp:"desc=JSON array string (or native JSON array) subset of: focus, blur, input, heartbeat, page_leave, link_click, download, button_click"`
	Config             *domainsite.Config `json:"config,omitempty" mcp:"desc=Full replacement of advanced site configuration (omit to keep unchanged)"`
	CFTunnelToken      *string            `json:"cf_tunnel_token,omitempty" mcp:"optional;desc=Optional Cloudflare Named Tunnel Connector Token to set or replace (omit or leave empty to keep existing)"`
	ClearCFTunnelToken bool               `json:"clear_cf_tunnel_token,omitempty" mcp:"optional;desc=Set true to remove the stored Cloudflare Named Tunnel Connector Token"`
}

func (r UpdateSiteServiceRequest) ApplyTo(ss *store.SiteService) (mode, scheme string, hostnames []string) {
	setPtr(&ss.Name, r.Name)
	setPtr(&ss.BindAddr, r.BindAddr)
	setPtr(&ss.Port, r.Port)
	setPtr(&ss.ServingMode, r.ServingMode)
	setPtr(&ss.Scheme, r.Scheme)
	setPtr(&ss.Hostnames, r.Hostnames)
	setPtr(&ss.PublicURL, r.PublicURL)
	setPtr(&ss.ScenarioID, r.ScenarioID)
	setJSONText(&ss.TrackBehaviors, r.TrackBehaviors)
	if r.Config != nil {
		cfg := *r.Config
		cfg.Normalize()
		ss.Config = cfg
	}
	mode, scheme, hostnames = normalizedServing(ss.ServingMode, ss.Scheme, ss.Hostnames)
	ss.ServingMode, ss.Scheme, ss.Hostnames = mode, scheme, hostnames
	return mode, scheme, hostnames
}

func defaultSchemeForMode(mode string) string {
	if mode == string(domainsite.ServingModeDomain) {
		return string(domainsite.SchemeHTTPS)
	}
	return string(domainsite.SchemeHTTP)
}

var hostnameLabelRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func ValidateServingFor(_ context.Context, v *validator.Validator, mode, scheme string, hostnames []string) {
	if mode == "" {
		mode = string(domainsite.ServingModePort)
	}
	if mode != string(domainsite.ServingModePort) && mode != string(domainsite.ServingModeDomain) {
		v.CustomKey("serving_mode", "site.invalid_mode", nil)
		return
	}
	if scheme == "" {
		scheme = defaultSchemeForMode(mode)
	}
	if scheme != string(domainsite.SchemeHTTP) && scheme != string(domainsite.SchemeHTTPS) {
		v.CustomKey("scheme", "site.invalid_scheme", nil)
		return
	}
	if mode != string(domainsite.ServingModeDomain) {
		return
	}
	if len(hostnames) == 0 {
		v.CustomKey("hostnames", "site.domain_hostname_required", nil)
		return
	}
	for _, raw := range hostnames {
		h := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(raw, ".")))
		if h == "" {
			v.CustomKey("hostnames", "validator.hostname_required", nil)
			return
		}
		if len(h) > 253 {
			v.CustomKey("hostnames", "validator.hostname_too_long", nil)
			return
		}
		for _, label := range strings.Split(h, ".") {
			if !hostnameLabelRE.MatchString(label) {
				v.CustomKey("hostnames", "validator.hostname_invalid", msg.Params{"raw": raw})
				return
			}
		}
	}
}

func normalizedServing(mode, scheme string, hostnames []string) (string, string, []string) {
	if mode == "" {
		mode = string(domainsite.ServingModePort)
	}
	if scheme == "" {
		scheme = defaultSchemeForMode(mode)
	}
	if mode != string(domainsite.ServingModeDomain) {
		return mode, scheme, nil
	}
	return mode, scheme, domainsite.NormalizeHostnames(hostnames)
}

func ValidateConfigFor(v *validator.Validator, cfg domainsite.Config) {
	if err := cfg.Validate(); err != nil {
		var cerr *domainsite.ConfigError
		if errors.As(err, &cerr) {
			v.CustomKey(cerr.Field, "site.config_invalid", msg.Params{"detail": cerr.Message})
			return
		}
		v.CustomKey("config", "site.config_invalid", msg.Params{"detail": err.Error()})
	}
}

func ValidateDetailFieldsFor(v *validator.Validator, bindAddr, publicURL, trackBehaviors string) {
	validateBindAddr(v, bindAddr)
	validateHTTPURL(v, "public_url", publicURL)
	if _, err := domaintracking.ParseTrackBehaviors(trackBehaviors); err != nil {
		var unknown *domaintracking.UnknownBehaviorError
		if errors.As(err, &unknown) {
			v.CustomKey("track_behaviors", "validator.track_behavior_unknown", msg.Params{"behavior": unknown.Behavior})
			return
		}
		v.CustomKey("track_behaviors", "validator.json_array", nil)
	}
}

func validateBindAddr(v *validator.Validator, value string) {
	if value != "" && net.ParseIP(value) == nil {
		v.CustomKey("bind_addr", "validator.ip_invalid", nil)
	}
}

func ValidateCFTunnelTokenFor(v *validator.Validator, raw string) {
	tok := strings.TrimSpace(raw)
	if tok != "" && (len(tok) > 4096 || strings.ContainsAny(tok, " \t\r\n\x00")) {
		v.CustomKey("cf_tunnel_token", "site.tunnel_token_invalid", nil)
	}
}

type SiteProbeURLResponse struct {
	SiteID            string   `json:"site_id"`
	SiteRunning       bool     `json:"site_running"`
	PublicURL         string   `json:"public_url"`
	ProbedURL         string   `json:"probed_url,omitempty"`
	ResolvedIPs       []string `json:"resolved_ips"`
	Reachable         bool     `json:"reachable"`
	MatchedPhishGuard bool     `json:"matched_phishguard"`
	HTTPStatus        int      `json:"http_status,omitempty"`
	TLSVersion        string   `json:"tls_version,omitempty"`
	LatencyMS         int64    `json:"latency_ms"`
	Error             string   `json:"error,omitempty"`
	Caveat            string   `json:"caveat"`
}

type SiteSimulateRequest = domainsite.SimulateRequest
type SiteSimulateResponse = domainsite.SimulateResult
type VhostPortsConfig = domainsite.VhostPortsConfig
