package sitehost

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/textproto"
	"net/url"
	"phishguard/internal/api/shared"
	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	domainflow "phishguard/internal/domain/flow"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/logutil"
	"phishguard/internal/redact"
	"phishguard/internal/secret"
	"phishguard/internal/service/events"
	flowengine "phishguard/internal/service/flow"
	notification "phishguard/internal/service/notification"
	"phishguard/internal/store"
	"phishguard/internal/ttlcache"
	"phishguard/internal/util"
	"phishguard/pkg/contract"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	scannerPageTokenTTL   = 15 * time.Minute
	maxFormSubmitFields   = 64
	maxFormSubmitKeyRunes = 128
	flowWriteTimeout      = 5 * time.Second
	submittedNotifiedCap  = 100_000
	asyncWriteQueueCap    = 8192
	asyncWriteBatchMax    = 256
	asyncWriteTxTimeout   = 10 * time.Second
)

var (
	transparentGIF = []byte{
		0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00, 0x01, 0x00, 0x80, 0x00, 0x00, 0xFF, 0xFF, 0xFF,
		0x00, 0x00, 0x00, 0x21, 0xF9, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00, 0x2C, 0x00, 0x00, 0x00, 0x00,
		0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x02, 0x44, 0x01, 0x00, 0x3B,
	}
	eventHeaders          []struct{ wire, canon string }
	wireToCanonHeader     map[string]string
	gifContentTypeHeader  = []string{"image/gif"}
	noStoreCacheHeader    = []string{"no-store, max-age=0"}
	htmlContentTypeHeader = []string{"text/html; charset=utf-8"}
	noReferrerHeader      = []string{"no-referrer"}
	gzipEncodingHeader    = []string{"gzip"}
	varyAcceptEncHeader   = []string{"Accept-Encoding"}
	metaBufPool           = sync.Pool{New: func() any { return bytes.NewBuffer(make([]byte, 0, 512)) }}
)

func init() {
	names := strings.Fields("Accept Accept-Language Sec-CH-UA Sec-CH-UA-Mobile Sec-CH-UA-Platform Sec-Fetch-Site Sec-Fetch-Mode Sec-Fetch-Dest Sec-Fetch-User X-Forwarded-For X-Real-IP Forwarded CF-Connecting-IP True-Client-IP X-Forwarded-Host X-Forwarded-Proto Via Purpose Sec-Purpose X-Purpose DNT Save-Data")
	eventHeaders, wireToCanonHeader = make([]struct{ wire, canon string }, len(names)), make(map[string]string, len(names))
	for i, name := range names {
		canon := textproto.CanonicalMIMEHeaderKey(name)
		eventHeaders[i] = struct{ wire, canon string }{name, canon}
		wireToCanonHeader[name] = canon
	}
}

type tokenLookupResult struct {
	tok store.TrackingToken
	ok  bool
}

type targetInfoEntry struct {
	email, personID string
}

type assetMetaEntry struct {
	asset     store.SiteAsset
	notFound  bool
	expiresAt time.Time
}

func (sr *Runner) cachedTargetInfo(ctx context.Context, campaignID, targetID string) (string, string) {
	if sr == nil || sr.store == nil || campaignID == "" || targetID == "" {
		return "", ""
	}
	key := [2]string{campaignID, targetID}
	idx := ttlcache.FNV32a(campaignID) ^ ttlcache.FNV32a(targetID)
	if ent, ok := sr.targetInfo.Get(idx, key); ok {
		return ent.email, ent.personID
	}
	target, err := sr.store.GetTarget(ctx, campaignID, targetID)
	if err != nil {
		return "", ""
	}
	ent := targetInfoEntry{email: target.Email, personID: target.PersonID}
	sr.targetInfo.Mutate(idx, key, 64, 8, func(_ ttlcache.Entry[targetInfoEntry], _ bool, now time.Time) (ttlcache.Entry[targetInfoEntry], bool) {
		return ttlcache.Entry[targetInfoEntry]{Val: ent, ExpiresAt: now.Add(5 * time.Minute)}, true
	})
	return ent.email, ent.personID
}

func (sr *Runner) cachedSiteAssetMeta(ctx context.Context, siteID, name string) (store.SiteAsset, error) {
	key := [2]string{siteID, name}
	if ent, ok := sr.assetMeta.Get(key); ok && time.Now().Before(ent.expiresAt) {
		if ent.notFound {
			return store.SiteAsset{}, store.ErrNotFound
		}
		return ent.asset, nil
	}
	var (
		asset store.SiteAsset
		err   error
	)
	if name != "" {
		asset, err = sr.store.GetSiteAssetByName(ctx, siteID, name)
	} else {
		asset, err = sr.store.SiteFaviconAsset(ctx, siteID)
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			sr.assetMeta.SetBounded(key, assetMetaEntry{notFound: true, expiresAt: time.Now().Add(10 * time.Second)}, 1024)
		}
		return store.SiteAsset{}, err
	}
	sr.assetMeta.SetBounded(key, assetMetaEntry{asset: asset, expiresAt: time.Now().Add(30 * time.Second)}, 1024)
	return asset, nil
}

func (sr *Runner) lookupTokenDigest(r *http.Request, ctx context.Context, raw string) (store.TrackingToken, [32]byte, bool) {
	if raw == "" {
		return store.TrackingToken{}, [32]byte{}, false
	}
	active := func(t store.TrackingToken) bool {
		return t.Status == "active" && t.ExpiresAt.Valid() && t.ExpiresAt.Time.After(util.Now())
	}
	digest := sha256Digest(raw)
	if tok, notFound, ok := sr.tokenCache.getDigest(digest); ok {
		if notFound {
			return store.TrackingToken{}, digest, false
		}
		if active(tok) {
			return tok, digest, true
		}
		if sr.tokenCache != nil {
			sr.tokenCache.Delete(uint32(digest[0]), digest)
		}
		return store.TrackingToken{}, digest, false
	}
	if ctx == nil {
		ctx = context.Background()
		if r != nil {
			ctx = context.WithoutCancel(r.Context())
		}
	}
	res, _ := sr.sfToken.Do(digest, func() (tokenLookupResult, error) {
		if tok, notFound, ok := sr.tokenCache.getDigest(digest); ok {
			if notFound || !active(tok) {
				return tokenLookupResult{}, nil
			}
			return tokenLookupResult{tok: tok, ok: true}, nil
		}
		hashHex := hex.EncodeToString(digest[:])
		tok, err := sr.store.GetTrackingTokenByHash(ctx, hashHex)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				sr.tokenCache.setNotFoundDigest(digest)
			}
			return tokenLookupResult{}, nil
		}
		if !active(tok) {
			return tokenLookupResult{}, nil
		}
		sr.tokenCache.setDigest(digest, tok)
		return tokenLookupResult{tok: tok, ok: true}, nil
	})
	return res.tok, digest, res.ok
}

func (sr *Runner) campaignSiteInfo(ctx context.Context, campaignID string) (string, string, bool) {
	ent, ok := sr.campaignSiteEntryFor(ctx, campaignID)
	if !ok {
		return "", "", false
	}
	return ent.siteID, ent.status, true
}

func (sr *Runner) campaignRedactsPasswords(ctx context.Context, campaignID string) bool {
	ent, ok := sr.campaignSiteEntryFor(ctx, campaignID)
	return ok && ent.redactPasswords
}

