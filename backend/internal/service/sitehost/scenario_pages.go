package sitehost

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/textproto"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"phishguard/internal/api/shared"
	"phishguard/internal/attachmentfile"
	domainsite "phishguard/internal/domain/site"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/logutil"
	"phishguard/internal/redact"
	"phishguard/internal/secret"
	flowengine "phishguard/internal/service/flow"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/safeweb"
)

const proxyCacheCap = 64

type proxyVictimTLSKey struct{}
type geoIPLookupFunc func(ip string) (country, province, city, display string)

type compiledHeader struct {
	canonKey string
	values   []string
}
type compiledFallback struct {
	compressedBody
	mode, redirectURL string
	statusCode        int
	afterCampaignEnd  bool
}
type compiledMount struct {
	compressedBody
	pathPrefix, slashPrefix, kind, scenarioID, redirectURL string
	ctHeader                                               []string
	statusCode                                             int
}
type compiledAccessPolicy struct {
	hasRules                  bool
	allowCIDRs, denyCIDRs     []netip.Prefix
	allowRegions, denyRegions []string
	activeFrom, activeUntil   int64
	onDenied, deniedRedirect  string
}
type compiledSiteConfig struct {
	raw                                                                domainsite.Config
	prefixes                                                           domainsite.RoutePrefixes
	openSlash, clickSlash, qrSlash, flowSlash, eventSlash, assetsSlash string
	headers                                                            []compiledHeader
	fallback                                                           compiledFallback
	policy                                                             compiledAccessPolicy
	mounts                                                             []compiledMount
	callbacks                                                          compiledCallbackCapture
	flowRenderOpts                                                     flowengine.RenderOptions
	strictRefererOpts                                                  redact.Options
}

type liveSiteHandler struct{ current atomic.Pointer[http.Handler] }

func newLiveSiteHandler(h http.Handler) *liveSiteHandler {
	lh := &liveSiteHandler{}
	lh.store(h)
	return lh
}
func (lh *liveSiteHandler) store(h http.Handler) { lh.current.Store(&h) }
func (lh *liveSiteHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if hp := lh.current.Load(); hp != nil && *hp != nil {
		(*hp).ServeHTTP(w, r)
		return
	}
	http.NotFound(w, r)
}

func clampStatus(code, lo, hi, def int) int {
	if code < lo || code > hi {
		return def
	}
	return code
}

func pick[T any](cond bool, t, f T) T { return util.Pick(cond, t, f) }

func compileSiteConfig(cfg domainsite.Config) *compiledSiteConfig {
	cp := cfg
	cp.ResponseHeaders, cp.Mounts = slices.Clone(cfg.ResponseHeaders), slices.Clone(cfg.Mounts)
	cp.CallbackCapture.Rules = slices.Clone(cfg.CallbackCapture.Rules)
	cp.CallbackCapture.RedactKeys = slices.Clone(cfg.CallbackCapture.RedactKeys)
	if len(cfg.EntryLink.Formats) > 0 {
		cp.EntryLink.Formats = make(map[string]string, len(cfg.EntryLink.Formats))
		for name, tpl := range cfg.EntryLink.Formats {
			cp.EntryLink.Formats[name] = tpl
		}
	}
	cp.Normalize()
	if cp.IsDefault() {
		return nil
	}
	p := cp.EffectivePrefixes()
	c := &compiledSiteConfig{
		raw: cp, prefixes: p,
		openSlash: "/" + p.Open + "/", clickSlash: "/" + p.Click + "/", qrSlash: "/" + p.QR + "/",
		flowSlash: "/" + p.Flow + "/", eventSlash: "/" + p.Event + "/", assetsSlash: "/" + p.Assets + "/",
	}
	if p.Flow != domainsite.DefaultPrefixFlow {
		c.flowRenderOpts.FlowPrefix = p.Flow
	}
	if p.Event != domainsite.DefaultPrefixEvent {
		c.flowRenderOpts.EventPrefix = p.Event
	}
	if p.Assets != domainsite.DefaultPrefixAssets {
		c.flowRenderOpts.AssetsPrefix = p.Assets
	}
	for _, h := range cp.ResponseHeaders {
		if h.Name != "" {
			c.headers = append(c.headers, compiledHeader{textproto.CanonicalMIMEHeaderKey(h.Name), []string{h.Value}})
		}
	}
	f := cp.Fallback
	cf := compiledFallback{mode: f.Mode, afterCampaignEnd: f.AfterCampaignEnd}
	switch cf.mode {
	case domainsite.FallbackModeRedirect:
		if f.RedirectURL != "" && safeweb.ValidRedirectTarget(f.RedirectURL) {
			cf.redirectURL = f.RedirectURL
		}
		cf.statusCode = clampStatus(f.StatusCode, 300, 399, http.StatusFound)
	case domainsite.FallbackModeHTML:
		cf.statusCode, cf.compressedBody = clampStatus(f.StatusCode, 200, 599, http.StatusOK), newCompressedBody([]byte(f.HTML), true)
	default:
		cf.mode, cf.statusCode = domainsite.FallbackModeNotFound, clampStatus(f.StatusCode, 200, 599, http.StatusNotFound)
	}
	c.fallback = cf

	ap := cp.AccessPolicy
	lowerList := func(in []string) (out []string) {
		for _, s := range in {
			if low := strings.ToLower(strings.TrimSpace(s)); low != "" {
				out = append(out, low)
			}
		}
		return out
	}
	c.policy = compiledAccessPolicy{
		allowCIDRs: parsePolicyPrefixes(ap.AllowCIDRs), denyCIDRs: parsePolicyPrefixes(ap.DenyCIDRs),
		allowRegions: lowerList(ap.AllowRegions), denyRegions: lowerList(ap.DenyRegions),
		activeFrom: ap.ActiveFrom, activeUntil: ap.ActiveUntil, onDenied: cmp.Or(ap.OnDenied, domainsite.DeniedActionFallback),
	}
	if ap.DeniedRedirectURL != "" && safeweb.ValidRedirectTarget(ap.DeniedRedirectURL) {
		c.policy.deniedRedirect = ap.DeniedRedirectURL
	}
	c.policy.hasRules = len(c.policy.allowCIDRs)+len(c.policy.denyCIDRs)+len(c.policy.allowRegions)+len(c.policy.denyRegions) > 0 || c.policy.activeFrom > 0 || c.policy.activeUntil > 0

	for _, m := range cp.Mounts {
		if m.PathPrefix == "" || m.PathPrefix == "/" {
			continue
		}
		cm := compiledMount{pathPrefix: m.PathPrefix, slashPrefix: m.PathPrefix + "/", kind: m.Kind}
		switch m.Kind {
		case domainsite.MountKindScenario:
			if m.ScenarioID == "" {
				continue
			}
			cm.scenarioID = m.ScenarioID
		case domainsite.MountKindStaticText:
			ct := cmp.Or(m.ContentType, "text/plain; charset=utf-8")
			cm.ctHeader, cm.statusCode = []string{ct}, clampStatus(m.StatusCode, 200, 599, http.StatusOK)
			cm.compressedBody = newCompressedBody([]byte(m.Body), isCompressibleContentType(ct))
		case domainsite.MountKindRedirect:
			if m.RedirectURL == "" || !safeweb.ValidRedirectTarget(m.RedirectURL) {
				continue
			}
			cm.redirectURL, cm.statusCode = m.RedirectURL, clampStatus(m.StatusCode, 300, 399, http.StatusFound)
		default:
			continue
		}
		c.mounts = append(c.mounts, cm)
	}
	slices.SortFunc(c.mounts, func(a, b compiledMount) int {
		return cmp.Or(cmp.Compare(len(b.pathPrefix), len(a.pathPrefix)), cmp.Compare(a.pathPrefix, b.pathPrefix))
	})
	c.callbacks = compileCallbackCapture(cp.CallbackCapture)
	c.strictRefererOpts = buildRefererRedactOptions(c, redact.Options{Strict: true})
	return c
}

func parsePolicyPrefixes(raw []string) (out []netip.Prefix) {
	for _, s := range raw {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			if p, err := netip.ParsePrefix(s); err == nil {
				if p.Addr().Is4In6() && p.Bits() >= 96 {
					p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
				}
				out = append(out, p.Masked())
			}
		} else if addr, err := netip.ParseAddr(s); err == nil {
			u := addr.Unmap()
			out = append(out, netip.PrefixFrom(u, u.BitLen()))
		}
	}
	return out
}

