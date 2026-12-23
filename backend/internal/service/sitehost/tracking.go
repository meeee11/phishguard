package sitehost

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"fishtool/internal/api/shared"
	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	domainflow "fishtool/internal/domain/flow"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/logutil"
	"fishtool/internal/redact"
	"fishtool/internal/secret"
	"fishtool/internal/service/events"
	flowengine "fishtool/internal/service/flow"
	notification "fishtool/internal/service/notification"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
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

type asyncWriteKind uint8

const (
	asyncWriteVisitLog asyncWriteKind = iota + 1
	asyncWriteCampaignEvent
	asyncWriteMarkTokenSeenFirst
	asyncWriteTargetDwell
	asyncWriteMarkTokenSeen
	asyncWriteFlushBarrier
)

type asyncWriteItem struct {
	kind          asyncWriteKind
	visitLog      store.SiteVisitLog
	publishSiteID string
	campaignEvent store.CampaignEvent
	dwellTargetID string
	dwellMs       int64
	dwellFields   []string
	dwellAt       doctime.Instant
	tokenID       string
	done          chan struct{}
}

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

func canaryToTrackingToken(ct store.CanaryToken) store.TrackingToken {
	return store.TrackingToken{
		ID: ct.ID, CampaignID: ct.CampaignID, TargetID: ct.CanaryTargetID,
		TokenHash: ct.TokenHash, TokenType: ct.TokenType, ParentTokenID: ct.ParentTokenID,
		Label: ct.Label, Status: "active", ExpiresAt: ct.ExpiresAt,
		FirstSeenAt: ct.FirstSeenAt, LastSeenAt: ct.LastSeenAt, CreatedAt: ct.CreatedAt,
		IsCanary: true,
	}
}

func (sr *Runner) PublishCampaignCanary(campaignID string) {
	if sr == nil || sr.broker == nil || campaignID == "" {
		return
	}
	sr.broker.Publish(events.Event{Topic: events.CampaignTopic(campaignID), Type: events.TypeCampaignCanary, CampaignID: campaignID})
}

func (sr *Runner) recordCanaryEvent(ctx context.Context, tok store.TrackingToken, eventType, ip, ua, pageID, meta string) {
	if tok.CampaignID == "" || tok.TargetID == "" {
		return
	}
	if _, err := sr.store.RecordCanaryEvent(ctx, store.CanaryEvent{
		CampaignID: tok.CampaignID, CanaryTargetID: tok.TargetID, TokenID: tok.ID,
		EventType: eventType, PageID: pageID, IP: ip, UserAgent: ua, MetadataJSON: meta,
	}); err != nil {
		logutil.Errorf("RecordCanaryEvent(%s) campaign=%s target=%s: %v", eventType, tok.CampaignID, tok.TargetID, err)
		return
	}
	sr.PublishCampaignCanary(tok.CampaignID)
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
	idx := fnv32a(campaignID) ^ fnv32a(targetID)
	if ent, ok := sr.targetInfo.get(idx, key); ok {
		return ent.email, ent.personID
	}
	target, err := sr.store.GetTarget(ctx, campaignID, targetID)
	if err != nil {
		return "", ""
	}
	ent := targetInfoEntry{email: target.Email, personID: target.PersonID}
	sr.targetInfo.mutate(idx, key, 64, 8, func(_ ttlVal[targetInfoEntry], _ bool, now time.Time) ttlVal[targetInfoEntry] {
		return ttlVal[targetInfoEntry]{val: ent, expiresAt: now.Add(5 * time.Minute)}
	})
	return ent.email, ent.personID
}