func (sr *Runner) campaignSiteEntryFor(ctx context.Context, campaignID string) (campaignSiteEntry, bool) {
	if campaignID == "" {
		return campaignSiteEntry{}, false
	}
	if ent, ok := sr.campaignSites.Get(campaignID); ok && !time.Now().After(ent.expiresAt) {
		return ent, true
	}
	if sr.store == nil {
		return campaignSiteEntry{}, false
	}
	ent, err := sr.sfCampaignSite.Do(campaignID, func() (campaignSiteEntry, error) {
		if ent, ok := sr.campaignSites.Get(campaignID); ok && !time.Now().After(ent.expiresAt) {
			return ent, nil
		}
		c, err := sr.store.GetCampaign(ctx, campaignID)
		if err != nil {
			return campaignSiteEntry{}, err
		}
		now := time.Now()
		ent := campaignSiteEntry{siteID: c.SiteServiceID, status: c.Status, name: c.Name, redactPasswords: c.RedactPasswords != 0, expiresAt: now.Add(30 * time.Second)}
		sr.campaignSites.UpdateAlive(4096, func(v campaignSiteEntry) bool { return !now.After(v.expiresAt) }, func(m map[string]campaignSiteEntry) {
			m[campaignID] = ent
		})
		return ent, nil
	})
	return ent, err == nil
}

func (sr *Runner) campaignEnded(ctx context.Context, campaignID string) bool {
	_, st, ok := sr.campaignSiteInfo(ctx, campaignID)
	return ok && (st == string(domaincampaign.StatusCompleted) || st == string(domaincampaign.StatusCancelled))
}

func (sr *Runner) tokenAllowedForSite(r *http.Request, ctx context.Context, tok store.TrackingToken, tokenType, siteID string) bool {
	if tok.TokenType != tokenType || siteID == "" {
		return false
	}
	if ent, ok := sr.campaignSites.Get(tok.CampaignID); ok && !time.Now().After(ent.expiresAt) {
		return ent.siteID == siteID
	}
	if ctx == nil {
		ctx = context.WithoutCancel(r.Context())
	}
	sid, _, ok := sr.campaignSiteInfo(ctx, tok.CampaignID)
	return ok && sid == siteID
}

func (sr *Runner) lookupTokenWithDigest(r *http.Request, prefix, tokenType, siteID string) (store.TrackingToken, [32]byte, bool) {
	raw := strings.TrimPrefix(r.URL.Path, prefix)
	if raw == "" || raw == r.URL.Path || strings.Contains(raw, "/") {
		return store.TrackingToken{}, [32]byte{}, false
	}
	tok, digest, ok := sr.lookupTokenDigest(r, nil, raw)
	if !ok || !sr.tokenAllowedForSite(r, nil, tok, tokenType, siteID) {
		return store.TrackingToken{}, digest, false
	}
	return tok, digest, true
}

func (sc siteCtx) recordFirstOrScannerEvent(r *http.Request, tok store.TrackingToken, digest [32]byte, eventType string, suspicious DetectScanResult) {
	sr := sc.sr
	var shouldRecord bool
	var ctx context.Context
	if suspicious.ScannerSuspected != 0 || suspicious.InvalidTokenSuspected != 0 {
		shouldRecord = sr.allowTokRaw(limScanner, eventType+":"+tok.ID)
	} else if now := doctime.Now(); tok.FirstSeenAt.Valid() {
		if !tok.LastSeenAt.Valid() || now.Time.Sub(tok.LastSeenAt.Time) >= time.Minute {
			sr.ensureAsyncWriter().enqueue(asyncWriteItem{kind: asyncWriteMarkTokenSeen, tokenID: tok.ID})
			tok.LastSeenAt = now
			sr.tokenCache.setDigest(digest, tok)
		}
	} else {
		// Claim first-seen in memory and commit MarkTokenSeen + WriteCampaignEvent
		// atomically inside asyncWriter's batch tx so GET /o/ and GET /r/ never stall
		// HTTP responses behind MaxOpenConns(1) WAL commits.
		if !sr.tokenCache.claimFirstSeen(digest, tok, now) {
			return
		}
		ev := sc.newCampaignEvent(r, tok, eventType, shared.ClientIP(r), suspicious, campaignEventMetadataJSON(r, "{}", nil))
		if !sr.ensureAsyncWriter().enqueue(asyncWriteItem{
			kind:          asyncWriteMarkTokenSeenFirst,
			tokenID:       tok.ID,
			tokenDigest:   digest,
			hasDigest:     true,
			campaignEvent: ev,
		}) {
			if sr.tokenCache != nil {
				sr.tokenCache.Delete(uint32(digest[0]), digest)
			}
		}
		return
	}
	if !shouldRecord {
		return
	}
	if ctx == nil {
		ctx = context.WithoutCancel(r.Context())
	}
	ev := sc.newCampaignEvent(r, tok, eventType, shared.ClientIP(r), suspicious, campaignEventMetadataJSON(r, "{}", nil))
	if err := sr.recordCampaignEvent(ctx, ev); err != nil {
		logutil.Errorf("WriteCampaignEvent(%s) campaign=%s target=%s: %v", eventType, tok.CampaignID, tok.TargetID, err)
	}
}

func (sc siteCtx) handlePixel(w http.ResponseWriter, r *http.Request, prefix, eventType string) {
	sr := sc.sr
	if !servePageMethod(w, r) {
		return
	}
	if !sr.allowIP(limRedirectIP, shared.ClientIPKey(r)) {
		w.Header()["Content-Type"], w.Header()["Cache-Control"] = gifContentTypeHeader, noStoreCacheHeader
		_, _ = w.Write(transparentGIF)
		return
	}
	hdr := w.Header()
	hdr["Content-Type"], hdr["Cache-Control"] = gifContentTypeHeader, noStoreCacheHeader
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	if tok, digest, ok := sr.lookupTokenWithDigest(r, prefix, string(domaintracking.TokenOpen), sc.siteID); ok &&
		!(sc.cfg != nil && sc.cfg.fallback.afterCampaignEnd && sr.campaignEnded(context.WithoutCancel(r.Context()), tok.CampaignID)) {
		sc.recordFirstOrScannerEvent(r, tok, digest, eventType, detectSuspiciousActivity(r))
	}
	_, _ = w.Write(transparentGIF)
}

