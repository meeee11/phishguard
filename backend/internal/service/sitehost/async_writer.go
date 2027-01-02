package sitehost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"phishguard/internal/doctime"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/logutil"
	"phishguard/internal/service/events"
	"phishguard/internal/store"
	"phishguard/internal/ttlcache"
	"phishguard/internal/util"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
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
	tokenDigest   [32]byte
	hasDigest     bool
	done          chan struct{}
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
		timer.Stop()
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
	var linkClicks []store.CampaignEvent
	runItem := func(execCtx context.Context, item *asyncWriteItem, inBatchTx bool) error {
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
				return nil
			}
			if sr.broker != nil && e.CampaignID != "" {
				campTopics[e.CampaignID] = struct{}{}
			}
			if e.ScannerSuspected != 0 || e.InvalidTokenSuspected != 0 {
				exclusions = append(exclusions, e)
			} else if e.EventType == string(domaintracking.EventLinkClicked) && e.TargetID != "" {
				linkClicks = append(linkClicks, e)
			}
		case asyncWriteMarkTokenSeenFirst:
			execFirst := func(txCtx context.Context) error {
				firstUse, err := sr.store.MarkTokenSeen(txCtx, item.tokenID)
				if err != nil {
					logutil.Errorf("MarkTokenSeen(async) token=%s: %v", item.tokenID, err)
					return err
				}
				if !firstUse {
					return nil
				}
				e := item.campaignEvent
				if err := sr.store.WriteCampaignEvent(txCtx, e); err != nil {
					logutil.Errorf("WriteCampaignEvent(%s) campaign=%s target=%s: %v", e.EventType, e.CampaignID, e.TargetID, err)
					return err
				}
				if sr.broker != nil && e.CampaignID != "" {
					campTopics[e.CampaignID] = struct{}{}
				}
				if e.EventType == string(domaintracking.EventLinkClicked) && e.ScannerSuspected == 0 && e.InvalidTokenSuspected == 0 && e.TargetID != "" {
					linkClicks = append(linkClicks, e)
				}
				return nil
			}
			if inBatchTx {
				// Return error so the enclosing batch tx rolls back MarkTokenSeen + falls back per-item.
				return execFirst(execCtx)
			}
			// Always wrap MarkTokenSeen + WriteCampaignEvent in its own transaction so
			// first_seen_at is never committed if the event insert fails. If it still
			// fails, evict the in-memory first-seen claim so a subsequent visit retries.
			if err := sr.store.RunInTx(execCtx, execFirst); err != nil && item.hasDigest && sr.tokenCache != nil {
				sr.tokenCache.Delete(uint32(item.tokenDigest[0]), item.tokenDigest)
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
		return nil
	}
	if len(batch) > 1 {
		if err := sr.store.RunInTx(ctx, func(txCtx context.Context) error {
			for i := range batch {
				if err := runItem(txCtx, &batch[i], true); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			logutil.Warnf("sitehost: async batch tx failed (size=%d): %v; falling back to individual writes", len(batch), err)
			clear(visitSites)
			clear(campTopics)
			exclusions = exclusions[:0]
			linkClicks = linkClicks[:0]
			fbCtx, fbCancel := context.WithTimeout(context.Background(), asyncWriteTxTimeout)
			for i := range batch {
				_ = runItem(fbCtx, &batch[i], false)
			}
			fbCancel()
		}
	} else if len(batch) == 1 {
		_ = runItem(ctx, &batch[0], false)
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
	for i := range linkClicks {
		sr.NotifyLinkClicked(pubCtx, linkClicks[i])
	}
}

func (sr *Runner) ensureAsyncWriter() *asyncWriter {
	if sr.writerClosed.Load() {
		return nil
	}
	w := lazyInit(&sr.limiterMu, &sr.writerPtr, func() *asyncWriter {
		if sr.writerClosed.Load() {
			return nil
		}
		return &asyncWriter{sr: sr, closing: make(chan struct{})}
	})
	if w != nil && sr.writerClosed.Load() {
		w.stop()
		return nil
	}
	return w
}

// ── Lock-free caches, sharded TTL maps, rate limiters & HTTP compression ────

const (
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

const tokenNotFoundTTL = 15 * time.Second

type tokenCacheEntry struct {
	tok      store.TrackingToken
	notFound bool
}

type tokenCache struct {
	ttlcache.Sharded[[32]byte, tokenCacheEntry]
	ttl      time.Duration
	stopFunc func()
}

func newTokenCache(ttl, cleanupInterval time.Duration) *tokenCache {
	c := &tokenCache{ttl: ttl}
	c.stopFunc = ttlcache.StartSweep(cleanupInterval, func() { c.Prune(nil) })
	return c
}

func (c *tokenCache) getDigest(d [32]byte) (store.TrackingToken, bool, bool) {
	if c == nil {
		return store.TrackingToken{}, false, false
	}
	ent, ok := c.Get(uint32(d[0]), d)
	if !ok {
		return store.TrackingToken{}, false, false
	}
	return ent.tok, ent.notFound, true
}

func (c *tokenCache) setDigest(d [32]byte, tok store.TrackingToken) {
	if c != nil {
		const perShard = (100_000 + ttlcache.NumShards - 1) / ttlcache.NumShards
		c.Mutate(uint32(d[0]), d, perShard, perShard/10, func(_ ttlcache.Entry[tokenCacheEntry], _ bool, now time.Time) (ttlcache.Entry[tokenCacheEntry], bool) {
			return ttlcache.Entry[tokenCacheEntry]{Val: tokenCacheEntry{tok: tok}, ExpiresAt: now.Add(c.ttl)}, true
		})
	}
}

// claimFirstSeen atomically marks a token's FirstSeenAt in its shard so only the
// first concurrent open/click enqueues asyncWriteMarkTokenSeenFirst.
func (c *tokenCache) claimFirstSeen(d [32]byte, tok store.TrackingToken, seenAt doctime.Instant) bool {
	if c == nil {
		return true
	}
	const perShard = (100_000 + ttlcache.NumShards - 1) / ttlcache.NumShards
	claimed := false
	c.Mutate(uint32(d[0]), d, perShard, perShard/10, func(cur ttlcache.Entry[tokenCacheEntry], exists bool, now time.Time) (ttlcache.Entry[tokenCacheEntry], bool) {
		if exists && !cur.Val.notFound && now.Before(cur.ExpiresAt) && cur.Val.tok.FirstSeenAt.Valid() {
			return cur, false
		}
		tok.FirstSeenAt, tok.LastSeenAt = seenAt, seenAt
		claimed = true
		return ttlcache.Entry[tokenCacheEntry]{Val: tokenCacheEntry{tok: tok}, ExpiresAt: now.Add(c.ttl)}, true
	})
	return claimed
}

func (c *tokenCache) setNotFoundDigest(d [32]byte) {
	if c != nil {
		const perShard = (100_000 + ttlcache.NumShards - 1) / ttlcache.NumShards
		c.Mutate(uint32(d[0]), d, perShard, perShard/10, func(cur ttlcache.Entry[tokenCacheEntry], exists bool, now time.Time) (ttlcache.Entry[tokenCacheEntry], bool) {
			if exists && !cur.Val.notFound && now.Before(cur.ExpiresAt) {
				return cur, false
			}
			return ttlcache.Entry[tokenCacheEntry]{Val: tokenCacheEntry{notFound: true}, ExpiresAt: now.Add(tokenNotFoundTTL)}, true
		})
	}
}

func (c *tokenCache) stop() {
	if c.stopFunc != nil {
		c.stopFunc()
	}
}

type campaignSiteEntry struct {
	siteID, status, name string
	redactPasswords      bool
	expiresAt            time.Time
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
	m ttlcache.Sharded[redirectPageTokenKey, redirectState]
}

func redirectKey(parentTokenID, scenarioID string, scanner bool) (uint32, redirectPageTokenKey) {
	h := ttlcache.FNV32a(parentTokenID)
	if scenarioID != "" {
		h = (h ^ ttlcache.FNV32a(scenarioID)) * 16777619
	}
	if scanner {
		h = (h ^ 0x5a) * 16777619
	}
	return h ^ (h >> 6), redirectPageTokenKey{parentTokenID, scenarioID, scanner}
}

func (c *redirectPageTokenCache) clearPage(parentTokenID, scenarioID string, scanner bool) {
	idx, key := redirectKey(parentTokenID, scenarioID, scanner)
	c.m.UpdateExisting(idx, key, func(cur *ttlcache.Entry[redirectState]) {
		cur.Val.pageRaw = ""
	})
}

func (c *redirectPageTokenCache) recordPageAndMint(parentTokenID, scenarioID string, scanner bool, campaignID, targetID, pageRaw string, ttl time.Duration) {
	idx, key := redirectKey(parentTokenID, scenarioID, scanner)
	const perShard = (8192 + ttlcache.NumShards - 1) / ttlcache.NumShards
	c.m.Mutate(idx, key, perShard, 1, func(cur ttlcache.Entry[redirectState], ok bool, now time.Time) (ttlcache.Entry[redirectState], bool) {
		st := cur.Val
		if !ok || now.After(st.mintExp) {
			st.mintCount, st.mintExp = 0, now.Add(redirectMintWindow)
		}
		st.campaignID, st.targetID, st.pageRaw, st.pageExp, st.lastPageRaw = campaignID, targetID, pageRaw, now.Add(ttl), pageRaw
		st.mintCount++
		return ttlcache.Entry[redirectState]{Val: st, ExpiresAt: pick(st.pageExp.After(st.mintExp), st.pageExp, st.mintExp)}, true
	})
}

type compressedBody struct {
	body, gzip         []byte
	lenHdr, gzipLenHdr []string
}

func newCompressedBody(body []byte, compressible bool) compressedBody {
	cb := compressedBody{body: body, lenHdr: []string{strconv.Itoa(len(body))}}
	if compressible && len(body) >= 1024 {
		var buf bytes.Buffer
		buf.Grow(len(body) / 2)
		gz := util.GetGzipWriter(&buf)
		_, werr := gz.Write(body)
		cerr := gz.Close()
		util.PutGzipWriter(gz)
		if werr == nil && cerr == nil && buf.Len() > 0 && buf.Len() < len(body) {
			cb.gzip, cb.gzipLenHdr = buf.Bytes(), []string{strconv.Itoa(buf.Len())}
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
		if util.RequestAcceptsGzip(r) {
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
	cb := newCompressedBody(data, util.IsCompressibleContentType(contentType))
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
		for k, v := range c.entries {
			delete(c.entries, k)
			c.totalBytes -= int64(len(v.body) + len(v.gzip))
			if c.totalBytes+size <= assetCacheMaxTotalBytes {
				break
			}
		}
	}
	c.entries[key], c.totalBytes = blob, c.totalBytes+size
	return blob
}

type renderedRespKey struct {
	scenarioID, pageID, pageBehaviors, flowPrefix, eventPrefix, assetsPrefix, mountPrefix, tokenParam string
	cookieSession                                                                                     bool
	pageUpdatedNano                                                                                   int64
	contentLen                                                                                        int
}

type renderedRespEntry struct {
	compressedBody
	etag       string
	etagHeader []string
}

func (sr *Runner) cachedRenderedResp(key renderedRespKey, content string) *renderedRespEntry {
	key.contentLen = len(content)
	if ent, ok := sr.renderCache.Get(key); ok {
		return ent
	}
	body := []byte(content)
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	ent := &renderedRespEntry{newCompressedBody(body, true), etag, []string{etag}}
	sr.renderCache.SetBounded(key, ent, 512)
	return ent
}

type resolvedBehaviorsEntry struct {
	behaviors domaintracking.Behaviors
	err       error
}

func (sr *Runner) resolveBehaviors(pageRaw string) (domaintracking.Behaviors, error) {
	if ent, ok := sr.behaviorsCache.Get(pageRaw); ok {
		return ent.behaviors, ent.err
	}
	b, err := domaintracking.ResolveBehaviors(pageRaw)
	sr.behaviorsCache.SetBounded(pageRaw, resolvedBehaviorsEntry{b, err}, 256)
	return b, err
}

type ipWindowLimiter struct {
	ttlcache.Sharded[string, int]
	count, lastSweepNano atomic.Int64
}

func (sr *Runner) allowIP(kind int, key string) bool {
	spec := ipLimiterSpecs[kind]
	l := lazyInit(&sr.limiterMu, &sr.ipLimiters[kind], func() *ipWindowLimiter { return &ipWindowLimiter{} })
	h := ttlcache.FNV32a(key)
	hash := h ^ (h >> 6)
	allowed := false
	needSweep := false
	l.WithShard(hash, func(items *map[string]ttlcache.Entry[int], now time.Time) {
		_, ok := (*items)[key]
		if !ok && l.count.Load() >= 8192 {
			needSweep = true
			return
		}
		if !ok {
			if *items == nil {
				*items = make(map[string]ttlcache.Entry[int], 8)
			}
			(*items)[key] = ttlcache.Entry[int]{Val: 1, ExpiresAt: now.Add(spec.win)}
			l.count.Add(1)
			allowed = 1 <= spec.max
			return
		}
		e := (*items)[key]
		if !now.Before(e.ExpiresAt) {
			e = ttlcache.Entry[int]{Val: 0, ExpiresAt: now.Add(spec.win)}
		}
		e.Val++
		(*items)[key] = e
		allowed = e.Val <= spec.max
	})
	if !needSweep {
		return allowed
	}
	now := time.Now()
	if nowNano, last := now.UnixNano(), l.lastSweepNano.Load(); nowNano-last >= int64(time.Second) && l.lastSweepNano.CompareAndSwap(last, nowNano) {
		l.count.Add(-int64(l.Prune(nil)))
	}
	l.WithShard(hash, func(items *map[string]ttlcache.Entry[int], now time.Time) {
		e, ok := (*items)[key]
		if !ok && l.count.Load() >= 8192 {
			var evictKey string
			for k, v := range *items {
				if !now.Before(v.ExpiresAt) {
					evictKey = k
					break
				}
				if evictKey == "" {
					evictKey = k
				}
			}
			if evictKey != "" {
				delete(*items, evictKey)
				l.count.Add(-1)
			}
		}
		if !ok {
			if *items == nil {
				*items = make(map[string]ttlcache.Entry[int], 8)
			}
			e = ttlcache.Entry[int]{Val: 0, ExpiresAt: now.Add(spec.win)}
			l.count.Add(1)
		} else if !now.Before(e.ExpiresAt) {
			e = ttlcache.Entry[int]{Val: 0, ExpiresAt: now.Add(spec.win)}
		}
		e.Val++
		(*items)[key] = e
		allowed = e.Val <= spec.max
	})
	return allowed
}

func (sr *Runner) allowTokDigest(kind int, digest [32]byte) bool {
	const perShard = (10_000 + ttlcache.NumShards - 1) / ttlcache.NumShards
	t := lazyInit(&sr.limiterMu, &sr.tokThrottles[kind], func() *ttlcache.Sharded[[32]byte, struct{}] {
		return &ttlcache.Sharded[[32]byte, struct{}]{}
	})
	allowed := false
	t.Mutate(uint32(digest[0]), digest, perShard, perShard/10, func(cur ttlcache.Entry[struct{}], ok bool, now time.Time) (ttlcache.Entry[struct{}], bool) {
		if ok && now.Before(cur.ExpiresAt) {
			return cur, false
		}
		allowed = true
		return ttlcache.Entry[struct{}]{ExpiresAt: now.Add(tokThrottleMins[kind])}, true
	})
	return allowed
}

func (sr *Runner) allowTokRaw(kind int, raw string) bool {
	return sr.allowTokDigest(kind, sha256Digest(raw))
}