func (sr *Runner) cachedSiteAssetMeta(ctx context.Context, siteID, name string) (store.SiteAsset, error) {
	key := [2]string{siteID, name}
	if ent, ok := sr.assetMeta.get(key); ok && time.Now().Before(ent.expiresAt) {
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
			sr.assetMeta.setBounded(key, assetMetaEntry{notFound: true, expiresAt: time.Now().Add(10 * time.Second)}, 1024)
		}
		return store.SiteAsset{}, err
	}
	sr.assetMeta.setBounded(key, assetMetaEntry{asset: asset, expiresAt: time.Now().Add(30 * time.Second)}, 1024)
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
			sr.tokenCache.del(uint32(digest[0]), digest)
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
				if ct, cerr := sr.store.GetCanaryTokenByHash(ctx, hashHex); cerr == nil {
					tok = canaryToTrackingToken(ct)
					if active(tok) {
						sr.tokenCache.setDigest(digest, tok)
						return tokenLookupResult{tok: tok, ok: true}, nil
					}
					return tokenLookupResult{}, nil
				} else if !errors.Is(cerr, store.ErrNotFound) {
					return tokenLookupResult{}, nil
				}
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
	if ent, ok := sr.campaignSites.get(campaignID); ok && !time.Now().After(ent.expiresAt) {
		return ent, true
	}
	if sr.store == nil {
		return campaignSiteEntry{}, false
	}
	ent, err := sr.sfCampaignSite.Do(campaignID, func() (campaignSiteEntry, error) {
		if ent, ok := sr.campaignSites.get(campaignID); ok && !time.Now().After(ent.expiresAt) {
			return ent, nil
		}
		c, err := sr.store.GetCampaign(ctx, campaignID)
		if err != nil {
			return campaignSiteEntry{}, err
		}
		now := time.Now()
		ent := campaignSiteEntry{siteID: c.SiteServiceID, status: c.Status, redactPasswords: c.RedactPasswords != 0, expiresAt: now.Add(30 * time.Second)}
		sr.campaignSites.updateAlive(4096, func(v campaignSiteEntry) bool { return !now.After(v.expiresAt) }, func(m map[string]campaignSiteEntry) {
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
	if ent, ok := sr.campaignSites.get(tok.CampaignID); ok && !time.Now().After(ent.expiresAt) {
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
	if tok.IsCanary {
		now := doctime.Now()
		ctx := context.WithoutCancel(r.Context())
		if eventType == string(domaintracking.EventEmailOpened) && tok.LastSeenAt.Valid() && now.Time.Sub(tok.LastSeenAt.Time) < 5*time.Second {
			return
		}
		_ = sr.store.MarkCanaryTokenSeen(ctx, tok.ID)
		if !tok.FirstSeenAt.Valid() {
			tok.FirstSeenAt = now
		}
		tok.LastSeenAt = now
		sr.tokenCache.setDigest(digest, tok)
		extra := map[string]any{}
		if tok.Label != "" {
			extra["label"] = tok.Label
		}
		if suspicious.ScannerSuspected != 0 {
			extra["scanner_suspected"] = 1
		}
		sr.recordCanaryEvent(ctx, tok, eventType, shared.ClientIP(r), r.UserAgent(), "", campaignEventMetadataJSON(r, "{}", extra))
		return
	}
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
		sr.ensureAsyncWriter().enqueue(asyncWriteItem{
			kind:          asyncWriteMarkTokenSeenFirst,
			tokenID:       tok.ID,
			campaignEvent: ev,
		})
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
	if st, ok := sr.redirectPageTokens.m.get(idx, key); ok {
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
	if parent.IsCanary {
		ct := store.CanaryToken{
			CampaignID: parent.CampaignID, CanaryTargetID: parent.TargetID,
			TokenHash: secret.SHA256Hex(pageRaw), TokenType: string(domaintracking.TokenPage), ParentTokenID: parent.ID,
		}
		if isScanner {
			ct.ExpiresAt = doctime.New(util.Now().Add(scannerPageTokenTTL))
		}
		pageTok, err := sr.store.CreateCanaryToken(context.WithoutCancel(reqCtx), ct)
		if err != nil || pageTok.ID == "" {
			if err != nil {
				logutil.Errorf("CreateCanaryToken(page) parent=%s: %v", parent.ID, err)
			}
			return "", false
		}
		sr.tokenCache.setDigest(pageDigest, canaryToTrackingToken(pageTok))
		sr.redirectPageTokens.recordPageAndMint(parent.ID, scenarioID, isScanner, parent.CampaignID, parent.TargetID, pageRaw, cacheTTL)
		return pageRaw, true
	}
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

func (sr *Runner) resolveRedirectBasePath(ctx context.Context, siteID string) string {
	if sr.flowEngine != nil {
		if ent, ok := sr.cachedSiteMeta(ctx, siteID); ok && ent.scenarioID != "" {
			if sc, err := sr.flowEngine.RuntimeScenario(ctx, ent.scenarioID); err == nil {
				if ep, err := sr.flowEngine.RuntimeFindEntryPage(ctx, sc); err == nil {
					return "/" + strings.TrimPrefix(ep.Path, "/")
				}
			}
		}
	}
	return "/"
}

func (sr *Runner) updateSiteMeta(siteID string, fn func(siteMetaEntry, time.Time) siteMetaEntry) {
	now := time.Now()
	sr.siteMeta.updateAlive(0, func(v siteMetaEntry) bool { return now.Before(v.expires) }, func(m map[string]siteMetaEntry) {
		m[siteID] = fn(m[siteID], now)
	})
}

func (sr *Runner) seedSiteMeta(ss store.SiteService, _ *compiledSiteConfig) {
	if sr != nil && ss.ID != "" {
		sr.updateSiteMeta(ss.ID, func(_ siteMetaEntry, now time.Time) siteMetaEntry {
			return siteMetaEntry{ss.ScenarioID, ss.TrackBehaviors, true, true, now.Add(30 * time.Second)}
		})
	}
}

func (sr *Runner) cachedSiteMeta(ctx context.Context, siteID string) (siteMetaEntry, bool) {
	if ent, ok := sr.siteMeta.get(siteID); ok && ent.hasMeta && time.Now().Before(ent.expires) {
		return ent, true
	}
	if sr.store == nil {
		return siteMetaEntry{}, false
	}
	ent, err := sr.sfSiteMeta.Do(siteID, func() (siteMetaEntry, error) {
		if ent, ok := sr.siteMeta.get(siteID); ok && ent.hasMeta && time.Now().Before(ent.expires) {
			return ent, nil
		}
		ss, err := sr.store.GetSiteService(ctx, siteID)
		if err != nil {
			return siteMetaEntry{}, err
		}
		ent := siteMetaEntry{ss.ScenarioID, ss.TrackBehaviors, true, true, time.Now().Add(30 * time.Second)}
		sr.updateSiteMeta(siteID, func(_ siteMetaEntry, _ time.Time) siteMetaEntry { return ent })
		return ent, nil
	})
	return ent, err == nil
}

func (sr *Runner) cachedSiteTrackBehaviors(ctx context.Context, siteID string) string {
	if ent, ok := sr.siteMeta.get(siteID); ok && ent.hasTrackBehaviors && time.Now().Before(ent.expires) {
		return ent.trackBehaviors
	}
	behaviors, err := sr.store.SiteTrackBehaviors(ctx, siteID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			logutil.Errorf("sitehost: site behaviors site=%s: %v", siteID, err)
		}
		return ""
	}
	sr.updateSiteMeta(siteID, func(cur siteMetaEntry, now time.Time) siteMetaEntry {
		cur.trackBehaviors, cur.hasTrackBehaviors, cur.expires = behaviors, true, now.Add(30*time.Second)
		return cur
	})
	return behaviors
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
		if !tok.IsCanary && tok.TargetID != "" {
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
	ev.PageID, ev.VisibleState, ev.DurationMs = strings.TrimSpace(req.PageID), req.VisibleState, max(req.DurationMs, 0)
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
	session, err := sr.flowEngine.GetSession(ctx, rawToken)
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
		EventType      string            `json:"event_type"`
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
	if sr.ingress != nil && !domaintracking.IsCanaryTargetID(session.TargetID) {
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

func (sc siteCtx) flowHandlerTrigger(w http.ResponseWriter, r *http.Request, token string, allowedScenarios []string) {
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
	meta := sc.submitMeta(r)
	meta.TokenID = tok.ID
	meta.ButtonAction = data["action"]
	result, err := sr.flowEngine.ProcessTrigger(flowCtx, session, page, triggerType, data, meta)
	if err != nil {
		logutil.Errorf("flow: trigger type=%s page=%s: %v", triggerType, page.ID, err)
		http.Error(w, "trigger failed", http.StatusInternalServerError)
		return
	}
	writeFlowResult(w, r, result)
}

func (sr *Runner) recordFlowDrop(ctx context.Context, session *store.FlowSession, kind, channel, detail string) {
	if sr.drops != nil && session != nil && !domaintracking.IsCanaryTargetID(session.TargetID) {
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
				sc.flowHandlerTrigger(w, r, cookieSessionToken(r), allowedScenarios)
			default:
				http.NotFound(w, r)
			}
			return
		}
		switch {
		case len(parts) == 2 && parts[0] != "" && parts[1] == "submit" && r.Method == http.MethodPost:
			sc.flowHandlerSubmit(w, r, parts[0], allowedScenarios, primaryScenarioID)
		case len(parts) == 2 && parts[0] != "" && parts[1] == "trigger" && r.Method == http.MethodGet:
			sc.flowHandlerTrigger(w, r, parts[0], allowedScenarios)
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
		if tok.IsCanary {
			_ = sr.store.MarkCanaryTokenSeen(bgCtx, tok.ID)
			fields := map[string]any{"path": r.URL.Path}
			maps.Copy(fields, extra)
			sr.recordCanaryEvent(bgCtx, tok, "page_visited", ip, r.UserAgent(), "", campaignEventMetadataJSON(r, "{}", fields))
			return
		}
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
	if domaintracking.IsCanaryTargetID(e.TargetID) {
		switch domaintracking.EventType(e.EventType) {
		case domaintracking.EventPageHeartbeat, domaintracking.EventInputFocused, domaintracking.EventInputBlurred,
			domaintracking.EventPageLeft, domaintracking.EventInputTyped:
			return nil
		}
		sr.recordCanaryEvent(ctx, store.TrackingToken{
			ID: e.TokenID, CampaignID: e.CampaignID, TargetID: e.TargetID, IsCanary: true,
		}, e.EventType, e.IP, e.UserAgent, e.PageID, e.MetadataJSON)
		return nil
	}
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
	if c, err := sr.store.GetCampaign(ctx, campaignID); campaignID != "" && err == nil {
		return c.Name
	}
	return ""
}

func (sr *Runner) notifyTargetAlert(ctx context.Context, campaignID, targetID string, titleKey, bodyKey msg.Key, extraBody, level, ntype, link string) {
	targetLine := "目标 ID：" + targetID
	if t, err := sr.store.GetTarget(ctx, campaignID, targetID); err == nil {
		targetLine = "目标：" + t.Email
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
		Title: title, Link: "/settings", CampaignID: campaignID,
		Body: fmt.Sprintf(
			"规则：%s\n触发对象：%s\n窗口内命中：%d 次\n处置：后续提交已临时静默拦截（不入库、不触发告警与 Webhook），可在「系统设置 → 安全与访问防护」查看或解除封禁，必要时可将该邮箱加入「采集屏蔽邮箱黑名单」。",
			rule, key, hits,
		),
	})
}

type asyncWriter struct {
	sr              *Runner
	mu              sync.RWMutex
	started         atomic.Bool
	closed          bool
	closeOnce       sync.Once
	closing         chan struct{}
	queue           chan asyncWriteItem
	wg              sync.WaitGroup
	dropped         atomic.Int64
	lastDropLogNano atomic.Int64
}

func (w *asyncWriter) enqueue(item asyncWriteItem) bool {
	if w == nil || w.sr == nil || w.sr.store == nil {
		return false
	}
	if !w.started.Load() {
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			return false
		}
		if !w.started.Load() {
			if w.closing == nil {
				w.closing = make(chan struct{})
			}
			w.queue = make(chan asyncWriteItem, asyncWriteQueueCap)
			w.started.Store(true)
			w.wg.Add(1)
			go w.loop()
		}
		w.mu.Unlock()
	}
	w.mu.RLock()
	if w.closed {
		w.mu.RUnlock()
		return false
	}
	select {
	case w.queue <- item:
		w.mu.RUnlock()
		return true
	default:
		w.mu.RUnlock()
		dropped, now := w.dropped.Add(1), time.Now().UnixNano()
		if last := w.lastDropLogNano.Load(); now-last > int64(10*time.Second) && w.lastDropLogNano.CompareAndSwap(last, now) {
			logutil.Warnf("sitehost: async telemetry queue full (cap=%d, dropped=%d)", asyncWriteQueueCap, dropped)
		}
		return false
	}
}

func (w *asyncWriter) flush() {
	if w == nil || !w.started.Load() {
		return
	}
	ch := make(chan struct{})
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	w.mu.RLock()
	if w.closed {
		w.mu.RUnlock()
		w.wg.Wait()
		return
	}
	select {
	case w.queue <- asyncWriteItem{kind: asyncWriteFlushBarrier, done: ch}:
		w.mu.RUnlock()
	case <-w.closing:
		w.mu.RUnlock()
		w.wg.Wait()
		return
	case <-timer.C:
		w.mu.RUnlock()
		return
	}
	select {
	case <-ch:
	case <-w.closing:
		w.wg.Wait()
	case <-timer.C:
	}
}

func (w *asyncWriter) stop() {
	if w == nil {
		return
	}
	if w.closing != nil {
		w.closeOnce.Do(func() { close(w.closing) })
	}
	w.mu.Lock()
	started := w.started.Load()
	if !w.closed {
		w.closed = true
		if started {
			close(w.queue)
		}
	}
	w.mu.Unlock()
	if started {
		w.wg.Wait()
	}
}

func (w *asyncWriter) loop() {
	defer w.wg.Done()
	const batchLinger = 8 * time.Millisecond
	batch := make([]asyncWriteItem, 0, asyncWriteBatchMax)
	var timer *time.Timer
	for first := range w.queue {
		if first.kind == asyncWriteFlushBarrier {
			close(first.done)
			continue
		}
		batch = append(batch[:0], first)
		var barrier chan struct{}
		// Coalesce burst writes arriving within a short 8ms window into a single
		// SQLite WAL transaction, while breaking immediately on explicit flush barriers.
		if timer == nil {
			timer = time.NewTimer(batchLinger)
		} else {
			timer.Reset(batchLinger)
		}
	drain:
		for len(batch) < asyncWriteBatchMax {
			select {
			case item, ok := <-w.queue:
				if !ok {
					break drain
				}
				if item.kind == asyncWriteFlushBarrier {
					barrier = item.done
					break drain
				}
				batch = append(batch, item)
			case <-timer.C:
				break drain
			}
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		w.commitBatch(batch)
		if barrier != nil {
			close(barrier)
		}
	}
}

func (w *asyncWriter) commitBatch(batch []asyncWriteItem) {
	sr := w.sr
	if sr == nil || sr.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), asyncWriteTxTimeout)
	defer cancel()
	visitSites, campTopics := map[string]struct{}{}, map[string]struct{}{}
	var exclusions []store.CampaignEvent
	runBatch := func(execCtx context.Context) error {
		for i := range batch {
			item := &batch[i]
			switch item.kind {
			case asyncWriteVisitLog:
				if err := sr.store.WriteVisitLog(execCtx, item.visitLog); err != nil {
					logutil.Errorf("WriteVisitLog site=%s path=%s: %v", item.visitLog.SiteServiceID, item.visitLog.Path, err)
				} else if item.publishSiteID != "" && sr.broker != nil {
					visitSites[item.publishSiteID] = struct{}{}
				}
			case asyncWriteCampaignEvent:
				e := item.campaignEvent
				if err := sr.store.WriteCampaignEvent(execCtx, e); err != nil {
					logutil.Errorf("WriteCampaignEvent(%s) campaign=%s target=%s: %v", e.EventType, e.CampaignID, e.TargetID, err)
					continue
				}
				if sr.broker != nil && e.CampaignID != "" {
					campTopics[e.CampaignID] = struct{}{}
				}
				if e.ScannerSuspected != 0 || e.InvalidTokenSuspected != 0 {
					exclusions = append(exclusions, e)
				}
			case asyncWriteMarkTokenSeenFirst:
				firstUse, err := sr.store.MarkTokenSeen(execCtx, item.tokenID)
				if err != nil {
					logutil.Errorf("MarkTokenSeen(async) token=%s: %v", item.tokenID, err)
					continue
				}
				if !firstUse {
					continue
				}
				e := item.campaignEvent
				if err := sr.store.WriteCampaignEvent(execCtx, e); err != nil {
					logutil.Errorf("WriteCampaignEvent(%s) campaign=%s target=%s: %v", e.EventType, e.CampaignID, e.TargetID, err)
					continue
				}
				if sr.broker != nil && e.CampaignID != "" {
					campTopics[e.CampaignID] = struct{}{}
				}
			case asyncWriteTargetDwell:
				if err := sr.store.RecordTargetDwell(execCtx, item.dwellTargetID, item.dwellMs, item.dwellFields, item.dwellAt); err != nil {
					logutil.Errorf("RecordTargetDwell target=%s: %v", item.dwellTargetID, err)
				}
			case asyncWriteMarkTokenSeen:
				if err := sr.store.TouchTokenSeen(execCtx, item.tokenID); err != nil {
					logutil.Errorf("TouchTokenSeen(async) token=%s: %v", item.tokenID, err)
				}
			}
		}
		return nil
	}
	if len(batch) > 1 {
		if err := sr.store.RunInTx(ctx, runBatch); err != nil {
			logutil.Warnf("sitehost: async batch tx failed (size=%d): %v; falling back to individual writes", len(batch), err)
			clear(visitSites)
			clear(campTopics)
			exclusions = exclusions[:0]
			fbCtx, fbCancel := context.WithTimeout(context.Background(), asyncWriteTxTimeout)
			_ = runBatch(fbCtx)
			fbCancel()
		}
	} else {
		_ = runBatch(ctx)
	}
	clear(batch)
	pubCtx, pubCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer pubCancel()
	for siteID := range visitSites {
		sr.broker.Publish(events.Event{Topic: events.SiteTopic(siteID), Type: events.TypeSiteVisit, SiteID: siteID})
		sr.broker.Publish(events.Event{Topic: events.TopicDashboard, Type: events.TypeSiteVisit, SiteID: siteID})
	}
	for campID := range campTopics {
		sr.PublishCampaignActivity(pubCtx, campID)
	}
	for i := range exclusions {
		sr.recordExclusion(pubCtx, exclusions[i])
	}
}

func (sr *Runner) ensureAsyncWriter() *asyncWriter {
	if sr.closed.Load() {
		return nil
	}
	w := lazyInit(&sr.limiterMu, &sr.writerPtr, func() *asyncWriter {
		if sr.closed.Load() {
			return nil
		}
		return &asyncWriter{sr: sr, closing: make(chan struct{})}
	})
	if w != nil && sr.closed.Load() {
		w.stop()
		return nil
	}
	return w
}

// ── Lock-free caches, sharded TTL maps, rate limiters & HTTP compression ────

const (
	cacheShards               = 64
	redirectPageTokenCacheTTL = 10 * time.Minute
	redirectMaxMintsPerWindow = 5
	redirectMintWindow        = 10 * time.Minute
	assetCacheMaxFileBytes    = 2 << 20
	assetCacheMaxTotalBytes   = 32 << 20

	limFlowIP, limEventIP, limPageIP, limRedirectIP     = 0, 1, 2, 3
	limFlowTok, limHeartbeat, limLinkDedupe, limScanner = 0, 1, 2, 3
)

var (
	ipLimiterSpecs = [4]struct {
		max int
		win time.Duration
	}{{200, 5 * time.Second}, {600, 5 * time.Second}, {120, 5 * time.Second}, {120, 5 * time.Second}}
	tokThrottleMins = [4]time.Duration{500 * time.Millisecond, 5 * time.Second, 2 * time.Second, 5 * time.Minute}
)

func fnv32a(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h = (h ^ uint32(s[i])) * 16777619
	}
	return h
}

func sha256Digest(s string) [32]byte {
	if len(s) <= 128 {
		var buf [128]byte
		return sha256.Sum256(buf[:copy(buf[:], s)])
	}
	return sha256.Sum256([]byte(s))
}

func lazyInit[T any](mu *sync.Mutex, p *atomic.Pointer[T], mk func() *T) *T {
	if v := p.Load(); v != nil {
		return v
	}
	mu.Lock()
	defer mu.Unlock()
	if v := p.Load(); v != nil {
		return v
	}
	v := mk()
	p.Store(v)
	return v
}

type rwCache[K comparable, V any] struct {
	mu    sync.RWMutex
	items map[K]V
}

func (m *rwCache[K, V]) get(key K) (zero V, _ bool) {
	m.mu.RLock()
	v, ok := m.items[key]
	m.mu.RUnlock()
	return v, ok
}
func (m *rwCache[K, V]) clear() {
	m.mu.Lock()
	clear(m.items)
	m.mu.Unlock()
}
func (m *rwCache[K, V]) delete(key K) {
	m.mu.Lock()
	delete(m.items, key)
	m.mu.Unlock()
}
func (m *rwCache[K, V]) deleteFunc(pred func(K, V) bool) {
	m.mu.Lock()
	maps.DeleteFunc(m.items, pred)
	m.mu.Unlock()
}
func (m *rwCache[K, V]) updateAlive(capLimit int, alive func(V) bool, fn func(map[K]V)) {
	m.mu.Lock()
	if m.items == nil {
		m.items = make(map[K]V, 16)
	}
	if capLimit > 0 && len(m.items) >= capLimit {
		maps.DeleteFunc(m.items, func(_ K, v V) bool { return !alive(v) })
		if len(m.items) >= capLimit {
			clear(m.items)
		}
	}
	fn(m.items)
	m.mu.Unlock()
}
func (m *rwCache[K, V]) setBounded(key K, val V, capLimit int) {
	m.mu.Lock()
	if m.items == nil || (capLimit > 0 && len(m.items) >= capLimit) {
		m.items = make(map[K]V, 16)
	}
	m.items[key] = val
	m.mu.Unlock()
}

type ttlVal[V any] struct {
	val       V
	expiresAt time.Time
}
type ttlShard[K comparable, V any] struct {
	mu    sync.RWMutex
	items map[K]ttlVal[V]
	_     [24]byte
}
type shardedTTL[K comparable, V any] struct{ shards [cacheShards]ttlShard[K, V] }

func (s *shardedTTL[K, V]) ensureCapLocked(sh *ttlShard[K, V], now time.Time, perShard, evictFrac int) {
	if sh.items == nil {
		sh.items = make(map[K]ttlVal[V], 16)
		return
	}
	if len(sh.items) < perShard {
		return
	}
	maps.DeleteFunc(sh.items, func(_ K, e ttlVal[V]) bool { return now.After(e.expiresAt) })
	for drop := max(evictFrac, 1); len(sh.items) >= perShard && drop > 0; drop-- {
		for k := range sh.items {
			delete(sh.items, k)
			break
		}
	}
}

func (s *shardedTTL[K, V]) get(idx uint32, key K) (zero V, _ bool) {
	sh := &s.shards[idx&(cacheShards-1)]
	sh.mu.RLock()
	e, ok := sh.items[key]
	sh.mu.RUnlock()
	if !ok {
		return zero, false
	}
	if now := time.Now(); now.After(e.expiresAt) {
		sh.mu.Lock()
		if cur, still := sh.items[key]; still && now.After(cur.expiresAt) {
			delete(sh.items, key)
		}
		sh.mu.Unlock()
		return zero, false
	}
	return e.val, true
}

func (s *shardedTTL[K, V]) mutate(idx uint32, key K, perShard, evictFrac int, fn func(ttlVal[V], bool, time.Time) ttlVal[V]) {
	now, sh := time.Now(), &s.shards[idx&(cacheShards-1)]
	sh.mu.Lock()
	s.ensureCapLocked(sh, now, perShard, evictFrac)
	cur, ok := sh.items[key]
	sh.items[key] = fn(cur, ok, now)
	sh.mu.Unlock()
}

func (s *shardedTTL[K, V]) del(idx uint32, key K) {
	sh := &s.shards[idx&(cacheShards-1)]
	sh.mu.Lock()
	delete(sh.items, key)
	sh.mu.Unlock()
}

func (s *shardedTTL[K, V]) prune(match func(K, V) bool) int {
	removed, now := 0, time.Now()
	for i := range s.shards {
		sh := &s.shards[i]
		sh.mu.Lock()
		before := len(sh.items)
		maps.DeleteFunc(sh.items, func(k K, e ttlVal[V]) bool { return (match != nil && match(k, e.val)) || now.After(e.expiresAt) })
		removed += before - len(sh.items)
		sh.mu.Unlock()
	}
	return removed
}

const tokenNotFoundTTL = 15 * time.Second

type tokenCacheEntry struct {
	tok      store.TrackingToken
	notFound bool
}

type tokenCache struct {
	shardedTTL[[32]byte, tokenCacheEntry]
	ttl      time.Duration
	stopCh   chan struct{}
	stopWg   sync.WaitGroup
	stopOnce sync.Once
}

func newTokenCache(ttl, cleanupInterval time.Duration) *tokenCache {
	c := &tokenCache{ttl: ttl, stopCh: make(chan struct{})}
	c.stopWg.Add(1)
	go func() {
		defer c.stopWg.Done()
		t := time.NewTicker(cleanupInterval)
		defer t.Stop()
		for {
			select {
			case <-c.stopCh:
				return
			case <-t.C:
				c.prune(nil)
			}
		}
	}()
	return c
}
func (c *tokenCache) getDigest(d [32]byte) (store.TrackingToken, bool, bool) {
	if c == nil {
		return store.TrackingToken{}, false, false
	}
	ent, ok := c.get(uint32(d[0]), d)
	if !ok {
		return store.TrackingToken{}, false, false
	}
	return ent.tok, ent.notFound, true
}
func (c *tokenCache) setDigest(d [32]byte, tok store.TrackingToken) {
	if c != nil {
		const perShard = (100_000 + cacheShards - 1) / cacheShards
		c.mutate(uint32(d[0]), d, perShard, perShard/10, func(_ ttlVal[tokenCacheEntry], _ bool, now time.Time) ttlVal[tokenCacheEntry] {
			return ttlVal[tokenCacheEntry]{tokenCacheEntry{tok: tok}, now.Add(c.ttl)}
		})
	}
}

// claimFirstSeen atomically marks a token's FirstSeenAt in its shard so only the
// first concurrent open/click enqueues asyncWriteMarkTokenSeenFirst.
func (c *tokenCache) claimFirstSeen(d [32]byte, tok store.TrackingToken, seenAt doctime.Instant) bool {
	if c == nil {
		return true
	}
	const perShard = (100_000 + cacheShards - 1) / cacheShards
	claimed := false
	c.mutate(uint32(d[0]), d, perShard, perShard/10, func(cur ttlVal[tokenCacheEntry], exists bool, now time.Time) ttlVal[tokenCacheEntry] {
		if exists && !cur.val.notFound && now.Before(cur.expiresAt) && cur.val.tok.FirstSeenAt.Valid() {
			return cur
		}
		tok.FirstSeenAt, tok.LastSeenAt = seenAt, seenAt
		claimed = true
		return ttlVal[tokenCacheEntry]{tokenCacheEntry{tok: tok}, now.Add(c.ttl)}
	})
	return claimed
}
func (c *tokenCache) setNotFoundDigest(d [32]byte) {
	if c != nil {
		const perShard = (100_000 + cacheShards - 1) / cacheShards
		c.mutate(uint32(d[0]), d, perShard, perShard/10, func(cur ttlVal[tokenCacheEntry], exists bool, now time.Time) ttlVal[tokenCacheEntry] {
			if exists && !cur.val.notFound && now.Before(cur.expiresAt) {
				return cur
			}
			return ttlVal[tokenCacheEntry]{tokenCacheEntry{notFound: true}, now.Add(tokenNotFoundTTL)}
		})
	}
}
func (c *tokenCache) stop() { c.stopOnce.Do(func() { close(c.stopCh) }); c.stopWg.Wait() }

type campaignSiteEntry struct {
	siteID, status  string
	redactPasswords bool
	expiresAt       time.Time
}
type redirectPageTokenKey struct {
	parentTokenID string
	scenarioID    string
	scanner       bool
}
type redirectState struct {
	campaignID, targetID, pageRaw, lastPageRaw string
	pageExp, mintExp                           time.Time
	mintCount                                  int
}
type redirectPageTokenCache struct {
	m shardedTTL[redirectPageTokenKey, redirectState]
}

func redirectKey(parentTokenID, scenarioID string, scanner bool) (uint32, redirectPageTokenKey) {
	h := fnv32a(parentTokenID)
	if scenarioID != "" {
		h = (h ^ fnv32a(scenarioID)) * 16777619
	}
	if scanner {
		h = (h ^ 0x5a) * 16777619
	}
	return h ^ (h >> 6), redirectPageTokenKey{parentTokenID, scenarioID, scanner}
}
func (c *redirectPageTokenCache) clearPage(parentTokenID, scenarioID string, scanner bool) {
	idx, key := redirectKey(parentTokenID, scenarioID, scanner)
	sh := &c.m.shards[idx&(cacheShards-1)]
	sh.mu.Lock()
	if cur, ok := sh.items[key]; ok {
		cur.val.pageRaw = ""
		sh.items[key] = cur
	}
	sh.mu.Unlock()
}
func (c *redirectPageTokenCache) recordPageAndMint(parentTokenID, scenarioID string, scanner bool, campaignID, targetID, pageRaw string, ttl time.Duration) {
	idx, key := redirectKey(parentTokenID, scenarioID, scanner)
	c.m.mutate(idx, key, (8192+cacheShards-1)/cacheShards, 1, func(cur ttlVal[redirectState], ok bool, now time.Time) ttlVal[redirectState] {
		st := cur.val
		if !ok || now.After(st.mintExp) {
			st.mintCount, st.mintExp = 0, now.Add(redirectMintWindow)
		}
		st.campaignID, st.targetID, st.pageRaw, st.pageExp, st.lastPageRaw = campaignID, targetID, pageRaw, now.Add(ttl), pageRaw
		st.mintCount++
		return ttlVal[redirectState]{st, pick(st.pageExp.After(st.mintExp), st.pageExp, st.mintExp)}
	})
}

type compressedBody struct {
	body, gzip         []byte
	lenHdr, gzipLenHdr []string
}

func isCompressibleContentType(ct string) bool {
	ct = strings.ToLower(ct)
	return strings.HasPrefix(ct, "text/") || strings.Contains(ct, "javascript") || strings.Contains(ct, "json") || strings.Contains(ct, "xml")
}

func newCompressedBody(body []byte, compressible bool) compressedBody {
	cb := compressedBody{body: body, lenHdr: []string{strconv.Itoa(len(body))}}
	if compressible && len(body) >= 1024 {
		var buf bytes.Buffer
		buf.Grow(len(body) / 2)
		if gz, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed); err == nil {
			if _, werr := gz.Write(body); werr == nil && gz.Close() == nil && buf.Len() > 0 && buf.Len() < len(body) {
				cb.gzip, cb.gzipLenHdr = buf.Bytes(), []string{strconv.Itoa(buf.Len())}
			}
		}
	}
	return cb
}

func mergeVaryAcceptEncoding(hdr http.Header) {
	existing := hdr["Vary"]
	if len(existing) == 0 {
		hdr["Vary"] = varyAcceptEncHeader
		return
	}
	for _, v := range existing {
		for part := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "Accept-Encoding") {
				return
			}
		}
	}
	hdr.Add("Vary", "Accept-Encoding")
}

func (cb *compressedBody) write(w http.ResponseWriter, r *http.Request, status int) {
	hdr, payload, cl := w.Header(), cb.body, cb.lenHdr
	if len(cb.gzip) > 0 {
		mergeVaryAcceptEncoding(hdr)
		if acceptsGzip(r) {
			hdr["Content-Encoding"] = gzipEncodingHeader
			payload, cl = cb.gzip, cb.gzipLenHdr
		}
	}
	hdr["Content-Length"] = cl
	if status != 0 {
		w.WriteHeader(status)
	} else if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
	}
	if r.Method != http.MethodHead {
		_, _ = w.Write(payload)
	}
}

