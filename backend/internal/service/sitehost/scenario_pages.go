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

	"fishtool/internal/api/shared"
	"fishtool/internal/attachmentfile"
	domainsite "fishtool/internal/domain/site"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/logutil"
	"fishtool/internal/secret"
	flowengine "fishtool/internal/service/flow"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/i18n"
	"fishtool/pkg/safeweb"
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

func pick[T any](cond bool, t, f T) T {
	if cond {
		return t
	}
	return f
}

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
			(h.canonKey == "Content-Security-Policy" && isAssetRoute && len(hdr["Content-Security-Policy"]) > 0) {
			continue
		}
		hdr[h.canonKey] = h.values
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
				sr.policyDeniedCount.Add(1)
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
				sr.logUntrackedVisit(r, siteID, r.URL.Path, status, written, start)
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
	path, _, _ := strings.Cut(strings.TrimSpace(req.Path), "?")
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
		res.RedirectURL = "/"
		if ep, ok := sr.findSimEntryPage(ctx, ss.ScenarioID); ok {
			res.RedirectURL = "/" + strings.Trim(ep.Path, "/")
		}
		return done(act, path, http.StatusFound)
	case strings.HasPrefix(path, eventSlash):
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
			return sr.simulateScenarioRoute(ctx, res, cfg, m.scenarioID, m.pathPrefix, subPath, method, req.HasToken), nil
		}
	}
	if ss.ScenarioID == "" {
		return simFallback(res, cfg, "fallback", "no_scenario"), nil
	}
	return sr.simulateScenarioRoute(ctx, res, cfg, ss.ScenarioID, "", strings.TrimPrefix(path, "/"), method, req.HasToken), nil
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

func redirectWithToken(w http.ResponseWriter, r *http.Request, mountPrefix, target string, tracked bool, cfg *compiledSiteConfig) {
	http.Redirect(w, r, withRequestAccessToken(r, applyMountPrefix(mountPrefix, target), tracked, cfg.entryURLParam()), http.StatusFound)
}

func (sr *Runner) serveFallbackAndLog(w http.ResponseWriter, r *http.Request, id string, cfg *compiledSiteConfig, start time.Time) {
	status, written := serveFallback(w, r, cfg)
	sr.logUntrackedVisit(r, id, r.URL.Path, status, written, start)
}

func (sr *Runner) siteDispatchHandler(id, primaryScenarioID string, cfg *compiledSiteConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !sr.allowIP(limPageIP, shared.ClientIPKey(r)) {
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		start := time.Now()
		if cbRule, ok := cfg.matchCallback(r.URL.Path); ok {
			sr.handleCallbackCapture(w, r, id, cfg, cbRule, start)
			return
		}
		scenarioID, subPath, mountPrefix := primaryScenarioID, strings.TrimPrefix(r.URL.Path, "/"), ""
		if cfg != nil {
			if m, sub, ok := cfg.matchMount(r.URL.Path); ok {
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
					if !sr.previewTokenForRequest(r, id) {
						sr.logUntrackedVisit(r, id, r.URL.Path, status, written, start)
					}
					return
				}
				scenarioID, subPath, mountPrefix = m.scenarioID, sub, m.pathPrefix
			}
			if scenarioID == "" || sr.flowEngine == nil {
				if servePageMethod(w, r) {
					sr.serveFallbackAndLog(w, r, id, cfg, start)
				}
				return
			}
		}
		sr.dispatchScenarioPath(w, r, id, scenarioID, subPath, mountPrefix, cfg, start)
	}
}