func (c *compiledSiteConfig) applyHeadersOnWrite(w http.ResponseWriter, isAssetRoute bool) {
	if c == nil || len(c.headers) == 0 {
		return
	}
	hdr := w.Header()
	for i := range c.headers {
		h := &c.headers[i]
		if (h.canonKey == "Content-Type" && len(hdr["Content-Type"]) > 0) ||
			(h.canonKey == "Vary" && len(hdr["Vary"]) > 0) ||
			(h.canonKey == "Referrer-Policy" && len(hdr["Referrer-Policy"]) > 0) ||
			(h.canonKey == "X-Content-Type-Options" && len(hdr["X-Content-Type-Options"]) > 0) ||
			(h.canonKey == "Content-Security-Policy" && isAssetRoute && len(hdr["Content-Security-Policy"]) > 0) ||
			(h.canonKey == "Cache-Control" && len(hdr["Cache-Control"]) > 0 && strings.Contains(strings.ToLower(hdr["Cache-Control"][0]), "no-store")) {
			continue
		}
		hdr[h.canonKey] = h.values[:len(h.values):len(h.values)]
	}
}

func (c *compiledSiteConfig) matchMount(urlPath string) (*compiledMount, string, bool) {
	if c == nil {
		return nil, "", false
	}
	for i := range c.mounts {
		m := &c.mounts[i]
		if urlPath == m.pathPrefix || (m.kind == domainsite.MountKindRedirect && urlPath == m.slashPrefix) {
			return m, "", true
		}
		if m.kind == domainsite.MountKindScenario && strings.HasPrefix(urlPath, m.slashPrefix) {
			return m, strings.TrimPrefix(urlPath, m.slashPrefix), true
		}
	}
	return nil, "", false
}

func (c *compiledSiteConfig) renderOptions(mountPrefix string) (opts flowengine.RenderOptions) {
	if c != nil {
		opts = c.flowRenderOpts
	}
	opts.MountPrefix = mountPrefix
	return opts
}

func (c *compiledSiteConfig) allowedFlowScenarios(primaryScenarioID string) (out []string) {
	if primaryScenarioID != "" {
		out = append(out, primaryScenarioID)
	}
	if c != nil {
		for _, m := range c.mounts {
			if m.kind == domainsite.MountKindScenario && m.scenarioID != "" && !slices.Contains(out, m.scenarioID) {
				out = append(out, m.scenarioID)
			}
		}
	}
	return out
}