func (sc siteCtx) handleTrackedRedirect(w http.ResponseWriter, r *http.Request, prefix, tokenType, eventType string) {
	sr := sc.sr
	if !servePageMethod(w, r) {
		return
	}
	if !sr.allowIP(limRedirectIP, shared.ClientIPKey(r)) {
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	start := time.Now()
	tok, digest, ok := sr.lookupTokenWithDigest(r, prefix, tokenType, sc.siteID)
	if !ok || (sc.cfg != nil && sc.cfg.fallback.afterCampaignEnd && sr.campaignEnded(context.WithoutCancel(r.Context()), tok.CampaignID)) {
		if sc.cfg != nil {
			sc.serveFallbackAndLog(w, r, start)
		} else {
			http.NotFound(w, r)
		}
		return
	}
	w.Header()["Cache-Control"] = noStoreCacheHeader
	if r.Method == http.MethodHead {
		http.Redirect(w, r, sc.resolveRedirectBasePath(context.WithoutCancel(r.Context())), http.StatusFound)
		return
	}
	suspicious := detectSuspiciousActivity(r)
	sc.recordFirstOrScannerEvent(r, tok, digest, eventType, suspicious)
	redirectURL := "/"
	primaryScenarioID := sc.primaryScenarioID(r.Context())
	isSuspect := suspicious.ScannerSuspected != 0 || suspicious.InvalidTokenSuspected != 0
	if pageRaw, ok := sr.resolveRedirectPageToken(r.Context(), sc.siteID, primaryScenarioID, tok, isSuspect); ok {
		redirectURL = sc.resolveRedirectBasePathWithScenario(r.Context(), primaryScenarioID)
		if sc.cfg.isCookieSession() {
			setPageSessionCookie(w, r, pageRaw)
		} else {
			redirectURL = entrySessionURL(redirectURL, sc.cfg.entryURLParam(), pageRaw)
		}
	}
	http.Redirect(w, r, redirectURL, http.StatusFound)
}

func (sr *Runner) resolveRedirectPageToken(reqCtx context.Context, siteID, scenarioID string, parent store.TrackingToken, isScanner bool) (string, bool) {
	if scenarioID == "" && siteID != "" {
		if ent, ok := sr.cachedSiteMeta(reqCtx, siteID); ok {
			scenarioID = ent.scenarioID
		}
	}
	if !isScanner && sr.flowEngine != nil && scenarioID != "" {
		if sr.flowEngine.ScenarioReentryPolicy(reqCtx, scenarioID) == domainflow.ReentryAlwaysFresh {
			sr.redirectPageTokens.clearPage(parent.ID, scenarioID, false)
		}
	}
	idx, key := redirectKey(parent.ID, scenarioID, isScanner)
	if st, ok := sr.redirectPageTokens.m.Get(idx, key); ok {
		now := time.Now()
		if st.pageRaw != "" && now.Before(st.pageExp) {
			if isScanner || sr.flowEngine == nil {
				return st.pageRaw, true
			}
			if _, serr := sr.flowEngine.GetSession(reqCtx, st.pageRaw); !errors.Is(serr, flowengine.ErrSessionInactive) ||
				sr.flowEngine.SessionCompletedWithCompletionPath(context.WithoutCancel(reqCtx), st.pageRaw) {
				return st.pageRaw, true
			}
			sr.redirectPageTokens.clearPage(parent.ID, scenarioID, false)
		}
		if !now.After(st.mintExp) && st.mintCount >= redirectMaxMintsPerWindow && st.lastPageRaw != "" {
			return st.lastPageRaw, true
		}
	}
	pageRaw, err := secret.Token(128)
	if err != nil {
		logutil.Errorf("mint page token parent=%s: %v", parent.ID, err)
		return "", false
	}
	cacheTTL := redirectPageTokenCacheTTL
	if isScanner {
		cacheTTL = min(cacheTTL, scannerPageTokenTTL)
	}
	pageDigest := sha256Digest(pageRaw)
	newTok := store.TrackingToken{
		CampaignID: parent.CampaignID, TargetID: parent.TargetID,
		TokenHash: hex.EncodeToString(pageDigest[:]), TokenType: string(domaintracking.TokenPage), ParentTokenID: parent.ID,
	}
	if isScanner {
		newTok.ExpiresAt = doctime.New(util.Now().Add(scannerPageTokenTTL))
	}
	pageTok, err := sr.store.CreateTrackingToken(context.WithoutCancel(reqCtx), newTok)
	if err != nil || pageTok.ID == "" {
		if err != nil {
			logutil.Errorf("CreateTrackingToken(page) parent=%s: %v", parent.ID, err)
		}
		return "", false
	}
	sr.tokenCache.setDigest(pageDigest, pageTok)
	sr.redirectPageTokens.recordPageAndMint(parent.ID, scenarioID, isScanner, parent.CampaignID, parent.TargetID, pageRaw, cacheTTL)
	return pageRaw, true
}

func (sc siteCtx) resolveRedirectBasePath(ctx context.Context) string {
	return sc.resolveRedirectBasePathWithScenario(ctx, sc.primaryScenarioID(ctx))
}

func (sc siteCtx) resolveRedirectBasePathWithScenario(ctx context.Context, scenarioID string) string {
	if sc.sr.flowEngine != nil && scenarioID != "" {
		if scVal, err := sc.sr.flowEngine.RuntimeScenario(ctx, scenarioID); err == nil {
			if ep, err := sc.sr.flowEngine.RuntimeFindEntryPage(ctx, scVal); err == nil {
				return "/" + strings.TrimPrefix(ep.Path, "/")
			}
		}
	}
	return "/"
}

func (sr *Runner) updateSiteMeta(siteID string, fn func(siteMetaEntry, time.Time) siteMetaEntry) {
	now := time.Now()
	sr.siteMeta.UpdateAlive(0, func(v siteMetaEntry) bool { return now.Before(v.expires) }, func(m map[string]siteMetaEntry) {
		m[siteID] = fn(m[siteID], now)
	})
}

func (sr *Runner) seedSiteMeta(ss store.SiteService) {
	if sr != nil && ss.ID != "" {
		sr.updateSiteMeta(ss.ID, func(_ siteMetaEntry, now time.Time) siteMetaEntry {
			return siteMetaEntry{ss.ScenarioID, true, now.Add(30 * time.Second)}
		})
	}
}

func (sr *Runner) cachedSiteMeta(ctx context.Context, siteID string) (siteMetaEntry, bool) {
	if ent, ok := sr.siteMeta.Get(siteID); ok && ent.hasMeta && time.Now().Before(ent.expires) {
		return ent, true
	}
	if sr.store == nil {
		return siteMetaEntry{}, false
	}
	ent, err := sr.sfSiteMeta.Do(siteID, func() (siteMetaEntry, error) {
		if ent, ok := sr.siteMeta.Get(siteID); ok && ent.hasMeta && time.Now().Before(ent.expires) {
			return ent, nil
		}
		ss, err := sr.store.GetSiteService(ctx, siteID)
		if err != nil {
			return siteMetaEntry{}, err
		}
		ent := siteMetaEntry{ss.ScenarioID, true, time.Now().Add(30 * time.Second)}
		sr.updateSiteMeta(siteID, func(_ siteMetaEntry, _ time.Time) siteMetaEntry { return ent })
		return ent, nil
	})
	return ent, err == nil
}

func (sc siteCtx) handleEvent(w http.ResponseWriter, r *http.Request, prefix string) {
	sr := sc.sr
	eventExact := strings.TrimSuffix(prefix, "/")
	isCookiePath := r.URL.Path == eventExact || r.URL.Path == prefix
	cookieMode := sc.cfg.isCookieSession()
	if cookieMode != isCookiePath {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	defer w.WriteHeader(http.StatusNoContent)
	if !sr.allowIP(limEventIP, shared.ClientIPKey(r)) {
		return
	}
	var (
		tok    store.TrackingToken
		digest [32]byte
		ok     bool
	)
	if cookieMode {
		if !allowCookieSameOrigin(r) {
			return
		}
		if raw := cookieSessionToken(r); raw != "" {
			tok, digest, ok = sr.lookupTokenDigest(r, nil, raw)
			if ok && !sr.tokenAllowedForSite(r, nil, tok, "page", sc.siteID) {
				ok = false
			}
		}
	} else {
		tok, digest, ok = sr.lookupTokenWithDigest(r, prefix, "page", sc.siteID)
	}
	if !ok || (sc.cfg != nil && sc.cfg.fallback.afterCampaignEnd && sr.campaignEnded(context.WithoutCancel(r.Context()), tok.CampaignID)) {
		return
	}
	var req struct {
		EventType    string `json:"event_type"`
		PageID       string `json:"page_id"`
		VisibleState string `json:"visible_state"`
		DurationMs   int    `json:"duration_ms"`
		MetadataJSON string `json:"metadata_json"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		logutil.Warnf("decode campaign event token=%s: %v", tok.ID, err)
		return
	}
	req.EventType = cmp.Or(req.EventType, "page_heartbeat")
	switch domaintracking.EventType(req.EventType) {
	case domaintracking.EventPageHeartbeat, domaintracking.EventInputFocused, domaintracking.EventInputBlurred,
		domaintracking.EventPageLeft, domaintracking.EventInputTyped, domaintracking.EventButtonClicked,
		domaintracking.EventPageLinkClicked, domaintracking.EventFileDownloaded:
	default:
		logutil.Warnf("drop invalid campaign event type=%q campaign=%s target=%s", req.EventType, tok.CampaignID, tok.TargetID)
		return
	}
	if req.VisibleState != "visible" && req.VisibleState != "hidden" {
		req.VisibleState = ""
	}
	if req.EventType == "page_heartbeat" && !sr.allowTokDigest(limHeartbeat, digest) {
		return
	}
	// Fold high-frequency page_heartbeat / page_left directly onto campaign_targets.dwell_ms
	// without polluting campaign_events, copying 22 HTTP headers, or triggering SSE storms.
	if req.EventType == string(domaintracking.EventPageHeartbeat) || req.EventType == string(domaintracking.EventPageLeft) {
		if tok.TargetID != "" {
			dwellMs := int64(max(req.DurationMs, 0))
			var fields []string
			if trimmed := strings.TrimSpace(req.MetadataJSON); trimmed != "" && trimmed != "{}" {
				var dm struct {
					ActiveMs      int64    `json:"active_ms"`
					FieldsTouched []string `json:"fields_touched"`
				}
				if json.Unmarshal([]byte(trimmed), &dm) == nil {
					if dm.ActiveMs > dwellMs {
						dwellMs = dm.ActiveMs
					}
					if len(dm.FieldsTouched) > 0 {
						fields = dm.FieldsTouched
						if len(fields) > 32 {
							fields = fields[:32]
						}
					}
				}
			}
			sr.ensureAsyncWriter().enqueue(asyncWriteItem{
				kind:          asyncWriteTargetDwell,
				dwellTargetID: tok.TargetID,
				dwellMs:       dwellMs,
				dwellFields:   fields,
				dwellAt:       doctime.Now(),
			})
		}
		return
	}
	rawMeta := req.MetadataJSON
	attachHeaders := req.EventType == string(domaintracking.EventFileDownloaded)
	if req.EventType == string(domaintracking.EventPageLinkClicked) || req.EventType == string(domaintracking.EventFileDownloaded) {
		var dedupHref string
		rawMeta, dedupHref = sanitizeLinkEventMetadata(rawMeta, sc.cfg.entryTokenQueryKeys()...)
		if req.EventType == string(domaintracking.EventFileDownloaded) {
			assetsSlash := "/assets/"
			if sc.cfg != nil && sc.cfg.assetsSlash != "" {
				assetsSlash = sc.cfg.assetsSlash
			}
			if u, err := url.Parse(dedupHref); err == nil && strings.HasPrefix(u.Path, assetsSlash) {
				dedupHref = u.Path
			}
		}
		if !sr.allowTokRaw(limLinkDedupe, tok.ID+"|"+req.EventType+"|"+dedupHref) {
			return
		}
	} else if req.EventType == string(domaintracking.EventInputTyped) || req.EventType == string(domaintracking.EventInputBlurred) {
		bgCtx := context.WithoutCancel(r.Context())
		pages := sr.resolveInputEventPages(bgCtx, tok.TokenHash, strings.TrimSpace(req.PageID))
		if sr.shouldRedactInputEventPages(bgCtx, tok.CampaignID, pages) {
			seenPW := map[string]struct{}{}
			var pwNames []string
			for _, page := range pages {
				for _, nm := range flowengine.CachedHTMLPasswordInputNames(page) {
					if _, dup := seenPW[nm]; !dup {
						seenPW[nm] = struct{}{}
						pwNames = append(pwNames, nm)
					}
				}
			}
			rawMeta = redactInputEventMetadata(rawMeta, pwNames)
		}
	}
	metaJSON := compactBehaviorMetadataJSON(rawMeta)
	if attachHeaders {
		metaJSON = campaignEventMetadataJSON(r, rawMeta, nil)
	}
	ev := sc.newCampaignEvent(r, tok, req.EventType, shared.ClientIP(r), detectSuspiciousActivity(r), metaJSON)
	ev.PageID, ev.DurationMs = strings.TrimSpace(req.PageID), max(req.DurationMs, 0)
	if err := sr.recordCampaignEvent(context.WithoutCancel(r.Context()), ev); err != nil {
		logutil.Errorf("WriteCampaignEvent(%s) campaign=%s target=%s: %v", req.EventType, tok.CampaignID, tok.TargetID, err)
	}
}

func compactBehaviorMetadataJSON(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return "{}"
	}
	if json.Valid([]byte(trimmed)) {
		return trimmed
	}
	return "{}"
}

func (sr *Runner) resolveInputEventPages(ctx context.Context, tokenHash, reqPageID string) []store.ScenarioPage {
	var scenarioID, curPageID string
	if sr.flowEngine != nil && tokenHash != "" {
		if sess, err := sr.flowEngine.CachedSessionByHash(ctx, tokenHash); err == nil {
			scenarioID = sess.ScenarioID
			curPageID = sess.CurrentPageID
		}
	}
	load := func(pid string) (store.ScenarioPage, bool) {
		if pid == "" {
			return store.ScenarioPage{}, false
		}
		if sr.flowEngine != nil && scenarioID != "" {
			if page, err := sr.flowEngine.RuntimePageByID(ctx, scenarioID, pid); err == nil {
				return page, true
			}
		}
		if sr.store != nil {
			if page, err := sr.store.GetScenarioPage(ctx, pid); err == nil {
				if scenarioID == "" || page.ScenarioID == scenarioID {
					return page, true
				}
			}
		}
		return store.ScenarioPage{}, false
	}
	pages := make([]store.ScenarioPage, 0, 2)
	if p, ok := load(curPageID); ok {
		pages = append(pages, p)
	}
	if reqPageID != "" && reqPageID != curPageID {
		if p, ok := load(reqPageID); ok {
			pages = append(pages, p)
		}
	}
	return pages
}

func (sr *Runner) shouldRedactInputEventPages(ctx context.Context, campaignID string, pages []store.ScenarioPage) bool {
	if sr.campaignRedactsPasswords(ctx, campaignID) {
		return true
	}
	for _, page := range pages {
		if domainflow.ParsePageConfig(page.ConfigJSON).RedactPasswords {
			return true
		}
	}
	return false
}

func redactInputEventMetadata(raw string, htmlPasswordFields []string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return raw
	}
	var obj map[string]any
	if json.Unmarshal([]byte(trimmed), &obj) != nil || obj == nil {
		return raw
	}
	fieldName, _ := obj["field"].(string)
	inputType, _ := obj["type"].(string)
	rawVal, hasVal := obj["value"]
	if !hasVal || rawVal == nil {
		return raw
	}
	valStr := ""
	switch sv := rawVal.(type) {
	case string:
		valStr = sv
	default:
		if b, err := json.Marshal(sv); err == nil {
			valStr = string(b)
		}
	}
	if valStr == "" {
		return raw
	}
	isHTMLPw := false
	lowerField := strings.ToLower(strings.TrimSpace(fieldName))
	for _, hf := range htmlPasswordFields {
		if strings.EqualFold(strings.TrimSpace(hf), lowerField) {
			isHTMLPw = true
			break
		}
	}
	if isHTMLPw || strings.EqualFold(strings.TrimSpace(inputType), "password") || redact.IsPasswordField(fieldName) {
		obj["value"] = redact.Placeholder(valStr)
		if b, err := json.Marshal(obj); err == nil {
			return string(b)
		}
	}
	return raw
}

func stripHrefTokenParams(rawHref string, extraParams ...string) string {
	if rawHref == "" || !strings.Contains(rawHref, "?") {
		return rawHref
	}
	u, err := url.Parse(rawHref)
	if err != nil || u.RawQuery == "" {
		return rawHref
	}
	q := u.Query()
	changed := false
	keys := make([]string, 0, 2+len(extraParams))
	keys = append(keys, "t", "preview")
	keys = append(keys, extraParams...)
	for _, k := range keys {
		if k != "" && q.Has(k) {
			q.Del(k)
			changed = true
		}
	}
	if !changed {
		return rawHref
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func sanitizeLinkEventMetadata(raw string, extraTokenParam ...string) (string, string) {
	trimmed := strings.TrimSpace(raw)
	var obj map[string]any
	if trimmed == "" || trimmed == "{}" || json.Unmarshal([]byte(trimmed), &obj) != nil || obj == nil {
		return "{}", ""
	}
	var href string
	for _, spec := range [...]struct {
		k string
		n int
	}{{"href", 1024}, {"label", 128}, {"text", 128}, {"link_kind", 32}, {"from_path", 256}, {"target_attr", 32}} {
		if v, ok := obj[spec.k].(string); ok {
			v = strings.TrimSpace(v)
			if spec.k == "href" {
				v = stripHrefTokenParams(v, extraTokenParam...)
			}
			if len(v) > spec.n {
				for v = v[:spec.n]; len(v) > 0 && !utf8.ValidString(v); v = v[:len(v)-1] {
				}
			}
			obj[spec.k] = v
			if spec.k == "href" {
				href = v
			}
		}
	}
	if b, err := json.Marshal(obj); err == nil {
		return string(b), href
	}
	return "{}", href
}

func campaignEventMetadataJSON(r *http.Request, raw string, fields map[string]any) string {
	trimmed, hasHdr := strings.TrimSpace(raw), r != nil && len(r.Header) > 0
	eachHdr := func(fn func(string, string)) {
		if !hasHdr {
			return
		}
		for _, h := range eventHeaders {
			if vals := r.Header[h.canon]; len(vals) > 0 {
				if v := strings.TrimSpace(vals[0]); v != "" {
					fn(h.wire, v)
				}
			}
		}
	}
	allStr := trimmed == "" || trimmed == "{}"
	for _, v := range fields {
		if _, ok := v.(string); !ok {
			allStr = false
			break
		}
	}
	if allStr {
		buf := metaBufPool.Get().(*bytes.Buffer)
		buf.Reset()
		defer metaBufPool.Put(buf)
		buf.WriteByte('{')
		first := true
		writePair := func(k, v string) {
			if !first {
				buf.WriteByte(',')
			}
			first = false
			writeJSONQuoted(buf, k)
			buf.WriteByte(':')
			writeJSONQuoted(buf, v)
		}
		for k, v := range fields {
			if canon, ok := wireToCanonHeader[k]; hasHdr && ok && len(r.Header[canon]) > 0 && strings.TrimSpace(r.Header[canon][0]) != "" {
				continue
			}
			writePair(k, v.(string))
		}
		eachHdr(writePair)
		buf.WriteByte('}')
		return buf.String()
	}
	var payload any = map[string]any{}
	if trimmed != "" && trimmed != "{}" && json.Unmarshal([]byte(trimmed), &payload) != nil {
		payload = map[string]any{}
	}
	obj, ok := payload.(map[string]any)
	if !ok {
		obj = map[string]any{"data": payload}
	}
	maps.Copy(obj, fields)
	eachHdr(func(k, v string) { obj[k] = v })
	if b, err := json.Marshal(obj); err == nil {
		return string(b)
	}
	return "{}"
}

func writeJSONQuoted(buf *bytes.Buffer, s string) {
	for i := 0; i < len(s); i++ {
		if b := s[i]; b < 0x20 || b >= utf8.RuneSelf || b == '<' || b == '>' || b == '&' {
			b, _ := json.Marshal(s)
			buf.Write(b)
			return
		}
	}
	buf.WriteByte('"')
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' || s[i] == '"' {
			buf.WriteString(s[start:i])
			buf.WriteByte('\\')
			buf.WriteByte(s[i])
			start = i + 1
		}
	}
	buf.WriteString(s[start:])
	buf.WriteByte('"')
}

// ── Flow submit & trigger HTTP handlers ─────────────────────────────────────

func scrubRequestRefererRawWithOpts(raw string, opts redact.Options) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	return truncateUTF8(redact.ScrubReferer(raw, opts, nil), 1024)
}

func (sc siteCtx) referer(r *http.Request) string {
	if r == nil {
		return ""
	}
	return scrubRequestRefererRawWithOpts(r.Referer(), sc.cfg.refererRedactOptions(redact.Options{Strict: true}))
}

func (sc siteCtx) submitMeta(r *http.Request) flowengine.SubmitMeta {
	return flowengine.SubmitMeta{
		IP: shared.ClientIP(r), UserAgent: r.UserAgent(),
		Referer: sc.referer(r), AcceptLanguage: r.Header.Get("Accept-Language"),
	}
}

func (sc siteCtx) prepareFlowRequest(w http.ResponseWriter, r *http.Request, rawToken string, allowedScenarios []string) (context.Context, context.CancelFunc, *store.FlowSession, store.TrackingToken, bool) {
	sr := sc.sr
	fail := func(msg string, code int) (context.Context, context.CancelFunc, *store.FlowSession, store.TrackingToken, bool) {
		http.Error(w, msg, code)
		return nil, nil, nil, store.TrackingToken{}, false
	}
	if sr.flowEngine == nil {
		return fail("engine not configured", http.StatusServiceUnavailable)
	}
	if !sr.allowIP(limFlowIP, shared.ClientIPKey(r)) {
		return fail("too many requests", http.StatusTooManyRequests)
	}
	if strings.TrimSpace(rawToken) == "" {
		return fail("session not found", http.StatusNotFound)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), flowWriteTimeout)
	tok, digest, ok := sr.lookupTokenDigest(nil, ctx, rawToken)
	if !ok || tok.TargetID == "" || !sr.tokenAllowedForSite(nil, ctx, tok, "page", sc.siteID) ||
		(sc.cfg != nil && sc.cfg.fallback.afterCampaignEnd && sr.campaignEnded(ctx, tok.CampaignID)) {
		cancel()
		return fail("session not found", http.StatusNotFound)
	}
	tokHash := cmp.Or(tok.TokenHash, hex.EncodeToString(digest[:]))
	session, err := sr.flowEngine.GetSessionByHash(ctx, tokHash)
	if err != nil || (len(allowedScenarios) > 0 && !slices.Contains(allowedScenarios, session.ScenarioID)) {
		cancel()
		return fail("session not found", http.StatusNotFound)
	}
	if !sr.allowTokDigest(limFlowTok, digest) {
		cancel()
		return fail("too many requests", http.StatusTooManyRequests)
	}
	return ctx, cancel, session, tok, true
}

func (sr *Runner) dropAndAlert(ctx context.Context, w http.ResponseWriter, r *http.Request, session *store.FlowSession, kind, ch, detail string, alert msg.Key) {
	sr.recordFlowDrop(ctx, session, kind, ch, detail)
	writeFlowAlert(w, r, alert)
}

func (sc siteCtx) flowHandlerSubmit(w http.ResponseWriter, r *http.Request, token string, allowedScenarios []string, primaryScenarioID string) {
	sr := sc.sr
	flowCtx, cancel, session, tok, ok := sc.prepareFlowRequest(w, r, token, allowedScenarios)
	if !ok {
		return
	}
	defer cancel()
	var req struct {
		PageID         string            `json:"page_id"`
		FormID         string            `json:"form_id"`
		Fields         map[string]string `json:"fields"`
		PasswordFields []string          `json:"password_fields"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.PageID) == "" {
		http.Error(w, "page_id is required", http.StatusBadRequest)
		return
	}
	if len(req.Fields) > maxFormSubmitFields {
		sr.recordFlowDrop(flowCtx, session, store.DropTriggerRejected, "form", fmt.Sprintf("单次提交字段数超限（%d > %d），已拒绝", len(req.Fields), maxFormSubmitFields))
		http.Error(w, "too many form fields", http.StatusBadRequest)
		return
	}
	for k := range req.Fields {
		if domainflow.IsReservedSubmitFieldKey(k) {
			delete(req.Fields, k)
			continue
		}
		if utf8.RuneCountInString(k) > maxFormSubmitKeyRunes {
			sr.recordFlowDrop(flowCtx, session, store.DropTriggerRejected, "form", "表单字段名长度超限，已拒绝")
			http.Error(w, "form field name too long", http.StatusBadRequest)
			return
		}
	}
	if sr.ingress != nil {
		if dec := sr.ingress.CheckFormSubmit(cmp.Or(sr.drops.TargetEmail(flowCtx, session.CampaignID, session.TargetID), session.TargetID), shared.ClientIPKey(r)); !dec.Allowed {
			if dec.Tripped {
				sr.recordFlowDrop(flowCtx, session, store.DropDuplicateSubmit, "form", fmt.Sprintf("触发表单提交访问防护（%s，命中 %d 次），已临时静默拦截", dec.Rule, dec.Hits))
				sr.NotifyFormAbuse(flowCtx, session.CampaignID, session.TargetID, dec.Rule, dec.Key, dec.Hits)
			}
			writeFlowAlert(w, r, contract.FlowAlertSubmitted)
			return
		}
	}
	if req.PageID != session.CurrentPageID {
		sr.dropAndAlert(flowCtx, w, r, session, store.DropStalePage, "form", "提交来自已过期的页面（会话当前页 "+session.CurrentPageID+"）", contract.FlowAlertPageExpired)
		return
	}
	page, err := sr.flowEngine.RuntimePageByID(flowCtx, session.ScenarioID, req.PageID)
	if err != nil || page.ScenarioID != session.ScenarioID {
		sr.dropAndAlert(flowCtx, w, r, session, store.DropStalePage, "form", "提交的页面不属于本会话的场景", contract.FlowAlertPageExpired)
		return
	}
	susp := detectSuspiciousActivity(r)
	meta := sc.submitMeta(r)
	meta.TokenID = tok.ID
	meta.RedactPasswords = sr.campaignRedactsPasswords(flowCtx, tok.CampaignID)
	meta.RedactPasswordsResolved = true
	meta.MountPrefix = sc.cfg.mountPrefixForScenario(session.ScenarioID, primaryScenarioID, r.Referer())
	meta.FormID = strings.TrimSpace(req.FormID)
	meta.PasswordFields = req.PasswordFields
	meta.ScannerSuspected = susp.ScannerSuspected
	meta.InvalidTokenSuspected = susp.InvalidTokenSuspected
	result, err := sr.flowEngine.ProcessSubmit(flowCtx, session, page, req.Fields, meta)
	if err != nil {
		logutil.Errorf("flow: submit page=%s: %v", page.ID, err)
		http.Error(w, "submit failed", http.StatusInternalServerError)
		return
	}
	writeFlowResult(w, r, result)
}

func (sc siteCtx) flowHandlerTrigger(w http.ResponseWriter, r *http.Request, token string, allowedScenarios []string, primaryScenarioID string) {
	sr := sc.sr
	flowCtx, cancel, session, tok, ok := sc.prepareFlowRequest(w, r, token, allowedScenarios)
	if !ok {
		return
	}
	defer cancel()
	q := r.URL.Query()
	triggerType := cmp.Or(strings.TrimSpace(q.Get("type")), string(domainflow.TriggerButtonClick))
	if !flowengine.ValidRuntimeTrigger(triggerType) {
		sr.dropAndAlert(flowCtx, w, r, session, store.DropTriggerRejected, "flow", "不接受由客户端声明的触发类型："+triggerType, contract.FlowAlertInvalidAction)
		return
	}
	page, err := sr.flowEngine.RuntimePageByID(flowCtx, session.ScenarioID, session.CurrentPageID)
	if err != nil || page.ScenarioID != session.ScenarioID {
		http.Error(w, "page not found", http.StatusInternalServerError)
		return
	}
	data := map[string]string{}
	for _, k := range [...]string{"path", "action"} {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			data[k] = v
		}
	}
	if triggerType == string(domainflow.TriggerButtonClick) {
		if allowed, declared, aerr := sr.flowEngine.ButtonClickAllowedFor(flowCtx, session.ScenarioID, page.ID, data["action"], data["path"]); aerr != nil {
			logutil.Errorf("flow: button policy page=%s: %v", page.ID, aerr)
			http.Error(w, "trigger failed", http.StatusInternalServerError)
			return
		} else if !allowed || !declared {
			sr.dropAndAlert(flowCtx, w, r, session, store.DropTriggerRejected, "flow", "页面未声明该按钮动作或路径："+data["action"]+data["path"], contract.FlowAlertInvalidAction)
			return
		}
	}
	susp := detectSuspiciousActivity(r)
	meta := sc.submitMeta(r)
	meta.TokenID = tok.ID
	meta.ButtonAction = data["action"]
	meta.MountPrefix = sc.cfg.mountPrefixForScenario(session.ScenarioID, primaryScenarioID, r.Referer())
	meta.ScannerSuspected = susp.ScannerSuspected
	meta.InvalidTokenSuspected = susp.InvalidTokenSuspected
	result, err := sr.flowEngine.ProcessTrigger(flowCtx, session, page, triggerType, data, meta)
	if err != nil {
		logutil.Errorf("flow: trigger type=%s page=%s: %v", triggerType, page.ID, err)
		http.Error(w, "trigger failed", http.StatusInternalServerError)
		return
	}
	writeFlowResult(w, r, result)
}

func (sr *Runner) recordFlowDrop(ctx context.Context, session *store.FlowSession, kind, channel, detail string) {
	if sr.drops != nil && session != nil {
		sr.drops.Record(ctx, store.DropEvent{Kind: kind, CampaignID: session.CampaignID, TargetID: session.TargetID, Channel: channel, Detail: detail})
	}
}

func writeFlowResult(w http.ResponseWriter, r *http.Request, result *flowengine.TransitionResult) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header()["Cache-Control"] = noStoreCacheHeader
	_ = json.NewEncoder(w).Encode(result.Render(i18n.RequestLang(r)))
}