func acceptsGzip(r *http.Request) bool {
	for _, ae := range r.Header["Accept-Encoding"] {
		if ae == "gzip" || ae == "gzip, deflate" || ae == "gzip, deflate, br" || ae == "gzip, deflate, br, zstd" {
			return true
		}
		for part := range strings.SplitSeq(ae, ",") {
			coding, params, _ := strings.Cut(strings.Trim(part, " \t"), ";")
			if coding = strings.Trim(coding, " \t"); !strings.EqualFold(coding, "gzip") && !strings.EqualFold(coding, "x-gzip") {
				continue
			}
			for p := range strings.SplitSeq(params, ";") {
				if key, val, ok := strings.Cut(strings.Trim(p, " \t"), "="); ok && strings.EqualFold(strings.Trim(key, " \t"), "q") {
					q, err := strconv.ParseFloat(strings.Trim(val, " \t"), 64)
					return err == nil && q > 0 && q <= 1
				}
			}
			return true
		}
	}
	return false
}

type assetBlobKey struct{ dir, storageName, sha256 string }
type assetBlobCache struct {
	mu         sync.RWMutex
	entries    map[assetBlobKey]*compressedBody
	totalBytes int64
}

func (c *assetBlobCache) get(key assetBlobKey) (*compressedBody, bool) {
	c.mu.RLock()
	b, ok := c.entries[key]
	c.mu.RUnlock()
	return b, ok
}
func (c *assetBlobCache) put(key assetBlobKey, data []byte, contentType string) *compressedBody {
	cb := newCompressedBody(data, isCompressibleContentType(contentType))
	blob, size := &cb, int64(len(cb.body)+len(cb.gzip))
	if size > assetCacheMaxFileBytes {
		return blob
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[assetBlobKey]*compressedBody, 32)
	}
	if prev, ok := c.entries[key]; ok {
		c.totalBytes -= int64(len(prev.body) + len(prev.gzip))
	}
	if c.totalBytes+size > assetCacheMaxTotalBytes {
		clear(c.entries)
		c.totalBytes = 0
	}
	c.entries[key], c.totalBytes = blob, c.totalBytes+size
	return blob
}