func (c *compiledSiteConfig) mountPrefixForScenario(scenarioID, primaryScenarioID, refererRaw string) string {
	if c == nil || scenarioID == "" || len(c.mounts) == 0 {
		return ""
	}
	var candidates []string
	for _, m := range c.mounts {
		if m.kind == domainsite.MountKindScenario && m.scenarioID == scenarioID && m.pathPrefix != "" {
			candidates = append(candidates, m.pathPrefix)
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	if refererRaw != "" {
		if u, err := url.Parse(refererRaw); err == nil && u.Path != "" {
			for _, p := range candidates {
				if u.Path == p || strings.HasPrefix(u.Path, p+"/") {
					return p
				}
			}
		}
	}
	if primaryScenarioID != scenarioID {
		return candidates[0]
	}
	return ""
}

func applyMountPrefix(mountPrefix, target string) string {
	if mountPrefix == "" || target == "" || !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") ||
		target == mountPrefix || strings.HasPrefix(target, mountPrefix+"/") {
		return target
	}
	return pick(target == "/", mountPrefix, mountPrefix+target)
}

func (sr *Runner) SetGeoIP(fn func(ip string) (country, province, city, display string)) {
	if sr == nil {
		return
	}
	if fn == nil {
		sr.geoIP.Store(nil)
		return
	}
	var w geoIPLookupFunc = fn
	sr.geoIP.Store(&w)
}
func (sr *Runner) geoIPLookup() geoIPLookupFunc {
	if sr != nil {
		if fp := sr.geoIP.Load(); fp != nil {
			return *fp
		}
	}
	return nil
}

type policyDecision struct {
	allowed                          bool
	reason, matchedRule, geoLocation string
}

func parseClientIPAddr(raw string) (netip.Addr, bool) {
	s := strings.TrimSpace(raw)
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	} else if len(s) >= 2 && s[0] == '[' && s[len(s)-1] == ']' {
		s = s[1 : len(s)-1]
	}
	addr, err := netip.ParseAddr(s)
	return addr.Unmap(), err == nil
}

func evaluateAccessPolicy(p *compiledAccessPolicy, clientIP string, nowMs int64, geoFn geoIPLookupFunc, alwaysResolveGeo bool) policyDecision {
	dec := policyDecision{allowed: true}
	var addr netip.Addr
	var addrValid, geoResolved bool
	var geoFields [4]string
	if p != nil && len(p.denyCIDRs)+len(p.allowCIDRs) > 0 {
		addr, addrValid = parseClientIPAddr(clientIP)
	}
	resolveGeo := func() {
		if geoResolved {
			return
		}
		geoResolved = true
		ip := strings.TrimSpace(clientIP)
		if geoFn == nil || ip == "" {
			return
		}
		if strings.IndexByte(ip, ':') >= 0 {
			if !addrValid {
				addr, addrValid = parseClientIPAddr(ip)
			}
			if addrValid {
				ip = addr.String()
			}
		}
		c, prov, city, disp := geoFn(ip)
		dec.geoLocation = disp
		geoFields = [4]string{strings.ToLower(disp), strings.ToLower(c), strings.ToLower(prov), strings.ToLower(city)}
	}
	if alwaysResolveGeo {
		resolveGeo()
	}
	if p == nil || !p.hasRules {
		return dec
	}
	deny := func(reason, rule string) policyDecision {
		dec.allowed, dec.reason, dec.matchedRule = false, reason, rule
		return dec
	}
	if addrValid {
		for _, pf := range p.denyCIDRs {
			if pf.Contains(addr) {
				return deny("cidr_denied", "deny_cidr:"+pf.String())
			}
		}
	}
	if len(p.allowCIDRs) > 0 && (!addrValid || !slices.ContainsFunc(p.allowCIDRs, func(pf netip.Prefix) bool { return pf.Contains(addr) })) {
		return deny("cidr_not_allowed", "allow_cidrs")
	}
	matchRegion := func(rules []string) string {
		resolveGeo()
		for _, rule := range rules {
			for _, f := range geoFields {
				if f != "" && strings.Contains(f, rule) {
					return rule
				}
			}
		}
		return ""
	}
	if len(p.denyRegions) > 0 {
		if hit := matchRegion(p.denyRegions); hit != "" {
			return deny("geo_denied", "deny_region:"+hit)
		}
	}
	if len(p.allowRegions) > 0 && matchRegion(p.allowRegions) == "" {
		return deny("geo_not_allowed", "allow_regions")
	}
	if p.activeFrom > 0 && nowMs < p.activeFrom {
		return deny("window_not_started", "active_from")
	}
	if p.activeUntil > 0 && nowMs > p.activeUntil {
		return deny("window_ended", "active_until")
	}
	return dec
}

func redirectOr404(w http.ResponseWriter, r *http.Request, target string, code int) (int, int) {
	if target != "" {
		http.Redirect(w, r, target, code)
		return code, 0
	}
	http.NotFound(w, r)
	return http.StatusNotFound, 0
}

func serveFallback(w http.ResponseWriter, r *http.Request, cfg *compiledSiteConfig) (int, int) {
	if cfg == nil {
		http.NotFound(w, r)
		return http.StatusNotFound, 0
	}
	fb := &cfg.fallback
	switch fb.mode {
	case domainsite.FallbackModeRedirect:
		return redirectOr404(w, r, fb.redirectURL, fb.statusCode)
	case domainsite.FallbackModeHTML:
		hdr := w.Header()
		hdr["Content-Type"], hdr["Referrer-Policy"] = htmlContentTypeHeader, noReferrerHeader
		fb.write(w, r, fb.statusCode)
		return fb.statusCode, len(fb.body)
	default:
		if fb.statusCode != 0 && fb.statusCode != http.StatusNotFound {
			http.Error(w, http.StatusText(fb.statusCode), fb.statusCode)
			return fb.statusCode, 0
		}
		http.NotFound(w, r)
		return http.StatusNotFound, 0
	}
}

func (sr *Runner) wrapPolicyAndHeaders(siteID string, cfg *compiledSiteConfig, next http.Handler) http.Handler {
	if cfg == nil || (len(cfg.headers) == 0 && !cfg.policy.hasRules) {
		return next
	}
	probePath, assetsSlash, hideHealthz, hasHeaders, hasPolicy := cfg.openSlash+"probe", cfg.assetsSlash, cfg.prefixes.HideHealthz, len(cfg.headers) > 0, cfg.policy.hasRules
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hasHeaders {
			hw := &headerOverrideWriter{ResponseWriter: w, cfg: cfg, isAssetRoute: r.URL.Path == "/favicon.ico" || strings.HasPrefix(r.URL.Path, assetsSlash)}
			defer hw.applyOnce()
			w = hw
		}
		if hasPolicy && !((r.Method == http.MethodHead && r.URL.Path == probePath) || (!hideHealthz && r.URL.Path == "/healthz") || sr.previewTokenForRequest(r, siteID)) {
			if dec := evaluateAccessPolicy(&cfg.policy, shared.ClientIP(r), util.Now().UnixMilli(), sr.geoIPLookup(), false); !dec.allowed {
				start := time.Now()
				var status, written int
				switch cfg.policy.onDenied {
				case domainsite.DeniedActionNotFound:
					http.NotFound(w, r)
					status = http.StatusNotFound
				case domainsite.DeniedActionRedirect:
					status, written = redirectOr404(w, r, cfg.policy.deniedRedirect, http.StatusFound)
				default:
					status, written = serveFallback(w, r, cfg)
				}
				sr.siteCtx(siteID, cfg).logUntrackedVisit(r, r.URL.Path, status, written, start)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func simFallback(res domainsite.SimulateResult, cfg *compiledSiteConfig, action, reason string) domainsite.SimulateResult {
	res.Action, res.StatusCode = action, http.StatusNotFound
	if reason != "" {
		res.Reason = reason
	}
	if cfg != nil {
		if fb := &cfg.fallback; fb.mode == domainsite.FallbackModeRedirect && fb.redirectURL != "" {
			res.StatusCode, res.RedirectURL = fb.statusCode, fb.redirectURL
		} else if fb.mode == domainsite.FallbackModeHTML || (fb.mode != domainsite.FallbackModeRedirect && fb.statusCode != 0) {
			res.StatusCode = fb.statusCode
		}
	}
	return res
}

func isGetOrHead(method string) bool { return method == http.MethodGet || method == http.MethodHead }

func (sr *Runner) findSimEntryPage(ctx context.Context, scenarioID string) (store.ScenarioPage, bool) {
	if scenarioID != "" && sr.flowEngine != nil {
		if sc, err := sr.flowEngine.RuntimeScenario(ctx, scenarioID); err == nil {
			if entry, err := sr.flowEngine.RuntimeFindEntryPage(ctx, sc); err == nil {
				return entry, true
			}
		}
	}
	return store.ScenarioPage{}, false
}

func (sr *Runner) SimulateRequest(ctx context.Context, siteID string, req domainsite.SimulateRequest) (domainsite.SimulateResult, error) {
	if sr == nil || sr.store == nil {
		return domainsite.SimulateResult{}, errors.New("site runner store unavailable")
	}
	ss, err := sr.store.GetSiteService(ctx, siteID)
	if err != nil {
		return domainsite.SimulateResult{}, err
	}
	cfg, p := compileSiteConfig(ss.Config), ss.Config.EffectivePrefixes()
	openSlash, clickSlash, qrSlash, flowSlash, eventSlash, assetsSlash := "/"+p.Open+"/", "/"+p.Click+"/", "/"+p.QR+"/", "/"+p.Flow+"/", "/"+p.Event+"/", "/"+p.Assets+"/"
	method := cmp.Or(strings.ToUpper(strings.TrimSpace(req.Method)), http.MethodGet)
	path, rawQuery, _ := strings.Cut(strings.TrimSpace(req.Path), "?")
	if path = cmp.Or(path, "/"); path[0] != '/' {
		path = "/" + path
	}
	nowMs := req.At
	if nowMs <= 0 {
		nowMs = util.Now().UnixMilli()
	}
	var policyPtr *compiledAccessPolicy
	var respHeaders []domainsite.HeaderKV
	if cfg != nil {
		policyPtr = &cfg.policy
		for _, h := range cfg.raw.ResponseHeaders {
			if h.Name != "" {
				respHeaders = append(respHeaders, h)
			}
		}
	}
	dec := evaluateAccessPolicy(policyPtr, req.IP, nowMs, sr.geoIPLookup(), true)
	res := domainsite.SimulateResult{Allowed: true, GeoLocation: dec.geoLocation, ResponseHeaders: respHeaders}
	done := func(action, target string, code int) (domainsite.SimulateResult, error) {
		res.Action, res.TargetPath, res.StatusCode = action, target, code
		return res, nil
	}
	ghCode := func(okCode int) int { return pick(isGetOrHead(method), okCode, http.StatusMethodNotAllowed) }
	if method == http.MethodHead && path == openSlash+"probe" {
		return done("probe", path, http.StatusOK)
	}
	if !p.HideHealthz && path == "/healthz" {
		return done("healthz", "/healthz", ghCode(http.StatusOK))
	}
	if !dec.allowed {
		res.Allowed, res.Reason, res.MatchedRule = false, dec.reason, dec.matchedRule
		if cfg.policy.onDenied == domainsite.DeniedActionNotFound {
			return done("denied", "", http.StatusNotFound)
		}
		if cfg.policy.onDenied == domainsite.DeniedActionRedirect {
			res.RedirectURL = cfg.policy.deniedRedirect
			return done("denied", "", pick(cfg.policy.deniedRedirect != "", http.StatusFound, http.StatusNotFound))
		}
		return simFallback(res, cfg, "denied", dec.reason), nil
	}
	switch {
	case path == "/favicon.ico":
		return done("favicon", "/favicon.ico", ghCode(pick(ss.FaviconAssetID != "", http.StatusOK, http.StatusNotFound)))
	case strings.HasPrefix(path, openSlash):
		return done("tracking_open", path, ghCode(http.StatusOK))
	case strings.HasPrefix(path, clickSlash) || strings.HasPrefix(path, qrSlash):
		act := pick(strings.HasPrefix(path, clickSlash), "tracking_click", "tracking_qr")
		if !isGetOrHead(method) {
			return done(act, path, http.StatusMethodNotAllowed)
		}
		if !req.HasToken {
			res.TargetPath = path
			return simFallback(res, cfg, "fallback", "token_required"), nil
		}
		entryPath := "/"
		if ep, ok := sr.findSimEntryPage(ctx, ss.ScenarioID); ok {
			entryPath = "/" + strings.Trim(ep.Path, "/")
		}
		if cfg.isCookieSession() {
			res.RedirectURL = entryPath
		} else {
			res.RedirectURL = entryPath + "?" + url.QueryEscape(cfg.entryURLParam()) + "={page_token}"
		}
		return done(act, path, http.StatusFound)
	case path == strings.TrimSuffix(eventSlash, "/") || strings.HasPrefix(path, eventSlash):
		isCookiePath := path == strings.TrimSuffix(eventSlash, "/") || path == eventSlash
		if cfg.isCookieSession() != isCookiePath {
			return done("tracking_event", path, http.StatusNotFound)
		}
		return done("tracking_event", path, pick(method == http.MethodPost, http.StatusNoContent, http.StatusMethodNotAllowed))
	case strings.HasPrefix(path, assetsSlash):
		if !isGetOrHead(method) {
			return done("asset", path, http.StatusMethodNotAllowed)
		}
		name := strings.TrimPrefix(path, assetsSlash)
		ok := name != "" && !strings.Contains(name, "/") && domainsite.ValidAssetName(name)
		if ok {
			_, aerr := sr.store.GetSiteAssetByName(ctx, siteID, name)
			ok = aerr == nil
		}
		return done("asset", path, pick(ok, http.StatusOK, http.StatusNotFound))
	case strings.HasPrefix(path, flowSlash):
		if len(cfg.allowedFlowScenarios(ss.ScenarioID)) == 0 {
			return done("flow", path, http.StatusNotFound)
		}
		parts := strings.SplitN(strings.TrimPrefix(path, flowSlash), "/", 3)
		flowActionOK := func(action string) bool {
			return (action == "submit" && method == http.MethodPost) || (action == "trigger" && method == http.MethodGet)
		}
		if cfg.isCookieSession() {
			if !(len(parts) == 1 && flowActionOK(parts[0])) {
				return done("flow", path, http.StatusNotFound)
			}
		} else {
			if !(len(parts) == 2 && parts[0] != "" && flowActionOK(parts[1])) {
				return done("flow", path, http.StatusNotFound)
			}
		}
		if !req.HasToken {
			res.Reason = "token_required"
			return done("flow", path, http.StatusNotFound)
		}
		return done("flow", path, http.StatusOK)
	}
	if cbRule, ok := cfg.matchCallback(path); ok {
		res.MatchedRule = "callback:" + cbRule.path
		if method == http.MethodOptions && cbRule.corsAllowOrigin != "" {
			return done("callback_preflight", cbRule.path, http.StatusNoContent)
		}
		if !cbRule.methods[method] {
			return done("method_not_allowed", cbRule.path, http.StatusMethodNotAllowed)
		}
		if cbRule.redirectURL != "" {
			res.RedirectURL = cbRule.redirectURL
		}
		return done("callback_capture", cbRule.path, cbRule.responseStatus)
	}
	simulateScenarioMount := func(scenarioID, mountPrefix, subPath, matchPath string) (domainsite.SimulateResult, error) {
		if isGetOrHead(method) && cfg != nil && cfg.raw.EntryLink.Enabled {
			if ep, ok := sr.findSimEntryPage(ctx, scenarioID); ok {
				entryPath := "/" + strings.Trim(ep.Path, "/")
				if fmtName, matched := matchSimulatedEntryLink(cfg, entryPath, matchPath, rawQuery); matched {
					if req.HasToken {
						res.MatchedRule = "entry_link:" + fmtName
						cleanTarget := applyMountPrefix(mountPrefix, entryPath)
						if cfg.isCookieSession() {
							res.RedirectURL = cleanTarget
						} else {
							res.RedirectURL = cleanTarget + "?" + url.QueryEscape(cfg.entryURLParam()) + "={page_token}"
						}
						return done("tracking_click", path, http.StatusFound)
					}
					if ep.RequireToken != 0 {
						res.MatchedRule = "entry_link:" + fmtName
						res.TargetPath = path
						return simFallback(res, cfg, "fallback", "token_required"), nil
					}
				}
			}
		}
		return sr.simulateScenarioRoute(ctx, res, cfg, scenarioID, mountPrefix, subPath, method, req.HasToken), nil
	}
	if m, subPath, ok := cfg.matchMount(path); ok {
		res.MatchedRule = "mount:" + m.pathPrefix
		switch m.kind {
		case domainsite.MountKindStaticText:
			return done("mount_static", m.pathPrefix, ghCode(m.statusCode))
		case domainsite.MountKindRedirect:
			if isGetOrHead(method) {
				res.RedirectURL = m.redirectURL
			}
			return done("mount_redirect", m.pathPrefix, ghCode(m.statusCode))
		case domainsite.MountKindScenario:
			return simulateScenarioMount(m.scenarioID, m.pathPrefix, subPath, "/"+subPath)
		}
	}
	if ss.ScenarioID == "" {
		return simFallback(res, cfg, "fallback", "no_scenario"), nil
	}
	return simulateScenarioMount(ss.ScenarioID, "", strings.TrimPrefix(path, "/"), path)
}

func (sr *Runner) simulateScenarioRoute(ctx context.Context, res domainsite.SimulateResult, cfg *compiledSiteConfig, scenarioID, mountPrefix, subPath, method string, hasToken bool) domainsite.SimulateResult {
	denyMethod := func() domainsite.SimulateResult {
		res.Action, res.StatusCode = "method_not_allowed", http.StatusMethodNotAllowed
		return res
	}
	if subPath == "" {
		if !isGetOrHead(method) {
			return denyMethod()
		}
		entry, ok := sr.findSimEntryPage(ctx, scenarioID)
		if !ok {
			return simFallback(res, cfg, "fallback", "not_found")
		}
		if entry.RequireToken != 0 && !hasToken {
			return simFallback(res, cfg, "fallback", "token_required")
		}
		target := applyMountPrefix(mountPrefix, "/"+strings.Trim(entry.Path, "/"))
		res.Action, res.TargetPath, res.RedirectURL, res.StatusCode = "scenario_root", target, target, http.StatusFound
		return res
	}
	var (
		page store.ScenarioPage
		err  error
	)
	if sr.flowEngine != nil {
		page, err = sr.flowEngine.RuntimePageByPath(ctx, scenarioID, subPath)
	} else {
		page, err = sr.store.GetScenarioPageByPath(ctx, scenarioID, subPath)
	}
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			res.Action, res.StatusCode = "error", http.StatusInternalServerError
			return res
		}
		if !isGetOrHead(method) {
			return denyMethod()
		}
		return simFallback(res, cfg, "fallback", "not_found")
	}
	if !pick(page.PageType == "proxy", isProxyMethod(method), isGetOrHead(method)) {
		return denyMethod()
	}
	if page.RequireToken != 0 && !hasToken {
		return simFallback(res, cfg, "fallback", "token_required")
	}
	res.TargetPath = applyMountPrefix(mountPrefix, "/"+strings.Trim(page.Path, "/"))
	if page.PageType == "redirect" {
		var pcfg struct {
			URL string `json:"url"`
		}
		if _ = json.Unmarshal([]byte(page.ConfigJSON), &pcfg); pcfg.URL != "" && safeweb.ValidRedirectTarget(pcfg.URL) {
			res.Action, res.StatusCode, res.RedirectURL = "scenario_redirect", http.StatusFound, pcfg.URL
			return res
		}
	}
	res.Action, res.StatusCode = "scenario_page", http.StatusOK
	return res
}

// ── Scenario dispatch, rendering, reverse proxy & hosted assets ─────────────

func (sr *Runner) loadScenario(ctx context.Context, scenarioID string) (store.Scenario, error) {
	if sr.flowEngine != nil {
		return sr.flowEngine.RuntimeScenario(ctx, scenarioID)
	}
	return sr.store.GetScenario(ctx, scenarioID)
}

func (sc siteCtx) redirectWithToken(w http.ResponseWriter, r *http.Request, mountPrefix, target, rawToken string, tracked bool) {
	dest := applyMountPrefix(mountPrefix, target)
	if tracked {
		if !sc.cfg.isCookieSession() && rawToken != "" {
			dest = appendSameOriginQueryParam(r, dest, sc.cfg.entryURLParam(), rawToken)
		}
	} else if prev := r.URL.Query().Get("preview"); prev != "" {
		dest = appendSameOriginQueryParam(r, dest, "preview", prev)
	}
	http.Redirect(w, r, dest, http.StatusFound)
}

func (sc siteCtx) serveFallbackAndLog(w http.ResponseWriter, r *http.Request, start time.Time) {
	status, written := serveFallback(w, r, sc.cfg)
	sc.logUntrackedVisit(r, r.URL.Path, status, written, start)
}

func (sc siteCtx) siteDispatchHandler(primaryScenarioID string) http.HandlerFunc {
	sr := sc.sr
	return func(w http.ResponseWriter, r *http.Request) {
		if !sr.allowIP(limPageIP, shared.ClientIPKey(r)) {
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		start := time.Now()
		if cbRule, ok := sc.cfg.matchCallback(r.URL.Path); ok {
			sc.handleCallbackCapture(w, r, cbRule, start)
			return
		}
		scenarioID, subPath, mountPrefix := primaryScenarioID, strings.TrimPrefix(r.URL.Path, "/"), ""
		if sc.cfg != nil {
			if m, sub, ok := sc.cfg.matchMount(r.URL.Path); ok {
				if m.kind != domainsite.MountKindScenario {
					if !servePageMethod(w, r) {
						return
					}
					status, written := m.statusCode, 0
					if m.kind == domainsite.MountKindStaticText {
						w.Header()["Content-Type"] = m.ctHeader
						m.write(w, r, m.statusCode)
						written = len(m.body)
					} else {
						http.Redirect(w, r, m.redirectURL, m.statusCode)
					}
					if !sr.previewTokenForRequest(r, sc.siteID) {
						sc.logUntrackedVisit(r, r.URL.Path, status, written, start)
					}
					return
				}
				scenarioID, subPath, mountPrefix = m.scenarioID, sub, m.pathPrefix
			}
			if scenarioID == "" || sr.flowEngine == nil {
				if servePageMethod(w, r) {
					sc.serveFallbackAndLog(w, r, start)
				}
				return
			}
		}
		sc.dispatchScenarioPath(w, r, scenarioID, subPath, mountPrefix, start)
	}
}

func (sc siteCtx) dispatchScenarioPath(w http.ResponseWriter, r *http.Request, scenarioID, path, mountPrefix string, start time.Time) {
	sr := sc.sr
	if path == "" || r.URL.RawQuery != "" {
		if sc.tryEntryLink(w, r, scenarioID, mountPrefix, start) {
			return
		}
	}
	if path == "" {
		if !servePageMethod(w, r) {
			return
		}
		if scenario, serr := sr.loadScenario(r.Context(), scenarioID); serr == nil && sr.flowEngine != nil {
			if entryPage, eerr := sr.flowEngine.RuntimeFindEntryPage(r.Context(), scenario); eerr == nil {
				if tok, raw, tracked, preview, allowed := sc.checkPageAccess(w, r, entryPage.RequireToken, start); allowed {
					sc.redirectWithToken(w, r, mountPrefix, "/"+strings.Trim(entryPage.Path, "/"), raw, tracked)
					sc.recordPageVisit(r, tok, tracked, preview, http.StatusFound, 0, start, nil)
				}
				return
			}
		}
		sc.serveFallbackAndLog(w, r, start)
		return
	}
	var page store.ScenarioPage
	var err error
	if sr.flowEngine != nil {
		page, err = sr.flowEngine.RuntimePageByPath(r.Context(), scenarioID, path)
	} else {
		page, err = sr.store.GetScenarioPageByPath(r.Context(), scenarioID, path)
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			if r.URL.RawQuery == "" && sc.tryEntryLink(w, r, scenarioID, mountPrefix, start) {
				return
			}
			if servePageMethod(w, r) {
				sc.serveFallbackAndLog(w, r, start)
			}
			return
		}
		logutil.Errorf("load scenario page %s/%s: %v", scenarioID, path, err)
		http.Error(w, "page unavailable", http.StatusInternalServerError)
		return
	}
	if !allowMethod(w, pick(page.PageType == "proxy", isProxyMethod(r.Method), isGetOrHead(r.Method))) {
		return
	}
	sc.serveScenarioPage(w, r, scenarioID, page, mountPrefix)
}

func (sc siteCtx) checkPageAccess(w http.ResponseWriter, r *http.Request, requireToken int, start time.Time) (store.TrackingToken, string, bool, bool, bool) {
	sr := sc.sr
	tok, raw, tracked := sc.pageTokenForRequest(r)
	preview := sr.previewTokenForRequest(r, sc.siteID)
	if (requireToken != 0 && !tracked && !preview) ||
		(tracked && !preview && sc.cfg != nil && sc.cfg.fallback.afterCampaignEnd && sr.campaignEnded(context.WithoutCancel(r.Context()), tok.CampaignID)) {
		sc.serveFallbackAndLog(w, r, start)
		return tok, raw, tracked, preview, false
	}
	return tok, raw, tracked, preview, true
}

var htmlGzipPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, 4)
		return w
	},
}

var htmlBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 8<<10))
	},
}

func writeHTMLResp(w http.ResponseWriter, r *http.Request, body string, cookieMode ...bool) {
	hdr := w.Header()
	hdr["Referrer-Policy"], hdr["Content-Type"] = noReferrerHeader, htmlContentTypeHeader
	hdr["Cache-Control"] = []string{"private, no-store, max-age=0"}
	isCookie := len(cookieMode) > 0 && cookieMode[0]
	if isCookie {
		hdr["Vary"] = []string{"Cookie"}
	}
	if len(body) >= 1024 && r != nil && util.RequestAcceptsGzip(r) {
		buf := htmlBufPool.Get().(*bytes.Buffer)
		buf.Reset()
		gz := htmlGzipPool.Get().(*gzip.Writer)
		gz.Reset(buf)
		_, werr := io.WriteString(gz, body)
		cerr := gz.Close()
		gz.Reset(io.Discard)
		htmlGzipPool.Put(gz)
		if werr == nil && cerr == nil && buf.Len() > 0 && buf.Len() < len(body) {
			if isCookie {
				hdr["Vary"] = []string{"Accept-Encoding, Cookie"}
			} else {
				hdr["Vary"] = varyAcceptEncHeader
			}
			hdr["Content-Encoding"] = gzipEncodingHeader
			hdr["Content-Length"] = []string{strconv.Itoa(buf.Len())}
			if r.Method != http.MethodHead {
				_, _ = w.Write(buf.Bytes())
			} else {
				w.WriteHeader(http.StatusOK)
			}
			if buf.Cap() <= 256<<10 {
				htmlBufPool.Put(buf)
			}
			return
		}
		if buf.Cap() <= 256<<10 {
			htmlBufPool.Put(buf)
		}
	}
	hdr["Content-Length"] = []string{strconv.Itoa(len(body))}
	if r != nil && r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = io.WriteString(w, body)
}