func (sr *Runner) dispatchScenarioPath(w http.ResponseWriter, r *http.Request, id, scenarioID, path, mountPrefix string, cfg *compiledSiteConfig, start time.Time) {
	if sr.tryEntryLink(w, r, id, scenarioID, mountPrefix, cfg, start) {
		return
	}
	if path == "" {
		if !servePageMethod(w, r) {
			return
		}
		if scenario, serr := sr.loadScenario(r.Context(), scenarioID); serr == nil && sr.flowEngine != nil {
			if entryPage, eerr := sr.flowEngine.RuntimeFindEntryPage(r.Context(), scenario); eerr == nil {
				if tok, tracked, preview, allowed := sr.checkPageAccess(w, r, id, entryPage.RequireToken, cfg, start); allowed {
					redirectWithToken(w, r, mountPrefix, "/"+strings.Trim(entryPage.Path, "/"), tracked, cfg)
					sr.recordPageVisit(r, id, tok, tracked, preview, http.StatusFound, 0, start, nil)
				}
				return
			}
		}
		sr.serveFallbackAndLog(w, r, id, cfg, start)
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
			if servePageMethod(w, r) {
				sr.serveFallbackAndLog(w, r, id, cfg, start)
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
	sr.serveScenarioPageWithOpts(w, r, id, scenarioID, page, mountPrefix, cfg)
}

func (sr *Runner) checkPageAccess(w http.ResponseWriter, r *http.Request, id string, requireToken int, cfg *compiledSiteConfig, start time.Time) (store.TrackingToken, bool, bool, bool) {
	tok, tracked := sr.pageTokenForRequest(r, id)
	preview := sr.previewTokenForRequest(r, id)
	if (requireToken != 0 && !tracked && !preview) ||
		(tracked && !preview && cfg != nil && cfg.fallback.afterCampaignEnd && sr.campaignEnded(context.WithoutCancel(r.Context()), tok.CampaignID)) {
		sr.serveFallbackAndLog(w, r, id, cfg, start)
		return tok, tracked, preview, false
	}
	return tok, tracked, preview, true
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

func writeHTMLResp(w http.ResponseWriter, r *http.Request, body string) {
	hdr := w.Header()
	hdr["Referrer-Policy"], hdr["Content-Type"] = noReferrerHeader, htmlContentTypeHeader
	if len(body) >= 1024 && r != nil && acceptsGzip(r) {
		buf := htmlBufPool.Get().(*bytes.Buffer)
		buf.Reset()
		gz := htmlGzipPool.Get().(*gzip.Writer)
		gz.Reset(buf)
		_, werr := io.WriteString(gz, body)
		cerr := gz.Close()
		gz.Reset(io.Discard)
		htmlGzipPool.Put(gz)
		if werr == nil && cerr == nil && buf.Len() > 0 && buf.Len() < len(body) {
			hdr["Vary"] = varyAcceptEncHeader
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

func (sr *Runner) serveScenarioPageWithOpts(w http.ResponseWriter, r *http.Request, id, scenarioID string, page store.ScenarioPage, mountPrefix string, cfg *compiledSiteConfig) {
	start := time.Now()
	scenario, serr := sr.loadScenario(r.Context(), scenarioID)
	if serr != nil {
		http.Error(w, "page unavailable", http.StatusInternalServerError)
		return
	}
	tok, tracked, preview, allowed := sr.checkPageAccess(w, r, id, page.RequireToken, cfg, start)
	if !allowed || sr.serveSpecialPage(w, r, id, page, tok, tracked, preview, cfg, start) {
		return
	}
	siteBehavRaw := sr.cachedSiteTrackBehaviors(r.Context(), id)
	behaviors, berr := sr.resolveBehaviors(siteBehavRaw, page.TrackBehaviors)
	if berr != nil {
		logutil.Errorf("sitehost: track_behaviors invalid site=%s page=%s: %v", id, page.Path, berr)
		behaviors = domaintracking.Behaviors{}
	}
	var content string
	if tracked && sr.flowEngine != nil {
		var handled bool
		if content, handled = sr.renderTrackedPage(w, r, scenario, page, tok, behaviors, mountPrefix, cfg); handled {
			return
		}
	}
	if content == "" {
		sr.serveAnonymousPage(w, r, id, scenarioID, page, tok, tracked, preview, siteBehavRaw, behaviors, mountPrefix, cfg, start)
		return
	}
	sr.recordPageVisit(r, id, tok, tracked, preview, http.StatusOK, len(content), start, nil)
	writeHTMLResp(w, r, content)
}

func (sr *Runner) serveSpecialPage(w http.ResponseWriter, r *http.Request, id string, page store.ScenarioPage, tok store.TrackingToken, tracked, preview bool, cfg *compiledSiteConfig, start time.Time) bool {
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
		if !safeweb.ValidRedirectTarget(pcfg.URL) {
			logutil.Warnf("sitehost: redirect page %s has blocked target %q", page.Path, pcfg.URL)
			http.Error(w, "invalid redirect target", http.StatusBadRequest)
			return true
		}
		if pcfg.URL == "" {
			return false
		}
		sr.recordPageVisit(r, id, tok, tracked, preview, http.StatusFound, 0, start, map[string]any{"redirect_to": pcfg.URL})
		http.Redirect(w, r, pcfg.URL, http.StatusFound)
	case "external":
		if !safeweb.ValidRedirectTarget(pcfg.URL) {
			logutil.Warnf("sitehost: external page %s has URL %q", page.Path, pcfg.URL)
			sr.pageConfigError(w, r, id, page, tok, tracked, start, "external", "嵌入地址为空或不被允许")
			return true
		}
		ext := fmt.Sprintf(`<!DOCTYPE html><html><head><meta charset="utf-8"><title>%s</title></head><body style="margin:0"><iframe src="%s" sandbox="%s" style="width:100%%;height:100vh;border:none"></iframe></body></html>`,
			html.EscapeString(page.Title), html.EscapeString(pcfg.URL), html.EscapeString(cmp.Or(pcfg.Sandbox, "allow-scripts allow-same-origin")))
		sr.recordPageVisit(r, id, tok, tracked, preview, http.StatusOK, len(ext), start, nil)
		writeHTMLResp(w, r, ext)
	case "proxy":
		if pcfg.TargetURL == "" {
			sr.pageConfigError(w, r, id, page, tok, tracked, start, "proxy", "目标地址为空")
			return true
		}
		rp, err := sr.proxyForURL(pcfg.TargetURL, cfg.entryURLParam())
		if err != nil {
			logutil.Warnf("sitehost: proxy page %s target %q rejected: %v", page.Path, pcfg.TargetURL, err)
			sr.pageConfigError(w, r, id, page, tok, tracked, start, "proxy", "目标地址不被允许")
			return true
		}
		rec := &statusRecorder{ResponseWriter: w}
		rp.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), proxyVictimTLSKey{}, shared.RequestIsTLS(r))))
		sr.recordPageVisit(r, id, tok, tracked, preview, cmp.Or(rec.code, http.StatusOK), rec.written, start, nil)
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

func (sr *Runner) renderTrackedPage(w http.ResponseWriter, r *http.Request, scenario store.Scenario, page store.ScenarioPage, tok store.TrackingToken, behaviors domaintracking.Behaviors, mountPrefix string, cfg *compiledSiteConfig) (string, bool) {
	raw := pageSessionTokenFromRequest(r, cfg)
	if cfg.entrySessionMode() == domainsite.EntryLinkSessionCookie && raw != "" {
		if c, err := r.Cookie(pageSessionCookieName); err != nil || c.Value == "" {
			setPageSessionCookie(w, r, raw)
		}
	}
	bgCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
	defer cancel()
	session, serr := sr.flowEngine.GetSession(bgCtx, raw)
	if serr != nil {
		switch {
		case errors.Is(serr, flowengine.ErrSessionInactive):
			if completion := strings.Trim(scenario.CompletionPath, "/"); completion != "" && completion != strings.Trim(page.Path, "/") {
				redirectWithToken(w, r, mountPrefix, "/"+completion, true, cfg)
				return "", true
			}
		case errors.Is(serr, store.ErrNotFound):
			if _, newSess, cerr := sr.flowEngine.CreateSessionWithToken(bgCtx, raw, scenario.ID, tok.CampaignID, tok.TargetID); cerr != nil {
				if existing, rerr := sr.flowEngine.GetSession(bgCtx, raw); rerr != nil {
					logutil.Errorf("flow: create session token=%s: %v (re-read: %v)", redactTokenForLog(raw), cerr, rerr)
					http.Error(w, "session unavailable", http.StatusInternalServerError)
					return "", true
				} else {
					session = existing
				}
			} else {
				if entryPage, eerr := sr.flowEngine.RuntimeFindEntryPage(bgCtx, scenario); eerr == nil {
					newSess.CurrentPageID = entryPage.ID
					_, _ = sr.store.UpdateFlowSession(bgCtx, newSess)
					sr.flowEngine.Cache.Set(newSess.PageTokenHash, &newSess)
					if page.ID != entryPage.ID {
						redirectWithToken(w, r, mountPrefix, "/"+strings.Trim(entryPage.Path, "/"), true, cfg)
						return "", true
					}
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
	renderOpts := cfg.renderOptions(mountPrefix)
	renderOpts.Meta = requestSubmitMeta(r)
	renderOpts.RedactPasswords = sr.campaignRedactsPasswords(bgCtx, tok.CampaignID)
	renderOpts.RedactPasswordsResolved = true
	renderOpts.PageToken = raw
	renderOpts.CookieSession = cfg.entrySessionMode() == domainsite.EntryLinkSessionCookie
	renderOpts.TokenParam = cfg.entryURLParam()
	rendered, rerr := sr.flowEngine.RenderPage(bgCtx, i18n.RequestLang(r), session, page, behaviors, renderOpts)
	if rerr != nil {
		var accessErr *flowengine.AccessDeniedError
		var redirectErr *flowengine.RedirectRequiredError
		if errors.As(rerr, &accessErr) {
			redirectWithToken(w, r, mountPrefix, accessErr.RedirectPath, true, cfg)
		} else if errors.As(rerr, &redirectErr) {
			redirectWithToken(w, r, mountPrefix, redirectErr.URL, true, cfg)
		} else {
			logutil.Errorf("flow: render page=%s token=%s: %v", page.Path, redactTokenForLog(raw), rerr)
			http.Error(w, "page unavailable", http.StatusInternalServerError)
		}
		return "", true
	}
	return rendered, false
}

func (sr *Runner) serveAnonymousPage(w http.ResponseWriter, r *http.Request, id, scenarioID string, page store.ScenarioPage, tok store.TrackingToken, tracked, preview bool, siteBehavRaw string, behaviors domaintracking.Behaviors, mountPrefix string, cfg *compiledSiteConfig, start time.Time) {
	renderOpts := cfg.renderOptions(mountPrefix)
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
		scenarioID, page.ID, siteBehavRaw, page.TrackBehaviors,
		renderOpts.FlowPrefix, renderOpts.EventPrefix, renderOpts.AssetsPrefix, renderOpts.MountPrefix,
	}, content)
	hdr := w.Header()
	hdr["Referrer-Policy"], hdr["Content-Type"] = noReferrerHeader, htmlContentTypeHeader
	if len(art.gzip) > 0 {
		hdr["Vary"] = varyAcceptEncHeader
	}
	if art.etag != "" {
		hdr["Etag"] = art.etagHeader
		if etagMatched(r, art.etag) {
			sr.recordPageVisit(r, id, tok, tracked, preview, http.StatusNotModified, 0, start, nil)
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	sr.recordPageVisit(r, id, tok, tracked, preview, http.StatusOK, len(art.body), start, nil)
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

func (sr *Runner) pageConfigError(w http.ResponseWriter, r *http.Request, siteID string, page store.ScenarioPage, tok store.TrackingToken, tracked bool, start time.Time, kind, reason string) {
	sr.recordPageVisit(r, siteID, tok, tracked, false, http.StatusBadGateway, 0, start, nil)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadGateway)
	fmt.Fprintf(w, `<!DOCTYPE html><html><head><meta charset="utf-8"><title>%s</title></head>`+
		`<body style="font-family:system-ui,sans-serif;padding:2rem"><h1 style="font-size:1.1rem">此页面暂时无法显示</h1>`+
		`<p style="color:#555">页面暂时不可用（%s: %s），请稍后重试。</p></body></html>`,
		html.EscapeString(page.Title), html.EscapeString(kind), html.EscapeString(reason))
}

func (sr *Runner) proxyForURL(rawURL, entryParam string) (*httputil.ReverseProxy, error) {
	key := strings.TrimSpace(rawURL)
	if u, err := url.Parse(key); err == nil {
		key = u.String()
	}
	key += "\x00" + entryParam
	sr.proxyMu.Lock()
	if rp, ok := sr.proxyCache[key]; ok {
		sr.proxyMu.Unlock()
		return rp, nil
	}
	sr.proxyMu.Unlock()
	target, err := safeweb.ValidateURL(rawURL)
	if err != nil {
		return nil, err
	}
	sr.proxyMu.Lock()
	defer sr.proxyMu.Unlock()
	if rp, ok := sr.proxyCache[target.String()+"\x00"+entryParam]; ok {
		return rp, nil
	}
	rp := &httputil.ReverseProxy{
		Transport: safeweb.NewProxyTransport(),
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
			if q := pr.Out.URL.Query(); q.Has("t") || q.Has("preview") || (entryParam != "" && q.Has(entryParam)) {
				q.Del("t")
				q.Del("preview")
				if entryParam != "" {
					q.Del(entryParam)
				}
				pr.Out.URL.RawQuery = q.Encode()
			}
			if ref := pr.Out.Header.Get("Referer"); ref != "" {
				if scrubbed := scrubRequestRefererRaw(ref); scrubbed != "" {
					pr.Out.Header.Set("Referer", scrubbed)
				} else {
					pr.Out.Header.Del("Referer")
				}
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
				if strings.HasPrefix(rewritten, "//") || strings.HasPrefix(rewritten, "/\\") || strings.Contains(rewritten, "\\") {
					rewritten = "/" + strings.TrimLeft(strings.ReplaceAll(rewritten, "\\", "/"), "/")
				}
				resp.Header.Set("Location", rewritten)
			}
		}
		if raw := resp.Header.Values("Set-Cookie"); len(raw) > 0 {
			for i, line := range raw {
				raw[i] = sanitizeSetCookie(line, victimTLS)
			}
			resp.Header["Set-Cookie"] = raw
		}
		return nil
	}
	if len(sr.proxyCache) >= proxyCacheCap {
		for k, old := range sr.proxyCache {
			if tr, ok := old.Transport.(*http.Transport); ok {
				tr.CloseIdleConnections()
			}
			delete(sr.proxyCache, k)
			break
		}
	}
	sr.proxyCache[target.String()] = rp
	return rp, nil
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

func (sr *Runner) pageTokenForRequest(r *http.Request, id string) (store.TrackingToken, bool) {
	var cfg *compiledSiteConfig
	if ent, ok := sr.cachedSiteMeta(r.Context(), id); ok {
		cfg = ent.compiledCfg
	}
	raw := pageSessionTokenFromRequest(r, cfg)
	if raw == "" {
		return store.TrackingToken{}, false
	}
	tok, _, ok := sr.lookupTokenDigest(r, nil, raw)
	if !ok || tok.TargetID == "" || !sr.tokenAllowedForSite(r, nil, tok, "page", id) {
		return store.TrackingToken{}, false
	}
	return tok, true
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
				if vals, err := url.ParseQuery(rawQuery); err == nil {
					return vals.Get(key)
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

func withRequestAccessToken(r *http.Request, target string, tracked bool, urlParam string) string {
	if strings.Contains(target, "\\") || strings.HasPrefix(target, "//") || strings.HasPrefix(target, "/\\") {
		return target
	}
	u, err := url.Parse(target)
	if err != nil || ((u.IsAbs() || u.Host != "") && (!strings.EqualFold(u.Host, r.Host) || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https"))) {
		return target
	}
	param := pick(tracked, "t", "preview")
	raw := r.URL.Query().Get(param)
	if tracked && raw == "" && urlParam != "" && urlParam != "t" {
		if v := r.URL.Query().Get(urlParam); v != "" {
			raw, param = v, urlParam
		}
	}
	if raw != "" {
		q := u.Query()
		q.Set(param, raw)
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func (sr *Runner) SetAssetsDir(dir string) {
	sr.mu.Lock()
	sr.assetsDir = strings.TrimSpace(dir)
	sr.mu.Unlock()
}

func (sr *Runner) siteAssetHandler(siteID, prefix string) http.HandlerFunc {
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
		errBody, logTag := "favicon unavailable", "load site favicon "+siteID
		if prefix != "" {
			name := strings.TrimPrefix(r.URL.Path, prefix)
			if name == "" || strings.Contains(name, "/") || !domainsite.ValidAssetName(name) {
				http.NotFound(w, r)
				return
			}
			errBody, logTag = "asset unavailable", "load site asset "+siteID+"/"+name
			asset, err = sr.store.GetSiteAssetByName(r.Context(), siteID, name)
		} else {
			asset, err = sr.store.SiteFaviconAsset(r.Context(), siteID)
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
		if prefix != "" {
			sr.maybeTrackAssetDownload(r, siteID, asset, time.Now())
		}
		sr.serveAssetFile(w, r, dir, asset)
	}
}

func (sr *Runner) maybeTrackAssetDownload(r *http.Request, siteID string, asset store.SiteAsset, started time.Time) {
	if r.Method != http.MethodGet {
		return
	}
	tok, tracked := sr.pageTokenForRequest(r, siteID)
	if !tracked {
		return
	}
	explicitDL := fastQueryParam(r.URL.RawQuery, "dl") == "1"
	ct, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(asset.ContentType)), ";")
	ct = strings.TrimSpace(ct)
	passive := strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "font/") || ct == "text/css" || ct == "text/javascript" || ct == "application/javascript"
	if !explicitDL && !(strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")), "document") && !passive) {
		return
	}
	bgCtx := context.WithoutCancel(r.Context())
	if ent, ok := sr.cachedSiteMeta(bgCtx, siteID); ok && ent.compiledCfg != nil &&
		ent.compiledCfg.fallback.afterCampaignEnd && sr.campaignEnded(bgCtx, tok.CampaignID) {
		return
	}
	if !sr.allowTokRaw(limLinkDedupe, tok.ID+"|file_downloaded|"+r.URL.Path) {
		return
	}
	label := truncateUTF8(cmp.Or(strings.TrimSpace(r.URL.Query().Get("lbl")), asset.Name), 128)
	fields := map[string]any{
		"href": r.URL.Path, "label": label, "file_name": asset.Name, "link_kind": "download",
		"size_bytes": asset.SizeBytes, "source": "server_asset", "goal": fastQueryParam(r.URL.RawQuery, "goal") == "1",
	}
	if ref := scrubRequestReferer(r); ref != "" {
		fields["from_path"] = ref
	}
	ip := shared.ClientIP(r)
	if !tok.IsCanary {
		if target, err := sr.store.GetTarget(bgCtx, tok.CampaignID, tok.TargetID); err == nil {
			sr.writeVisitLogRow(r, siteID, r.URL.Path, ip, target.Email, target.PersonID, true, http.StatusOK, int(asset.SizeBytes), started)
		}
	}
	ev := newCampaignEvent(r, tok, string(domaintracking.EventFileDownloaded), ip, detectSuspiciousActivity(r), campaignEventMetadataJSON(r, "{}", fields))
	if err := sr.recordCampaignEvent(bgCtx, ev); err != nil {
		logutil.Errorf("WriteCampaignEvent(file_downloaded) campaign=%s target=%s: %v", tok.CampaignID, tok.TargetID, err)
	}
}

func etagMatched(r *http.Request, etag string) bool {
	inm := r.Header.Get("If-None-Match")
	return etag != "" && inm != "" && (inm == "*" || strings.Contains(inm, etag))
}

func (sr *Runner) serveAssetFile(w http.ResponseWriter, r *http.Request, dir string, asset store.SiteAsset) {
	path, err := attachmentfile.StoragePath(dir, asset.StorageName)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	etag := ""
	if len(asset.SHA256) >= 16 {
		etag = `"` + asset.SHA256[:16] + `"`
	}
	hdr := w.Header()
	hdr["Content-Type"] = []string{asset.ContentType}
	hdr["Cache-Control"] = []string{"public, max-age=600"}
	hdr["X-Content-Type-Options"] = []string{"nosniff"}
	hdr["Content-Security-Policy"] = []string{"default-src 'none'; sandbox"}
	if etag != "" {
		hdr["Etag"] = []string{etag}
		if etagMatched(r, etag) {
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
			data, rerr := os.ReadFile(path)
			if rerr != nil {
				http.NotFound(w, r)
				return
			}
			blob, hit = sr.assetCache.put(key, data, asset.ContentType), true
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
