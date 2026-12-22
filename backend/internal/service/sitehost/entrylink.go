package sitehost

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"fishtool/internal/api/shared"
	domainsite "fishtool/internal/domain/site"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/store"
)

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

func (c *compiledSiteConfig) entryURLParam() string {
	if c != nil {
		return c.raw.EntryLink.EffectiveURLParam()
	}
	return domainsite.EntryLinkDefaultParam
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

func entrySessionURL(cleanTarget, param, pageRaw string) string {
	return cleanTarget + "?" + url.QueryEscape(param) + "=" + url.QueryEscape(pageRaw)
}

// pageSessionTokenFromRequest resolves the page token from (in order) the
// legacy ?t= parameter, the configured URL-mode parameter and the session
// cookie. Callers still validate token type, status and site ownership.
func pageSessionTokenFromRequest(r *http.Request, cfg *compiledSiteConfig) string {
	if r == nil || r.URL == nil {
		return ""
	}
	if raw := fastQueryParam(r.URL.RawQuery, "t"); raw != "" {
		return raw
	}
	if p := cfg.entryURLParam(); p != "" && p != "t" {
		if raw := fastQueryParam(r.URL.RawQuery, p); raw != "" {
			return raw
		}
	}
	if c, err := r.Cookie(pageSessionCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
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
	for _, vals := range r.URL.Query() {
		for _, v := range vals {
			add(v)
		}
	}
	return out
}

// tryEntryLink recognises a natural entry link (a click token carried in any
// path segment or query value) and exchanges it for a page session.
//
// It intentionally runs regardless of whether entry_link is currently enabled
// or which format names are configured, so links already sent keep working
// after the layout is changed or switched off.
func (sr *Runner) tryEntryLink(w http.ResponseWriter, r *http.Request, siteID, scenarioID, mountPrefix string, cfg *compiledSiteConfig, start time.Time) bool {
	if sr == nil || sr.flowEngine == nil || r == nil || r.URL == nil {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if fastQueryParam(r.URL.RawQuery, "t") != "" || fastQueryParam(r.URL.RawQuery, "preview") != "" {
		return false
	}
	ctx := r.Context()
	var (
		tok    store.TrackingToken
		digest [32]byte
		found  bool
	)
	for _, candidate := range entryLinkCandidates(r) {
		t, d, ok := sr.lookupTokenDigest(r, ctx, candidate)
		if !ok || t.TokenType != string(domaintracking.TokenClick) {
			continue
		}
		if !sr.tokenAllowedForSite(r, ctx, t, string(domaintracking.TokenClick), siteID) {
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
	if cfg != nil && cfg.fallback.afterCampaignEnd && sr.campaignEnded(context.WithoutCancel(ctx), tok.CampaignID) {
		sr.serveFallbackAndLog(w, r, siteID, cfg, start)
		return true
	}
	entryPath := "/" + strings.Trim(entryPage.Path, "/")
	cleanTarget := applyMountPrefix(mountPrefix, entryPath)
	if r.Method == http.MethodHead {
		http.Redirect(w, r, cleanTarget, http.StatusFound)
		return true
	}
	suspicious := detectSuspiciousActivity(r)
	sr.recordFirstOrScannerEvent(r, tok, digest, string(domaintracking.EventLinkClicked), suspicious)
	pageRaw, ok := sr.resolveRedirectPageToken(ctx, siteID, tok, suspicious.ScannerSuspected != 0)
	if !ok || pageRaw == "" {
		return false
	}
	if cfg.entrySessionMode() == domainsite.EntryLinkSessionCookie {
		setPageSessionCookie(w, r, pageRaw)
		http.Redirect(w, r, cleanTarget, http.StatusFound)
		return true
	}
	http.Redirect(w, r, entrySessionURL(cleanTarget, cfg.entryURLParam(), pageRaw), http.StatusFound)
	return true
}