func (sc siteCtx) serveScenarioPage(w http.ResponseWriter, r *http.Request, scenarioID string, page store.ScenarioPage, mountPrefix string) {
	sr := sc.sr
	start := time.Now()
	scenario, serr := sr.loadScenario(r.Context(), scenarioID)
	if serr != nil {
		http.Error(w, "page unavailable", http.StatusInternalServerError)
		return
	}
	tok, rawToken, tracked, preview, allowed := sc.checkPageAccess(w, r, page.RequireToken, start)
	if !allowed {
		return
	}
	if page.PageType == "redirect" || page.PageType == "external" || page.PageType == "proxy" {
		if tracked && sr.flowEngine != nil && !sc.checkSpecialPageAccess(w, r, scenario, page, rawToken, mountPrefix) {
			return
		}
		if sc.serveSpecialPage(w, r, page, tok, tracked, preview, start) {
			return
		}
	}
	behaviors, berr := sr.resolveBehaviors(page.TrackBehaviors)
	if berr != nil {
		logutil.Errorf("sitehost: track_behaviors invalid site=%s page=%s: %v", sc.siteID, page.Path, berr)
		behaviors = domaintracking.Behaviors{}
	}
	var content string
	if tracked && sr.flowEngine != nil {
		var handled bool
		if content, handled = sc.renderTrackedPage(w, r, scenario, page, tok, rawToken, behaviors, mountPrefix); handled {
			return
		}
	}
	if content == "" {
		sc.serveAnonymousPage(w, r, scenarioID, page, tok, tracked, preview, behaviors, mountPrefix, start)
		return
	}
	sc.recordPageVisit(r, tok, tracked, preview, http.StatusOK, len(content), start, nil)
	writeHTMLResp(w, r, content, sc.cfg.isCookieSession())
}

func (sc siteCtx) checkSpecialPageAccess(w http.ResponseWriter, r *http.Request, scenario store.Scenario, page store.ScenarioPage, rawToken, mountPrefix string) bool {
	policy := scenario.AccessPolicy
	if policy == "" {
		policy = "visited_or_current"
	}
	if policy != "current_only" && policy != "visited_or_current" {
		return true
	}
	bgCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	tokHash := flowengine.TokenHash(rawToken)
	session, err := sc.sr.flowEngine.GetSessionByHash(bgCtx, tokHash)
	if err != nil {
		switch {
		case errors.Is(err, flowengine.ErrSessionInactive):
			if doneSess, derr := sc.sr.flowEngine.CachedSessionByHash(bgCtx, tokHash); derr == nil &&
				doneSess.Status == "completed" && doneSess.ScenarioID == scenario.ID {
				if completion := strings.Trim(scenario.CompletionPath, "/"); completion != "" {
					if completion == strings.Trim(page.Path, "/") {
						return true
					}
					sc.redirectWithToken(w, r, mountPrefix, "/"+completion, rawToken, true)
					return false
				}
			}
			http.Error(w, "session ended", http.StatusForbidden)
			return false
		case errors.Is(err, store.ErrNotFound):
			entryPage, eerr := sc.sr.flowEngine.RuntimeFindEntryPage(bgCtx, scenario)
			if eerr == nil && entryPage.ID == page.ID {
				return true
			}
			if eerr == nil {
				sc.redirectWithToken(w, r, mountPrefix, "/"+strings.Trim(entryPage.Path, "/"), rawToken, true)
				return false
			}
			http.Error(w, "access denied", http.StatusForbidden)
			return false
		default:
			logutil.Errorf("sitehost: check special page session lookup page=%s: %v", page.Path, err)
			http.Error(w, "session unavailable", http.StatusInternalServerError)
			return false
		}
	}
	if session == nil || session.ScenarioID != scenario.ID {
		http.Error(w, "access denied", http.StatusForbidden)
		return false
	}
	if session.CurrentPageID == page.ID {
		return true
	}
	if policy == "visited_or_current" {
		trimmed := strings.Trim(page.Path, "/")
		want := "/" + trimmed
		var visited []struct {
			Path string `json:"path"`
		}
		if json.Unmarshal([]byte(session.VisitedPages), &visited) == nil {
			for _, vp := range visited {
				if vp.Path == want || vp.Path == trimmed {
					return true
				}
			}
		}
	}
	if cur, cerr := sc.sr.flowEngine.RuntimePageByID(bgCtx, session.ScenarioID, session.CurrentPageID); cerr == nil {
		sc.redirectWithToken(w, r, mountPrefix, "/"+strings.Trim(cur.Path, "/"), rawToken, true)
		return false
	}
	if entryPage, eerr := sc.sr.flowEngine.RuntimeFindEntryPage(bgCtx, scenario); eerr == nil && entryPage.ID != page.ID {
		sc.redirectWithToken(w, r, mountPrefix, "/"+strings.Trim(entryPage.Path, "/"), rawToken, true)
		return false
	}
	http.Error(w, "access denied", http.StatusForbidden)
	return false
}