type renderedRespKey struct {
	scenarioID, pageID, siteBehaviors, pageBehaviors, flowPrefix, eventPrefix, assetsPrefix, mountPrefix string
	pageUpdatedNano                                                                                      int64
	contentLen                                                                                           int
}
type renderedRespEntry struct {
	compressedBody
	etag       string
	etagHeader []string
}

func (sr *Runner) cachedRenderedResp(key renderedRespKey, content string) *renderedRespEntry {
	key.contentLen = len(content)
	if ent, ok := sr.renderCache.get(key); ok {
		return ent
	}
	body := []byte(content)
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	ent := &renderedRespEntry{newCompressedBody(body, true), etag, []string{etag}}
	sr.renderCache.setBounded(key, ent, 512)
	return ent
}

type resolvedBehaviorsEntry struct {
	behaviors domaintracking.Behaviors
	err       error
}

func (sr *Runner) resolveBehaviors(siteRaw, pageRaw string) (domaintracking.Behaviors, error) {
	key := [2]string{siteRaw, pageRaw}
	if ent, ok := sr.behaviorsCache.get(key); ok {
		return ent.behaviors, ent.err
	}
	b, err := domaintracking.ResolveBehaviors(siteRaw, pageRaw)
	sr.behaviorsCache.setBounded(key, resolvedBehaviorsEntry{b, err}, 256)
	return b, err
}

