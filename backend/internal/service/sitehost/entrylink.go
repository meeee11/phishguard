package sitehost

import (
	"context"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"fishtool/internal/api/shared"
	domainsite "fishtool/internal/domain/site"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/redact"
	"fishtool/internal/store"
)

// siteCtx binds a Runner to a single site's ID, immutable site metadata, and pre-compiled
// configuration, avoiding repetitive plumbing and 30s DB metadata refreshes across handlers.
type siteCtx struct {
	sr             *Runner
	siteID         string
	cfg            *compiledSiteConfig
	scenarioID     string
	trackBehaviors string
	hasMeta        bool
}

func (sr *Runner) siteCtx(siteID string, cfg *compiledSiteConfig) siteCtx {
	return siteCtx{sr: sr, siteID: siteID, cfg: cfg}
}

func (sc siteCtx) primaryScenarioID(ctx context.Context) string {
	if sc.hasMeta {
		return sc.scenarioID
	}
	if ent, ok := sc.sr.cachedSiteMeta(ctx, sc.siteID); ok {
		return ent.scenarioID
	}
	return ""
}

func (sc siteCtx) siteTrackBehaviors(ctx context.Context) string {
	if sc.hasMeta {
		return sc.trackBehaviors
	}
	return sc.sr.cachedSiteTrackBehaviors(ctx, sc.siteID)
}

const (
	pageSessionCookieName   = "sid"
	pageSessionCookieMaxAge = 24 * 60 * 60
)

// entrySessionMode / entryURLParam are nil-safe because a default site config
// compiles to a nil *compiledSiteConfig.
func (c *compiledSiteConfig) entrySessionMode() string {
	if c != nil {
		return c.raw.EntryLink.EffectiveSessionMode()
	}
	return domainsite.EntryLinkSessionURL
}

func (c *compiledSiteConfig) isCookieSession() bool {
	return c.entrySessionMode() == domainsite.EntryLinkSessionCookie
}

func (c *compiledSiteConfig) entryURLParam() string {
	if c != nil {
		return c.raw.EntryLink.EffectiveURLParam()
	}
	return domainsite.EntryLinkDefaultParam
}

func (c *compiledSiteConfig) entryTokenQueryKeys() []string {
	if c != nil {
		return c.raw.EntryLink.TokenQueryKeys()
	}
	return []string{domainsite.EntryLinkDefaultParam}
}

var defaultStrictRefererOpts = buildRefererRedactOptions(nil, redact.Options{Strict: true})

func buildRefererRedactOptions(c *compiledSiteConfig, base redact.Options) redact.Options {
	out := base
	exact := append([]string(nil), base.ExactKeys...)
	exact = append(exact, "t", "preview")
	prefixes := append([]string(nil), base.PathTokenPrefixes...)
	if c != nil {
		exact = append(exact, c.raw.EntryLink.TokenQueryKeys()...)
		prefixes = append(prefixes, c.openSlash, c.clickSlash, c.qrSlash, c.flowSlash)
		prefixes = append(prefixes, c.raw.EntryLink.TokenPathPrefixes()...)
	} else {
		prefixes = append(prefixes, "/"+domainsite.DefaultPrefixOpen+"/", "/"+domainsite.DefaultPrefixClick+"/", "/"+domainsite.DefaultPrefixQR+"/", "/"+domainsite.DefaultPrefixFlow+"/")
	}
	out.ExactKeys = exact
	out.PathTokenPrefixes = prefixes
	return out
}

func (c *compiledSiteConfig) refererRedactOptions(base redact.Options) redact.Options {
	if base.Strict && base.ExactKey == "" && len(base.ExactKeys) == 0 && len(base.ExtraKeys) == 0 && len(base.PathTokenPrefixes) == 0 {
		if c != nil {
			return c.strictRefererOpts
		}
		return defaultStrictRefererOpts
	}
	return buildRefererRedactOptions(c, base)
}

func setPageSessionCookie(w http.ResponseWriter, r *http.Request, pageRaw string) {
	if w == nil || r == nil || pageRaw == "" {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     pageSessionCookieName,
		Value:    pageRaw,
		Path:     "/",
		MaxAge:   pageSessionCookieMaxAge,
		HttpOnly: true,
		Secure:   shared.RequestIsTLS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func cookieSessionToken(r *http.Request) string {
	if r == nil {
		return ""
	}
	c, err := r.Cookie(pageSessionCookieName)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(c.Value)
}

func normalizeHostPort(scheme, hostport string) (string, string) {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return "", ""
	}
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host, port = strings.Trim(hostport, "[]"), ""
	}
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	return strings.ToLower(host), port
}

func sameRequestOrigin(r *http.Request, rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	reqScheme := "http"
	if shared.RequestIsTLS(r) {
		reqScheme = "https"
	}
	if !strings.EqualFold(u.Scheme, reqScheme) {
		return false
	}
	uh, up := normalizeHostPort(u.Scheme, u.Host)
	rh, rp := normalizeHostPort(reqScheme, r.Host)
	return uh != "" && uh == rh && up == rp
}