func (sc siteCtx) serveSpecialPage(w http.ResponseWriter, r *http.Request, page store.ScenarioPage, tok store.TrackingToken, tracked, preview bool, start time.Time) bool {
	if page.PageType != "redirect" && page.PageType != "external" && page.PageType != "proxy" {
		return false
	}
	var pcfg struct {
		URL       string `json:"url"`
		Sandbox   string `json:"sandbox"`
		TargetURL string `json:"target_url"`
	}
	_ = json.Unmarshal([]byte(page.ConfigJSON), &pcfg)
	switch page.PageType {
	case "redirect":
		if strings.TrimSpace(pcfg.URL) == "" {
			return false
		}
		if !safeweb.ValidRedirectTarget(pcfg.URL) {
			logutil.Warnf("sitehost: redirect page %s has blocked target %q", page.Path, pcfg.URL)
			http.Error(w, "invalid redirect target", http.StatusBadRequest)
			return true
		}
		sc.recordPageVisit(r, tok, tracked, preview, http.StatusFound, 0, start, map[string]any{"redirect_to": pcfg.URL})
		http.Redirect(w, r, pcfg.URL, http.StatusFound)
	case "external":
		if !safeweb.ValidRedirectTarget(pcfg.URL) {
			logutil.Warnf("sitehost: external page %s has URL %q", page.Path, pcfg.URL)
			sc.pageConfigError(w, r, page, tok, tracked, start, "external", "嵌入地址为空或不被允许")
			return true
		}
		ext := fmt.Sprintf(`<!DOCTYPE html><html><head><meta charset="utf-8"><title>%s</title></head><body style="margin:0"><iframe src="%s" sandbox="%s" style="width:100%%;height:100vh;border:none"></iframe></body></html>`,
			html.EscapeString(page.Title), html.EscapeString(pcfg.URL), html.EscapeString(cmp.Or(pcfg.Sandbox, "allow-scripts allow-same-origin")))
		sc.recordPageVisit(r, tok, tracked, preview, http.StatusOK, len(ext), start, nil)
		writeHTMLResp(w, r, ext)
	case "proxy":
		if pcfg.TargetURL == "" {
			sc.pageConfigError(w, r, page, tok, tracked, start, "proxy", "目标地址为空")
			return true
		}
		rp, err := sc.sr.proxyForURL(pcfg.TargetURL, sc.cfg.entryTokenQueryKeys(), sc.cfg.isCookieSession())
		if err != nil {
			logutil.Warnf("sitehost: proxy page %s target %q rejected: %v", page.Path, pcfg.TargetURL, err)
			sc.pageConfigError(w, r, page, tok, tracked, start, "proxy", "目标地址不被允许")
			return true
		}
		rec := &statusRecorder{ResponseWriter: w}
		rp.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), proxyVictimTLSKey{}, shared.RequestIsTLS(r))))
		sc.recordPageVisit(r, tok, tracked, preview, cmp.Or(rec.code, http.StatusOK), rec.written, start, nil)
	}
	return true
}

func redactTokenForLog(raw string) string {
	if raw == "" {
		return ""
	}
	h := secret.SHA256Hex(raw)
	if len(h) > 8 {
		return "sha256:" + h[:8]
	}
	return "redacted"
}

func (sc siteCtx) renderTrackedPage(w http.ResponseWriter, r *http.Request, scenario store.Scenario, page store.ScenarioPage, tok store.TrackingToken, raw string, behaviors domaintracking.Behaviors, mountPrefix string) (string, bool) {
	sr := sc.sr
	cookieMode := sc.cfg.isCookieSession()
	bgCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
	defer cancel()
	tokHash := cmp.Or(tok.TokenHash, flowengine.TokenHash(raw))
	session, serr := sr.flowEngine.GetSessionByHash(bgCtx, tokHash)
	completedRender := false
	if serr != nil {
		switch {
		case errors.Is(serr, flowengine.ErrSessionInactive):
			doneSess, derr := sr.flowEngine.CachedSessionByHash(bgCtx, tokHash)
			if derr == nil && doneSess.Status == "completed" && doneSess.ScenarioID == scenario.ID {
				if completion := strings.Trim(scenario.CompletionPath, "/"); completion != "" && completion != strings.Trim(page.Path, "/") {
					sc.redirectWithToken(w, r, mountPrefix, "/"+completion, raw, true)
					return "", true
				}
				// Completed session visiting CompletionPath / debrief page: render read-only with session vars & active telemetry.
				session = &doneSess
				completedRender = true
			} else if page.RequireToken != 0 {
				// Expired or otherwise non-completed inactive session must never fall through
				// to anonymous rendering on a token-required page.
				sc.serveFallbackAndLog(w, r, time.Now())
				return "", true
			}
		case errors.Is(serr, store.ErrNotFound):
			entryPage, eerr := sr.flowEngine.RuntimeFindEntryPage(bgCtx, scenario)
			initPageID := ""
			if eerr == nil {
				initPageID = entryPage.ID
			}
			if _, newSess, cerr := sr.flowEngine.CreateSessionWithToken(bgCtx, raw, scenario.ID, tok.CampaignID, tok.TargetID, initPageID); cerr != nil {
				if existing, rerr := sr.flowEngine.GetSessionByHash(bgCtx, tokHash); rerr != nil {
					logutil.Errorf("flow: create session token=%s: %v (re-read: %v)", redactTokenForLog(raw), cerr, rerr)
					http.Error(w, "session unavailable", http.StatusInternalServerError)
					return "", true
				} else {
					session = existing
				}
			} else {
				if eerr == nil && page.ID != entryPage.ID {
					sc.redirectWithToken(w, r, mountPrefix, "/"+strings.Trim(entryPage.Path, "/"), raw, true)
					return "", true
				}
				session = &newSess
			}
		default:
			logutil.Errorf("flow: session lookup token=%s: %v", redactTokenForLog(raw), serr)
			http.Error(w, "session unavailable", http.StatusInternalServerError)
			return "", true
		}
	}
	if session != nil && session.ScenarioID != scenario.ID {
		logutil.Infof("sitehost: session scenario %s != site scenario %s; rendering anonymously", session.ScenarioID, scenario.ID)
		session = nil
	}
	if session == nil {
		return "", false
	}
	renderOpts := sc.cfg.renderOptions(mountPrefix)
	renderOpts.Meta = sc.submitMeta(r)
	renderOpts.Meta.TokenID = tok.ID
	renderOpts.Meta.MountPrefix = mountPrefix
	renderOpts.RedactPasswords = sr.campaignRedactsPasswords(bgCtx, tok.CampaignID)
	renderOpts.RedactPasswordsResolved = true
	renderOpts.CookieSession = cookieMode
	renderOpts.TokenParam = sc.cfg.entryURLParam()
	if completedRender {
		rendered, rerr := sr.flowEngine.RenderCompletedPage(bgCtx, session, page, behaviors, renderOpts)
		if rerr != nil {
			logutil.Errorf("flow: render completed page=%s token=%s: %v", page.Path, redactTokenForLog(raw), rerr)
			http.Error(w, "page unavailable", http.StatusInternalServerError)
			return "", true
		}
		return rendered, false
	}
	rendered, rerr := sr.flowEngine.RenderPage(bgCtx, session, page, behaviors, renderOpts)
	if rerr != nil {
		var accessErr *flowengine.AccessDeniedError
		var redirectErr *flowengine.RedirectRequiredError
		if errors.As(rerr, &accessErr) {
			sc.redirectWithToken(w, r, mountPrefix, accessErr.RedirectPath, raw, true)
		} else if errors.As(rerr, &redirectErr) {
			sc.redirectWithToken(w, r, mountPrefix, redirectErr.URL, raw, true)
		} else {
			logutil.Errorf("flow: render page=%s token=%s: %v", page.Path, redactTokenForLog(raw), rerr)
			http.Error(w, "page unavailable", http.StatusInternalServerError)
		}
		return "", true
	}
	return rendered, false
}