func writeFlowAlert(w http.ResponseWriter, r *http.Request, message msg.Key) {
	writeFlowResult(w, r, &flowengine.TransitionResult{Action: string(domainflow.ActionFeedback), FeedbackMode: string(domainflow.FeedbackAlert), Message: msg.M(message, nil)})
}

func (sc siteCtx) flowRoutesHandler(allowedScenarios []string, primaryScenarioID, prefix string) http.HandlerFunc {
	cookieMode := sc.cfg.isCookieSession()
	return func(w http.ResponseWriter, r *http.Request) {
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, prefix), "/", 3)
		if cookieMode {
			switch {
			case len(parts) == 1 && parts[0] == "submit" && r.Method == http.MethodPost:
				if !allowCookieSameOrigin(r) {
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}
				sc.flowHandlerSubmit(w, r, cookieSessionToken(r), allowedScenarios, primaryScenarioID)
			case len(parts) == 1 && parts[0] == "trigger" && r.Method == http.MethodGet:
				if !allowCookieTriggerSameOrigin(r) {
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}
				sc.flowHandlerTrigger(w, r, cookieSessionToken(r), allowedScenarios, primaryScenarioID)
			default:
				http.NotFound(w, r)
			}
			return
		}
		switch {
		case len(parts) == 2 && parts[0] != "" && parts[1] == "submit" && r.Method == http.MethodPost:
			sc.flowHandlerSubmit(w, r, parts[0], allowedScenarios, primaryScenarioID)
		case len(parts) == 2 && parts[0] != "" && parts[1] == "trigger" && r.Method == http.MethodGet:
			sc.flowHandlerTrigger(w, r, parts[0], allowedScenarios, primaryScenarioID)
		default:
			http.NotFound(w, r)
		}
	}
}