type ipWindowLimiter struct {
	shardedTTL[string, int]
	count, lastSweepNano atomic.Int64
}

func (sr *Runner) allowIP(kind int, key string) bool {
	spec := ipLimiterSpecs[kind]
	l := lazyInit(&sr.limiterMu, &sr.ipLimiters[kind], func() *ipWindowLimiter { return &ipWindowLimiter{} })
	now, h := time.Now(), fnv32a(key)
	sh := &l.shards[(h^(h>>6))&(cacheShards-1)]
	sh.mu.Lock()
	e, ok := sh.items[key]
	if !ok && l.count.Load() >= 8192 {
		sh.mu.Unlock()
		if nowNano, last := now.UnixNano(), l.lastSweepNano.Load(); nowNano-last >= int64(time.Second) && l.lastSweepNano.CompareAndSwap(last, nowNano) {
			l.count.Add(-int64(l.prune(nil)))
		}
		sh.mu.Lock()
		if e, ok = sh.items[key]; !ok && l.count.Load() >= 8192 {
			// Evict an expired or arbitrary slot in this shard instead of failing closed globally across all sites.
			var evictKey string
			for k, v := range sh.items {
				if !now.Before(v.expiresAt) {
					evictKey = k
					break
				}
				if evictKey == "" {
					evictKey = k
				}
			}
			if evictKey != "" {
				delete(sh.items, evictKey)
				l.count.Add(-1)
			}
		}
	}
	if !ok {
		if sh.items == nil {
			sh.items = make(map[string]ttlVal[int], 8)
		}
		e = ttlVal[int]{0, now.Add(spec.win)}
		l.count.Add(1)
	} else if !now.Before(e.expiresAt) {
		e = ttlVal[int]{0, now.Add(spec.win)}
	}
	e.val++
	sh.items[key] = e
	sh.mu.Unlock()
	return e.val <= spec.max
}

func (sr *Runner) allowTokDigest(kind int, digest [32]byte) bool {
	const perShard = (10_000 + cacheShards - 1) / cacheShards
	t := lazyInit(&sr.limiterMu, &sr.tokThrottles[kind], func() *shardedTTL[[32]byte, struct{}] { return &shardedTTL[[32]byte, struct{}]{} })
	now, sh := time.Now(), &t.shards[uint32(digest[0])&(cacheShards-1)]
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if e, ok := sh.items[digest]; ok && now.Before(e.expiresAt) {
		return false
	}
	t.ensureCapLocked(sh, now, perShard, perShard/10)
	sh.items[digest] = ttlVal[struct{}]{expiresAt: now.Add(tokThrottleMins[kind])}
	return true
}
func (sr *Runner) allowTokRaw(kind int, raw string) bool {
	return sr.allowTokDigest(kind, sha256Digest(raw))
}