func (sc siteCtx) serveAnonymousPage(w http.ResponseWriter, r *http.Request, scenarioID string, page store.ScenarioPage, tok store.TrackingToken, tracked, preview bool, behaviors domaintracking.Behaviors, mountPrefix string, start time.Time) {
	sr := sc.sr
	renderOpts := sc.cfg.renderOptions(mountPrefix)
	renderOpts.CookieSession = sc.cfg.isCookieSession()
	renderOpts.TokenParam = sc.cfg.entryURLParam()
	var content string
	if sr.flowEngine != nil {
		if anon, err := sr.flowEngine.RenderAnonymousPage(r.Context(), page, behaviors, renderOpts); err != nil {
			logutil.Errorf("flow: anonymous render page=%s: %v", page.Path, err)
		} else {
			content = anon
		}
	}
	content = cmp.Or(content, flowengine.EnsureDocumentShell(flowengine.StripUnfilledMarkers(page.HTMLContent), page.Title))
	art := sr.cachedRenderedResp(renderedRespKey{
		scenarioID: scenarioID, pageID: page.ID, pageBehaviors: page.TrackBehaviors,
		flowPrefix: renderOpts.FlowPrefix, eventPrefix: renderOpts.EventPrefix, assetsPrefix: renderOpts.AssetsPrefix, mountPrefix: renderOpts.MountPrefix,
		tokenParam: renderOpts.TokenParam, cookieSession: renderOpts.CookieSession,
		pageUpdatedNano: page.UpdatedAt.UnixNano(),
	}, content)
	hdr := w.Header()
	hdr["Referrer-Policy"], hdr["Content-Type"] = noReferrerHeader, htmlContentTypeHeader
	if sc.cfg.isCookieSession() {
		hdr["Cache-Control"] = []string{"private, no-store, max-age=0"}
		if len(art.gzip) > 0 {
			hdr["Vary"] = []string{"Accept-Encoding, Cookie"}
		} else {
			hdr["Vary"] = []string{"Cookie"}
		}
	} else if len(art.gzip) > 0 {
		hdr["Vary"] = varyAcceptEncHeader
	}
	if art.etag != "" {
		hdr["Etag"] = art.etagHeader
		if etagMatched(r, art.etag) {
			sc.recordPageVisit(r, tok, tracked, preview, http.StatusNotModified, 0, start, nil)
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	sc.recordPageVisit(r, tok, tracked, preview, http.StatusOK, len(art.body), start, nil)
	art.write(w, r, 0)
}

type statusRecorder struct {
	http.ResponseWriter
	code, written int
	wroteHead     bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wroteHead {
		s.code, s.wroteHead = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}
func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.wroteHead {
		s.code, s.wroteHead = http.StatusOK, true
	}
	n, err := s.ResponseWriter.Write(b)
	s.written += n
	return n, err
}
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

type headerOverrideWriter struct {
	http.ResponseWriter
	cfg                   *compiledSiteConfig
	isAssetRoute, applied bool
}

func (hw *headerOverrideWriter) applyOnce() {
	if !hw.applied {
		hw.applied = true
		hw.cfg.applyHeadersOnWrite(hw.ResponseWriter, hw.isAssetRoute)
	}
}
func (hw *headerOverrideWriter) WriteHeader(code int) {
	hw.applyOnce()
	hw.ResponseWriter.WriteHeader(code)
}
func (hw *headerOverrideWriter) Write(b []byte) (int, error) {
	hw.applyOnce()
	return hw.ResponseWriter.Write(b)
}
func (hw *headerOverrideWriter) Unwrap() http.ResponseWriter { return hw.ResponseWriter }

func (sc siteCtx) pageConfigError(w http.ResponseWriter, r *http.Request, page store.ScenarioPage, tok store.TrackingToken, tracked bool, start time.Time, kind, reason string) {
	sc.recordPageVisit(r, tok, tracked, false, http.StatusBadGateway, 0, start, nil)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadGateway)
	fmt.Fprintf(w, `<!DOCTYPE html><html><head><meta charset="utf-8"><title>%s</title></head>`+
		`<body style="font-family:system-ui,sans-serif;padding:2rem"><h1 style="font-size:1.1rem">此页面暂时无法显示</h1>`+
		`<p style="color:#555">页面暂时不可用（%s: %s），请稍后重试。</p></body></html>`,
		html.EscapeString(page.Title), html.EscapeString(kind), html.EscapeString(reason))
}

const adminSessionCookieName = "phishguard_session"

func (sr *Runner) proxyForURL(rawURL string, tokenQueryKeys []string, cookieMode bool) (*httputil.ReverseProxy, error) {
	trimmed := strings.TrimSpace(rawURL)
	stripKeys := make([]string, 0, len(tokenQueryKeys)+2)
	for _, k := range append([]string{"t", "preview"}, tokenQueryKeys...) {
		if k = strings.TrimSpace(k); k != "" && !slices.Contains(stripKeys, k) {
			stripKeys = append(stripKeys, k)
		}
	}
	slices.Sort(stripKeys)
	cacheSuffix := "\x00" + strings.Join(stripKeys, ",") + "\x00" + pick(cookieMode, "1", "0")
	key := trimmed
	if u, err := url.Parse(key); err == nil {
		key = u.String()
	}
	key += cacheSuffix
	sr.proxyMu.Lock()
	if rp, ok := sr.proxyCache[key]; ok {
		sr.proxyMu.Unlock()
		return rp, nil
	}
	sr.proxyMu.Unlock()
	target, err := safeweb.ValidateURL(trimmed)
	if err != nil {
		return nil, err
	}
	targetKey := target.String() + cacheSuffix
	sr.proxyMu.Lock()
	defer sr.proxyMu.Unlock()
	if rp, ok := sr.proxyCache[targetKey]; ok {
		if key != targetKey {
			sr.proxyCache[key] = rp
		}
		return rp, nil
	}
	if sr.proxyTransport == nil {
		sr.proxyTransport = safeweb.NewProxyTransport()
	}
	targetPath := cmp.Or(target.Path, "/")
	targetRawPath := target.RawPath
	rp := &httputil.ReverseProxy{
		Transport: sr.proxyTransport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			// Avoid double-joining the local scenario page path onto target.Path.
			pr.Out.URL.Path = targetPath
			pr.Out.URL.RawPath = targetRawPath
			pr.Out.Host = target.Host
			if q := pr.Out.URL.Query(); len(q) > 0 {
				changed := false
				for _, k := range stripKeys {
					if q.Has(k) {
						q.Del(k)
						changed = true
					}
				}
				if changed {
					pr.Out.URL.RawQuery = q.Encode()
				}
			}
			// Always strip local page session and admin console session cookies so
			// internal session tokens never leak to proxied third-party upstreams.
			stripRequestCookie(pr.Out, pageSessionCookieName)
			stripRequestCookie(pr.Out, adminSessionCookieName)
			// Never leak the phishing origin, path, or partial token to third-party upstreams.
			pr.Out.Header.Del("Referer")
			if pr.Out.Header.Get("Origin") != "" {
				pr.Out.Header.Set("Origin", target.Scheme+"://"+target.Host)
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			logutil.Errorf("proxy %s -> %s: %v", r.URL.Path, target.Redacted(), err)
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	rp.ModifyResponse = func(resp *http.Response) error {
		victimTLS := false
		if resp.Request != nil {
			if v, ok := resp.Request.Context().Value(proxyVictimTLSKey{}).(bool); ok {
				victimTLS = v
			} else {
				victimTLS = shared.RequestIsTLS(resp.Request)
			}
		}
		if loc := resp.Header.Get("Location"); loc != "" {
			if parsed, perr := url.Parse(loc); perr == nil && parsed.IsAbs() && strings.EqualFold(parsed.Hostname(), target.Hostname()) {
				parsed.Scheme, parsed.Host = "", ""
				rewritten := parsed.String()
				if rewritten == "" {
					rewritten = "/"
				} else if strings.HasPrefix(rewritten, "//") || strings.HasPrefix(rewritten, "/\\") || strings.Contains(rewritten, "\\") {
					rewritten = "/" + strings.TrimLeft(strings.ReplaceAll(rewritten, "\\", "/"), "/")
				}
				resp.Header.Set("Location", rewritten)
			}
		}
		if raw := resp.Header.Values("Set-Cookie"); len(raw) > 0 {
			filtered := make([]string, 0, len(raw))
			for _, line := range raw {
				if isSetCookieNamed(line, pageSessionCookieName) || isSetCookieNamed(line, adminSessionCookieName) {
					continue
				}
				filtered = append(filtered, sanitizeSetCookie(line, victimTLS))
			}
			if len(filtered) > 0 {
				resp.Header["Set-Cookie"] = filtered
			} else {
				resp.Header.Del("Set-Cookie")
			}
		}
		return nil
	}
	if len(sr.proxyCache) >= proxyCacheCap {
		for k := range sr.proxyCache {
			delete(sr.proxyCache, k)
			break
		}
	}
	sr.proxyCache[target.String()+cacheSuffix] = rp
	return rp, nil
}

func isSetCookieNamed(line, name string) bool {
	cookieName, _, ok := strings.Cut(line, "=")
	return ok && strings.TrimSpace(cookieName) == name
}

func sanitizeSetCookie(line string, victimTLS bool) string {
	parts := strings.Split(line, ";")
	keep := parts[:1]
	for _, attr := range parts[1:] {
		name, val, _ := strings.Cut(strings.TrimSpace(attr), "=")
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "domain":
			continue
		case "secure":
			if !victimTLS {
				continue
			}
		case "samesite":
			if !victimTLS && strings.EqualFold(strings.TrimSpace(val), "none") {
				continue
			}
		}
		keep = append(keep, attr)
	}
	return strings.Join(keep, ";")
}

func (sc siteCtx) pageTokenForRequest(r *http.Request) (store.TrackingToken, string, bool) {
	if raw := pageSessionToken(r, sc.cfg); raw != "" {
		tok, _, ok := sc.sr.lookupTokenDigest(r, nil, raw)
		if ok && tok.TargetID != "" && sc.sr.tokenAllowedForSite(r, nil, tok, "page", sc.siteID) {
			return tok, raw, true
		}
	}
	return store.TrackingToken{}, "", false
}
func (sr *Runner) previewTokenForRequest(r *http.Request, id string) bool {
	raw := fastQueryParam(r.URL.RawQuery, "preview")
	return raw != "" && sr.previewTokenAllowed(raw, id)
}

func fastQueryParam(rawQuery, key string) string {
	for part := range strings.SplitSeq(rawQuery, "&") {
		if k, val, ok := strings.Cut(part, "="); k == key {
			if !ok {
				return ""
			}
			if strings.IndexAny(val, "%+") >= 0 {
				if dec, err := url.QueryUnescape(val); err == nil {
					return dec
				}
			}
			return val
		}
	}
	return ""
}

func allowMethod(w http.ResponseWriter, ok bool) bool {
	if !ok {
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
	return ok
}
func servePageMethod(w http.ResponseWriter, r *http.Request) bool {
	return allowMethod(w, isGetOrHead(r.Method))
}
func isProxyMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return true
	}
	return false
}

func appendSameOriginQueryParam(r *http.Request, target, param, val string) string {
	if param == "" || val == "" || strings.Contains(target, "\\") || strings.HasPrefix(target, "//") || strings.HasPrefix(target, "/\\") {
		return target
	}
	u, err := url.Parse(target)
	if err != nil {
		return target
	}
	if u.IsAbs() || u.Host != "" {
		reqScheme := pick(shared.RequestIsTLS(r), "https", "http")
		if !strings.EqualFold(u.Host, r.Host) || (u.Scheme != "" && !strings.EqualFold(u.Scheme, reqScheme)) {
			return target
		}
	}
	q := u.Query()
	q.Set(param, val)
	u.RawQuery = q.Encode()
	return u.String()
}

func (sr *Runner) SetAssetsDir(dir string) {
	sr.mu.Lock()
	sr.assetsDir = strings.TrimSpace(dir)
	sr.mu.Unlock()
}

func (sc siteCtx) siteAssetHandler(prefix string) http.HandlerFunc {
	sr := sc.sr
	return func(w http.ResponseWriter, r *http.Request) {
		if !servePageMethod(w, r) {
			return
		}
		if !sr.allowIP(limRedirectIP, shared.ClientIPKey(r)) {
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		sr.mu.RLock()
		dir := sr.assetsDir
		sr.mu.RUnlock()
		if dir == "" {
			http.NotFound(w, r)
			return
		}
		var asset store.SiteAsset
		var err error
		errBody, logTag := "favicon unavailable", "load site favicon "+sc.siteID
		if prefix != "" {
			name := strings.TrimPrefix(r.URL.Path, prefix)
			if name == "" || strings.Contains(name, "/") || !domainsite.ValidAssetName(name) {
				http.NotFound(w, r)
				return
			}
			errBody, logTag = "asset unavailable", "load site asset "+sc.siteID+"/"+name
			asset, err = sr.cachedSiteAssetMeta(r.Context(), sc.siteID, name)
		} else {
			asset, err = sr.cachedSiteAssetMeta(r.Context(), sc.siteID, "")
		}
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				http.NotFound(w, r)
				return
			}
			logutil.Errorf("%s: %v", logTag, err)
			http.Error(w, errBody, http.StatusInternalServerError)
			return
		}
		trackedDownload := false
		if prefix != "" {
			trackedDownload = sc.maybeTrackAssetDownload(r, asset, time.Now())
		}
		sr.serveAssetFile(w, r, dir, asset, trackedDownload)
	}
}