// ── Visit logging, SSE notifications & async telemetry writer ───────────────

func (sc siteCtx) newCampaignEventWithReferer(r *http.Request, tok store.TrackingToken, eventType, ip, referer string, susp DetectScanResult, meta string) store.CampaignEvent {
	return store.CampaignEvent{
		CampaignID: tok.CampaignID, TargetID: tok.TargetID, TokenID: tok.ID,
		EventType: eventType, IP: ip, UserAgent: r.UserAgent(), Referer: referer,
		ScannerSuspected: susp.ScannerSuspected, InvalidTokenSuspected: susp.InvalidTokenSuspected, MetadataJSON: meta,
	}
}

func (sc siteCtx) newCampaignEvent(r *http.Request, tok store.TrackingToken, eventType, ip string, susp DetectScanResult, meta string) store.CampaignEvent {
	return sc.newCampaignEventWithReferer(r, tok, eventType, ip, sc.referer(r), susp, meta)
}

func (sc siteCtx) recordPageVisit(r *http.Request, tok store.TrackingToken, tracked, preview bool, status, bytes int, started time.Time, extra map[string]any) {
	sr := sc.sr
	if tracked {
		ip, bgCtx := shared.ClientIP(r), context.WithoutCancel(r.Context())
		email, personID := sr.cachedTargetInfo(bgCtx, tok.CampaignID, tok.TargetID)
		ref := sc.referer(r)
		sr.writeVisitLogRowWithReferer(r, sc.siteID, r.URL.Path, ip, email, personID, ref, true, status, bytes, started)
		if !tok.LastSeenAt.Valid() || time.Since(tok.LastSeenAt.Time) >= time.Minute {
			sr.ensureAsyncWriter().enqueue(asyncWriteItem{kind: asyncWriteMarkTokenSeen, tokenID: tok.ID})
		}
		fields := map[string]any{"path": r.URL.Path}
		maps.Copy(fields, extra)
		ev := sc.newCampaignEventWithReferer(r, tok, "page_visited", ip, ref, detectSuspiciousActivity(r), campaignEventMetadataJSON(r, "{}", fields))
		if err := sr.recordCampaignEvent(bgCtx, ev); err != nil {
			logutil.Errorf("WriteCampaignEvent(page_visited) campaign=%s target=%s: %v", tok.CampaignID, tok.TargetID, err)
		}
	} else if !preview {
		sc.logUntrackedVisit(r, r.URL.Path, status, bytes, started)
	}
}