// allowCookieSameOrigin enforces defense-in-depth same-origin checks on
// cookie-authenticated flow and telemetry endpoints (POST /flow/submit,
// GET /flow/trigger, POST /event, tracked asset downloads).
func allowCookieSameOrigin(r *http.Request) bool {
	if r == nil {
		return false
	}
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" {
		if sfs != "same-origin" && sfs != "none" {
			return false
		}
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		return sameRequestOrigin(r, origin)
	}
	if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
		return sameRequestOrigin(r, ref)
	}
	return true
}

// allowCookieTriggerSameOrigin protects state-changing GET /flow/trigger in
// Cookie mode: in addition to allowCookieSameOrigin, it fails closed when ALL
// same-origin indicators (Sec-Fetch-Site, Origin, Referer, X-Requested-With)
// are absent so cross-site top-level GET navigations with no-referrer cannot
// fire flow transitions.
func allowCookieTriggerSameOrigin(r *http.Request) bool {
	if !allowCookieSameOrigin(r) {
		return false
	}
	sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
	if sfs == "same-origin" {
		return true
	}
	if strings.TrimSpace(r.Header.Get("Origin")) != "" || strings.TrimSpace(r.Header.Get("Referer")) != "" {
		return true
	}
	return strings.TrimSpace(r.Header.Get("X-Requested-With")) != ""
}

func entrySessionURL(cleanTarget, param, pageRaw string) string {
	return cleanTarget + "?" + url.QueryEscape(param) + "=" + url.QueryEscape(pageRaw)
}

// pageSessionTokenCandidates returns the page-session token candidate strictly
// for the site's active session transport mode:
//   - Cookie mode: only the HttpOnly sid cookie (never URL query params).
//   - URL mode: only the configured ?<urlParam>= query param (never cookies or legacy fallbacks).
func pageSessionTokenCandidates(r *http.Request, cfg *compiledSiteConfig) []string {
	if r == nil || r.URL == nil {
		return nil
	}
	if cfg.isCookieSession() {
		if raw := cookieSessionToken(r); raw != "" {
			return []string{raw}
		}
		return nil
	}
	if p := cfg.entryURLParam(); p != "" {
		if raw := fastQueryParam(r.URL.RawQuery, p); raw != "" {
			return []string{raw}
		}
	}
	return nil
}

func stripRequestCookie(r *http.Request, name string) {
	if r == nil || name == "" || len(r.Header["Cookie"]) == 0 {
		return
	}
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	for _, c := range cookies {
		if c.Name != name {
			r.AddCookie(c)
		}
	}
}

func linkTokenCandidate(raw string) bool {
	if len(raw) < 16 || len(raw) > 64 {
		return false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		return false
	}
	return true
}

// entryLinkCandidates returns token-shaped path segments and query values.
// The list is deliberately capped; matching is done by hashing each candidate
// against campaign_tracking_tokens, so arbitrary user-authored URL templates
// need no server-side parser.
func entryLinkCandidates(r *http.Request) []string {
	const maxCandidates = 16
	if r == nil || r.URL == nil {
		return nil
	}
	out := make([]string, 0, 4)
	seen := make(map[string]struct{}, 4)
	add := func(raw string) {
		if len(out) >= maxCandidates || !linkTokenCandidate(raw) {
			return
		}
		if _, ok := seen[raw]; ok {
			return
		}
		seen[raw] = struct{}{}
		out = append(out, raw)
	}
	for _, seg := range strings.Split(r.URL.Path, "/") {
		add(seg)
	}
	if rq := r.URL.RawQuery; rq != "" {
		for part := range strings.SplitSeq(rq, "&") {
			_, val, ok := strings.Cut(part, "=")
			if !ok || val == "" {
				continue
			}
			if strings.IndexAny(val, "%+") >= 0 {
				if dec, err := url.QueryUnescape(val); err == nil {
					val = dec
				} else {
					continue
				}
			}
			add(val)
		}
	}
	return out
}