func (sc siteCtx) maybeTrackAssetDownload(r *http.Request, asset store.SiteAsset, started time.Time) bool {
	sr := sc.sr
	if r.Method != http.MethodGet {
		return false
	}
	tok, _, tracked := sc.pageTokenForRequest(r)
	if !tracked {
		return false
	}
	explicitDL := fastQueryParam(r.URL.RawQuery, "dl") == "1"
	if sc.cfg.isCookieSession() {
		if !explicitDL || !allowCookieSameOrigin(r) {
			return false
		}
	} else {
		ct, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(asset.ContentType)), ";")
		ct = strings.TrimSpace(ct)
		passive := strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "font/") || ct == "text/css" || ct == "text/javascript" || ct == "application/javascript"
		if !explicitDL && !(strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")), "document") && !passive) {
			return false
		}
	}
	bgCtx := context.WithoutCancel(r.Context())
	if sc.cfg != nil && sc.cfg.fallback.afterCampaignEnd && sr.campaignEnded(bgCtx, tok.CampaignID) {
		return false
	}
	if !sr.allowTokRaw(limLinkDedupe, tok.ID+"|file_downloaded|"+r.URL.Path) {
		return true
	}
	label := truncateUTF8(cmp.Or(strings.TrimSpace(r.URL.Query().Get("lbl")), asset.Name), 128)
	fields := map[string]any{
		"href": r.URL.Path, "label": label, "file_name": asset.Name, "link_kind": "download",
		"size_bytes": asset.SizeBytes, "source": "server_asset", "goal": fastQueryParam(r.URL.RawQuery, "goal") == "1",
	}
	ref := sc.referer(r)
	if ref != "" {
		fields["from_path"] = ref
	}
	ip := shared.ClientIP(r)
	if email, personID := sr.cachedTargetInfo(bgCtx, tok.CampaignID, tok.TargetID); email != "" || personID != "" {
		sr.writeVisitLogRowWithReferer(r, sc.siteID, r.URL.Path, ip, email, personID, ref, true, http.StatusOK, int(asset.SizeBytes), started)
	}
	ev := sc.newCampaignEventWithReferer(r, tok, string(domaintracking.EventFileDownloaded), ip, ref, detectSuspiciousActivity(r), campaignEventMetadataJSON(r, "{}", fields))
	if err := sr.recordCampaignEvent(bgCtx, ev); err != nil {
		logutil.Errorf("WriteCampaignEvent(file_downloaded) campaign=%s target=%s: %v", tok.CampaignID, tok.TargetID, err)
	}
	return true
}

func etagMatched(r *http.Request, etag string) bool {
	return util.ETagMatches(r.Header.Get("If-None-Match"), etag)
}

func (sr *Runner) serveAssetFile(w http.ResponseWriter, r *http.Request, dir string, asset store.SiteAsset, noCache ...bool) {
	path, err := attachmentfile.StoragePath(dir, asset.StorageName)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	privateNoStore := (len(noCache) > 0 && noCache[0]) || fastQueryParam(r.URL.RawQuery, "dl") == "1"
	etag := ""
	if len(asset.SHA256) >= 16 {
		etag = `"` + asset.SHA256[:16] + `"`
	}
	hdr := w.Header()
	hdr["Content-Type"] = []string{asset.ContentType}
	if privateNoStore {
		hdr["Cache-Control"] = []string{"private, no-store, max-age=0"}
	} else {
		hdr["Cache-Control"] = []string{"public, max-age=600"}
	}
	hdr["X-Content-Type-Options"] = []string{"nosniff"}
	hdr["Content-Security-Policy"] = []string{"default-src 'none'; sandbox"}
	if etag != "" {
		hdr["Etag"] = []string{etag}
		if !privateNoStore && etagMatched(r, etag) {
			if isCompressibleContentType(asset.ContentType) && asset.SizeBytes >= 1024 {
				hdr["Vary"] = varyAcceptEncHeader
			}
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	key := assetBlobKey{dir, asset.StorageName, asset.SHA256}
	blob, hit := sr.assetCache.get(key)
	var f *os.File
	if !hit {
		if asset.SizeBytes > 0 && asset.SizeBytes <= assetCacheMaxFileBytes {
			loaded, rerr := sr.sfAssetBlob.Do(key, func() (*compressedBody, error) {
				if b, ok := sr.assetCache.get(key); ok {
					return b, nil
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return nil, err
				}
				return sr.assetCache.put(key, data, asset.ContentType), nil
			})
			if rerr != nil {
				http.NotFound(w, r)
				return
			}
			blob, hit = loaded, true
		} else if f, err = os.Open(path); err != nil {
			http.NotFound(w, r)
			return
		} else {
			defer f.Close()
		}
	}
	if hit && len(blob.gzip) > 0 {
		hdr["Vary"] = varyAcceptEncHeader
	}
	if hit && r.Header.Get("Range") == "" {
		blob.write(w, r, 0)
		return
	}
	if hit {
		http.ServeContent(w, r, asset.Name, time.Time{}, bytes.NewReader(blob.body))
		return
	}
	http.ServeContent(w, r, asset.Name, time.Time{}, f)
}