func (sc siteCtx) logUntrackedVisit(r *http.Request, path string, status, bytes int, started time.Time) {
	sr := sc.sr
	clientIP := shared.ClientIP(r)
	ipKey := clientIP
	if strings.IndexByte(clientIP, ':') >= 0 {
		ipKey = shared.IPKey(clientIP)
	}
	if sr.ingress.AllowAnonVisitLog(ipKey) {
		sr.writeVisitLogRowWithReferer(r, sc.siteID, path, clientIP, "", "", sc.referer(r), false, status, bytes, started)
	}
}

func (sr *Runner) writeVisitLogRowWithReferer(r *http.Request, id, path, ip, targetEmail, targetPersonID, referer string, tracked bool, status, bytes int, started time.Time) {
	xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For"))
	if len(xff) > 512 {
		xff = xff[:512]
	}
	sr.ensureAsyncWriter().enqueue(asyncWriteItem{
		kind: asyncWriteVisitLog, publishSiteID: pick(tracked, id, ""),
		visitLog: store.SiteVisitLog{
			SiteServiceID: id, IP: ip, UserAgent: r.UserAgent(), Referer: referer,
			Path: path, TargetEmail: targetEmail, PersonID: targetPersonID,
			Method: r.Method, Status: status, DurationMs: time.Since(started).Milliseconds(),
			Bytes: bytes, Host: r.Host, XFF: xff, Tracked: tracked,
		},
	})
}