func matchSimulatedEntryLink(cfg *compiledSiteConfig, entryPath, reqPath, rawQuery string) (string, bool) {
	if cfg == nil || !cfg.raw.EntryLink.Enabled || len(cfg.raw.EntryLink.Formats) == 0 || entryPath == "" {
		return "", false
	}
	reqSegs := strings.Split(strings.Trim(reqPath, "/"), "/")
	if strings.Trim(reqPath, "/") == "" {
		reqSegs = nil
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.raw.EntryLink.Formats)) {
		tpl := cfg.raw.EntryLink.Formats[name]
		if tpl == "" {
			continue
		}
		expanded := domainsite.RenderEntryLinkFormat(tpl, entryPath, "{token}")
		tplPath, tplQuery, _ := strings.Cut(expanded, "?")
		tplSegs := strings.Split(strings.Trim(tplPath, "/"), "/")
		if strings.Trim(tplPath, "/") == "" {
			tplSegs = nil
		}
		if len(tplSegs) != len(reqSegs) {
			continue
		}
		pathOK := true
		for i, seg := range tplSegs {
			if seg == "{token}" {
				if reqSegs[i] == "" {
					pathOK = false
					break
				}
				continue
			}
			if reqSegs[i] != seg {
				pathOK = false
				break
			}
		}
		if !pathOK {
			continue
		}
		if strings.Contains(tplQuery, "{token}") {
			if rawQuery == "" {
				continue
			}
			queryOK := false
			for pair := range strings.SplitSeq(tplQuery, "&") {
				k, v, hasEq := strings.Cut(pair, "=")
				if hasEq && v == "{token}" && fastQueryParam(rawQuery, k) != "" {
					queryOK = true
					break
				}
			}
			if !queryOK {
				continue
			}
		}
		return name, true
	}
	return "", false
}

// tryEntryLink recognises a natural entry link (a click token carried in any
// path segment or query value) and exchanges it for a page session when
// entry_link is enabled on the site.
func (sc siteCtx) tryEntryLink(w http.ResponseWriter, r *http.Request, scenarioID, mountPrefix string, start time.Time) bool {
	sr := sc.sr
	if sr == nil || sr.flowEngine == nil || sc.cfg == nil || !sc.cfg.raw.EntryLink.Enabled || r == nil || r.URL == nil {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if fastQueryParam(r.URL.RawQuery, "preview") != "" {
		return false
	}
	ctx := r.Context()
	var (
		tok            store.TrackingToken
		digest         [32]byte
		found          bool
		uncachedMisses int
	)
	const maxUncachedMissesPerReq = 4
	for _, candidate := range entryLinkCandidates(r) {
		d := sha256Digest(candidate)
		if cachedTok, notFound, hit := sr.tokenCache.getDigest(d); hit {
			if notFound {
				continue
			}
			if cachedTok.TokenType == string(domaintracking.TokenPage) && sr.tokenAllowedForSite(r, ctx, cachedTok, "page", sc.siteID) {
				// Already carrying a valid page token (URL-mode in-site navigation); skip entry-link sniffing.
				return false
			}
			if cachedTok.TokenType == string(domaintracking.TokenClick) && sr.tokenAllowedForSite(r, ctx, cachedTok, string(domaintracking.TokenClick), sc.siteID) {
				tok, digest, found = cachedTok, d, true
				break
			}
			continue
		}
		if uncachedMisses >= maxUncachedMissesPerReq {
			break
		}
		t, d, ok := sr.lookupTokenDigest(r, ctx, candidate)
		if !ok {
			uncachedMisses++
			continue
		}
		if t.TokenType == string(domaintracking.TokenPage) && sr.tokenAllowedForSite(r, ctx, t, "page", sc.siteID) {
			return false
		}
		if t.TokenType != string(domaintracking.TokenClick) {
			continue
		}
		if !sr.tokenAllowedForSite(r, ctx, t, string(domaintracking.TokenClick), sc.siteID) {
			continue
		}
		tok, digest, found = t, d, true
		break
	}
	if !found {
		return false
	}
	scenario, err := sr.loadScenario(ctx, scenarioID)
	if err != nil {
		return false
	}
	entryPage, err := sr.flowEngine.RuntimeFindEntryPage(ctx, scenario)
	if err != nil {
		return false
	}
	if sc.cfg != nil && sc.cfg.fallback.afterCampaignEnd && sr.campaignEnded(context.WithoutCancel(ctx), tok.CampaignID) {
		sc.serveFallbackAndLog(w, r, start)
		return true
	}
	entryPath := "/" + strings.Trim(entryPage.Path, "/")
	cleanTarget := applyMountPrefix(mountPrefix, entryPath)
	w.Header()["Cache-Control"] = noStoreCacheHeader
	if r.Method == http.MethodHead {
		http.Redirect(w, r, cleanTarget, http.StatusFound)
		return true
	}
	suspicious := detectSuspiciousActivity(r)
	sc.recordFirstOrScannerEvent(r, tok, digest, string(domaintracking.EventLinkClicked), suspicious)
	isSuspect := suspicious.ScannerSuspected != 0 || suspicious.InvalidTokenSuspected != 0
	pageRaw, ok := sr.resolveRedirectPageToken(ctx, sc.siteID, scenarioID, tok, isSuspect)
	if !ok || pageRaw == "" {
		return false
	}
	if sc.cfg.isCookieSession() {
		setPageSessionCookie(w, r, pageRaw)
		http.Redirect(w, r, cleanTarget, http.StatusFound)
		return true
	}
	http.Redirect(w, r, entrySessionURL(cleanTarget, sc.cfg.entryURLParam(), pageRaw), http.StatusFound)
	return true
}