func (sr *Runner) PublishCampaignActivity(ctx context.Context, campaignID string) {
	if sr == nil || sr.broker == nil || campaignID == "" {
		return
	}
	sr.broker.Publish(events.Event{Topic: events.CampaignTopic(campaignID), Type: events.TypeCampaignActivity, CampaignID: campaignID})
	sr.broker.Publish(events.Event{Topic: events.TopicDashboard, Type: events.TypeCampaignActivity, CampaignID: campaignID})
	if siteID, _, ok := sr.campaignSiteInfo(ctx, campaignID); ok && siteID != "" {
		sr.broker.Publish(events.Event{Topic: events.SiteTopic(siteID), Type: events.TypeCampaignActivity, CampaignID: campaignID})
	}
}

func (sr *Runner) recordCampaignEvent(ctx context.Context, e store.CampaignEvent) error {
	if e.EventType != string(domaintracking.EventFormSubmitted) && e.EventType != string(domaintracking.EventFileDownloaded) {
		sr.ensureAsyncWriter().enqueue(asyncWriteItem{kind: asyncWriteCampaignEvent, campaignEvent: e})
		return nil
	}
	err := sr.store.WriteCampaignEvent(ctx, e)
	if err == nil {
		sr.PublishCampaignActivity(ctx, e.CampaignID)
		if e.ScannerSuspected == 0 && e.TargetID != "" {
			if e.EventType == string(domaintracking.EventFormSubmitted) {
				sr.NotifyFormSubmitted(ctx, e.CampaignID, e.TargetID, domaintracking.FormFieldsFromMetadata(e.MetadataJSON))
			} else {
				sr.NotifyFileDownloaded(ctx, e.CampaignID, e.TargetID, e.MetadataJSON)
			}
		}
		sr.recordExclusion(ctx, e)
	}
	return err
}

func (sr *Runner) recordExclusion(ctx context.Context, e store.CampaignEvent) {
	if e.ScannerSuspected == 0 && e.InvalidTokenSuspected == 0 {
		return
	}
	kind := pick(e.ScannerSuspected != 0, store.DropScanner, store.DropInvalidToken)
	detail := pick(e.ScannerSuspected != 0, "判定为扫描器/预取，已入库但未计入统计", "令牌上下文异常（疑似脚本或重放），已入库但未计入统计")
	sr.drops.Record(ctx, store.DropEvent{
		Kind: kind, Stored: true, CampaignID: e.CampaignID, TargetID: e.TargetID,
		Email: sr.drops.TargetEmail(ctx, e.CampaignID, e.TargetID), Channel: "site", Detail: detail,
	})
}

func (sr *Runner) claimAlertSlot(m *map[string]struct{}, key string) bool {
	if !sr.alertOnce.Load() {
		return true
	}
	sr.submittedNotifiedMu.Lock()
	defer sr.submittedNotifiedMu.Unlock()
	if *m == nil {
		*m = make(map[string]struct{})
	}
	if _, exists := (*m)[key]; exists {
		return false
	}
	if len(*m) >= submittedNotifiedCap {
		clear(*m)
	}
	(*m)[key] = struct{}{}
	return true
}

func (sr *Runner) campaignName(ctx context.Context, campaignID string) string {
	if ent, ok := sr.campaignSiteEntryFor(ctx, campaignID); ok {
		return ent.name
	}
	return ""
}

func (sr *Runner) notifyTargetAlert(ctx context.Context, campaignID, targetID string, titleKey, bodyKey msg.Key, extraBody, level, ntype, link string) {
	targetLine := "目标 ID：" + targetID
	if email, _ := sr.cachedTargetInfo(ctx, campaignID, targetID); email != "" {
		targetLine = "目标：" + email
	}
	sr.notifier.Notify(ctx, notification.Input{
		Level: level, Type: ntype, CampaignID: campaignID, Link: link,
		Title: i18n.Render(i18n.ZH, msg.M(titleKey, msg.Params{"name": sr.campaignName(ctx, campaignID)})),
		Body:  targetLine + "\n" + i18n.Render(i18n.ZH, msg.M(bodyKey, nil)) + extraBody,
	})
}

func (sr *Runner) NotifyFormSubmitted(ctx context.Context, campaignID, targetID string, fields map[string]string) {
	key := campaignID + "|" + targetID
	if sr == nil || sr.notifier == nil || !sr.claimAlertSlot(&sr.submittedNotified, key) {
		return
	}
	var extra strings.Builder
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		if v := fields[k]; k != "" && strings.TrimSpace(v) != "" {
			if redact.IsSensitiveField(k) {
				v = redact.Placeholder(v)
			}
			display := strings.Join(strings.Fields(strings.ReplaceAll(v, "\r\n", "\n")), " ")
			if k == "agree" {
				display = "已勾选"
			}
			extra.WriteString("\n" + k + "：" + display)
		}
	}
	if extra.Len() == 0 && sr.alertOnce.Load() {
		sr.submittedNotifiedMu.Lock()
		delete(sr.submittedNotified, key)
		sr.submittedNotifiedMu.Unlock()
	}
	sr.notifyTargetAlert(ctx, campaignID, targetID, "notification.credential_title", "notification.credential_body",
		extra.String(), notification.LevelCritical, notification.TypeCredentialSubmitted, "/campaigns/"+campaignID)
}

func (sr *Runner) NotifyFileDownloaded(ctx context.Context, campaignID, targetID, metadataJSON string) {
	if sr == nil || sr.notifier == nil || !sr.claimAlertSlot(&sr.downloadNotified, campaignID+"|"+targetID) {
		return
	}
	extra := ""
	var meta map[string]any
	if json.Unmarshal([]byte(metadataJSON), &meta) == nil {
		for _, k := range [...]string{"label", "file_name", "href"} {
			if s, ok := meta[k].(string); ok && strings.TrimSpace(s) != "" {
				extra = "\n文件：" + strings.TrimSpace(s)
				break
			}
		}
	}
	sr.notifyTargetAlert(ctx, campaignID, targetID, "notification.file_downloaded_title", "notification.file_downloaded_body",
		extra, notification.LevelWarning, notification.TypeFileDownloaded, "/campaigns/"+campaignID+"?tab=records&stage=downloaded")
}

type webhookOnlyNotifier interface {
	HasWebhookForEvent(ctx context.Context, eventType string) bool
	NotifyWebhookOnly(ctx context.Context, in notification.Input)
}

func (sr *Runner) NotifyLinkClicked(ctx context.Context, e store.CampaignEvent) {
	if sr == nil || sr.notifier == nil || e.CampaignID == "" || e.TargetID == "" {
		return
	}
	wh, ok := sr.notifier.(webhookOnlyNotifier)
	if !ok || !wh.HasWebhookForEvent(ctx, notification.TypeLinkClicked) {
		return
	}
	if !sr.claimAlertSlot(&sr.clickNotified, e.CampaignID+"|"+e.TargetID) {
		return
	}
	targetLine := "目标 ID：" + e.TargetID
	if email, _ := sr.cachedTargetInfo(ctx, e.CampaignID, e.TargetID); email != "" {
		targetLine = "目标：" + email
	}
	var extra strings.Builder
	if ip := strings.TrimSpace(e.IP); ip != "" {
		extra.WriteString("\n来源 IP：" + ip)
	}
	var meta map[string]any
	if json.Unmarshal([]byte(e.MetadataJSON), &meta) == nil {
		if label, ok := meta["label"].(string); ok && strings.TrimSpace(label) != "" {
			extra.WriteString("\n链接标签：" + strings.TrimSpace(label))
		}
	}
	wh.NotifyWebhookOnly(ctx, notification.Input{
		Level:      notification.LevelInfo,
		Type:       notification.TypeLinkClicked,
		CampaignID: e.CampaignID,
		Link:       "/campaigns/" + e.CampaignID + "?tab=records&stage=clicked",
		Title:      i18n.Render(i18n.ZH, msg.M("notification.link_clicked_title", msg.Params{"name": sr.campaignName(ctx, e.CampaignID)})),
		Body:       targetLine + "\n" + i18n.Render(i18n.ZH, msg.M("notification.link_clicked_body", nil)) + extra.String(),
	})
}

func (sr *Runner) NotifyFormAbuse(ctx context.Context, campaignID, targetID, rule, key string, hits int) {
	if sr == nil || sr.notifier == nil {
		return
	}
	title := "表单高频提交访问防护已触发"
	if name := sr.campaignName(ctx, campaignID); name != "" {
		title = fmt.Sprintf("演练「%s」触发表单高频提交防护", name)
	}
	sr.notifier.Notify(ctx, notification.Input{
		Level: notification.LevelWarning, Type: notification.TypeFormSubmitAbuse,
		Title: title, Link: "/settings?tab=security", CampaignID: campaignID,
		Body: fmt.Sprintf(
			"规则：%s\n触发对象：%s\n窗口内命中：%d 次\n处置：后续提交已临时静默拦截（不入库、不触发告警与 Webhook），可在「系统设置 → 安全与过滤」查看或解除封禁，必要时可将该邮箱加入「封禁邮箱」。",
			rule, key, hits,
		),
	})
}
