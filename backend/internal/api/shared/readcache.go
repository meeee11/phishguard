package shared

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"phishguard/internal/api/response"
	"phishguard/internal/util"
	"phishguard/pkg/apperr"
)

var (
	errReadCachePanicked = errors.New("cached computation panicked")
	readCacheGzipPool    = sync.Pool{New: func() any {
		gw, _ := gzip.NewWriterLevel(io.Discard, 4)
		return gw
	}}
	readCacheGzipBufPool = sync.Pool{New: func() any {
		var buf bytes.Buffer
		buf.Grow(4096)
		return &buf
	}}
	readCacheJSONPool = sync.Pool{New: func() any {
		var buf bytes.Buffer
		buf.Grow(4096)
		return &buf
	}}
)

const readCacheMinGzipBytes = 1024

type (
	readCacheEntry struct {
		data       []byte
		gzipData   []byte
		etag       string
		scope      string
		expiresAt  time.Time
		staleUntil time.Time
	}
	readCacheSnap struct {
		epoch   uint64
		entries map[string]readCacheEntry
	}
	readCacheCall struct {
		wg                sync.WaitGroup
		epoch, scopeEpoch uint64
		entry             readCacheEntry
		err               error
	}
	ReadCache struct {
		ttl             time.Duration
		maxEntries      int
		epoch           atomic.Uint64
		snap            atomic.Pointer[readCacheSnap]
		mu              sync.Mutex
		scopeEpoch      map[string]uint64
		scopeLastInval  map[string]time.Time
		lastAllInval    time.Time
		inflight        map[string]*readCacheCall
	}
)

func NewReadCache(ttl time.Duration, maxEntries int) *ReadCache {
	if maxEntries <= 0 {
		maxEntries = 64
	}
	return &ReadCache{ttl: ttl, maxEntries: maxEntries}
}

func buildReadCacheEntry(data []byte, scope string, now time.Time, ttl time.Duration) readCacheEntry {
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	var gz []byte
	if len(data) >= readCacheMinGzipBytes {
		buf := readCacheGzipBufPool.Get().(*bytes.Buffer)
		buf.Reset()
		gw := readCacheGzipPool.Get().(*gzip.Writer)
		gw.Reset(buf)
		_, werr := gw.Write(data)
		cerr := gw.Close()
		gw.Reset(io.Discard)
		readCacheGzipPool.Put(gw)
		if werr == nil && cerr == nil && buf.Len() < len(data) {
			gz = bytes.Clone(buf.Bytes())
		}
		if buf.Cap() <= 256<<10 {
			buf.Reset()
			readCacheGzipBufPool.Put(buf)
		}
	}
	staleTTL := max(ttl*4, 6*time.Second)
	return readCacheEntry{
		data:       data,
		gzipData:   gz,
		etag:       etag,
		scope:      scope,
		expiresAt:  now.Add(ttl),
		staleUntil: now.Add(staleTTL),
	}
}

func (c *ReadCache) lookupEntry(key string, curEpoch uint64, now time.Time) (entry readCacheEntry, fresh, stale bool) {
	if snap := c.snap.Load(); snap != nil && snap.epoch == curEpoch {
		if e, ok := snap.entries[key]; ok {
			if now.Before(e.expiresAt) {
				return e, true, false
			}
			if now.Before(e.staleUntil) {
				return e, false, true
			}
		}
	}
	return readCacheEntry{}, false, false
}

func (c *ReadCache) getOrComputeEntry(key, scope string, compute func() ([]byte, error)) (readCacheEntry, error) {
	if c == nil || c.ttl <= 0 {
		data, err := compute()
		if err != nil {
			return readCacheEntry{}, err
		}
		return buildReadCacheEntry(data, scope, time.Now(), 0), nil
	}
	now := time.Now()
	curEpoch := c.epoch.Load()
	if e, fresh, stale := c.lookupEntry(key, curEpoch, now); fresh {
		return e, nil
	} else if stale {
		// Stale-While-Revalidate: serve slightly stale snapshot immediately and
		// coalesce at most one background refresh so live traffic never stalls.
		c.triggerBackgroundRefresh(key, scope, curEpoch, compute)
		return e, nil
	}
	return c.computeSync(key, scope, compute)
}

func (c *ReadCache) triggerBackgroundRefresh(key, scope string, curEpoch uint64, compute func() ([]byte, error)) {
	c.mu.Lock()
	if c.epoch.Load() != curEpoch {
		c.mu.Unlock()
		return
	}
	curScopeEpoch := c.scopeEpoch[scope]
	if _, busy := c.inflight[key]; busy {
		c.mu.Unlock()
		return
	}
	call := &readCacheCall{epoch: curEpoch, scopeEpoch: curScopeEpoch}
	call.wg.Add(1)
	if c.inflight == nil {
		c.inflight = make(map[string]*readCacheCall, 4)
	}
	c.inflight[key] = call
	c.mu.Unlock()

	go c.runCall(key, scope, curEpoch, curScopeEpoch, call, compute)
}

func (c *ReadCache) computeSync(key, scope string, compute func() ([]byte, error)) (readCacheEntry, error) {
	c.mu.Lock()
	now := time.Now()
	curEpoch, curScopeEpoch := c.epoch.Load(), c.scopeEpoch[scope]
	if e, fresh, _ := c.lookupEntry(key, curEpoch, now); fresh {
		c.mu.Unlock()
		return e, nil
	}
	if call, ok := c.inflight[key]; ok && call.epoch == curEpoch && call.scopeEpoch == curScopeEpoch {
		c.mu.Unlock()
		call.wg.Wait()
		return call.entry, call.err
	}
	call := &readCacheCall{epoch: curEpoch, scopeEpoch: curScopeEpoch}
	call.wg.Add(1)
	if c.inflight == nil {
		c.inflight = make(map[string]*readCacheCall, 4)
	}
	c.inflight[key] = call
	c.mu.Unlock()

	return c.runCall(key, scope, curEpoch, curScopeEpoch, call, compute)
}

func (c *ReadCache) runCall(key, scope string, curEpoch, curScopeEpoch uint64, call *readCacheCall, compute func() ([]byte, error)) (readCacheEntry, error) {
	var (
		entry    readCacheEntry
		err      error
		finished bool
	)
	defer func() {
		if !finished {
			c.mu.Lock()
			call.err = errReadCachePanicked
			if c.inflight[key] == call {
				delete(c.inflight, key)
			}
			c.mu.Unlock()
			call.wg.Done()
		}
	}()
	data, err := compute()
	if err == nil {
		entry = buildReadCacheEntry(data, scope, time.Now(), c.ttl)
	}

	c.mu.Lock()
	call.entry, call.err = entry, err
	if c.inflight[key] == call {
		delete(c.inflight, key)
	}
	if err == nil && c.epoch.Load() == curEpoch && c.scopeEpoch[scope] == curScopeEpoch {
		c.storeLocked(key, entry, curEpoch)
	}
	finished = true
	c.mu.Unlock()
	call.wg.Done()
	return entry, err
}

func encodeJSONNoEscape(v any) ([]byte, error) {
	buf := readCacheJSONPool.Get().(*bytes.Buffer)
	buf.Reset()
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	if err != nil {
		if buf.Cap() <= 256<<10 {
			readCacheJSONPool.Put(buf)
		}
		return nil, err
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte{'\n'})
	out := make([]byte, len(raw))
	copy(out, raw)
	if buf.Cap() <= 256<<10 {
		readCacheJSONPool.Put(buf)
	}
	return out, nil
}

func (c *ReadCache) ServeJSON(w http.ResponseWriter, r *http.Request, key, scope, encErr string, build func(context.Context) (any, error)) {
	entry, err := c.getOrComputeEntry(key, scope, func() ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
		defer cancel()
		v, err := build(ctx)
		if err != nil {
			return nil, err
		}
		encoded, err := encodeJSONNoEscape(v)
		if err != nil {
			return nil, apperr.NewInternal(encErr, err)
		}
		return encoded, nil
	})
	if err != nil {
		response.WriteAppError(w, r, err)
		return
	}
	hdr := w.Header()
	if entry.etag != "" {
		hdr.Set("ETag", entry.etag)
		hdr.Set("Cache-Control", "private, no-cache")
		if util.ETagMatches(r.Header.Get("If-None-Match"), entry.etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if len(entry.gzipData) > 0 && util.RequestAcceptsGzip(r) {
		hdr.Set("Content-Type", "application/json; charset=utf-8")
		hdr.Set("Content-Encoding", "gzip")
		hdr.Add("Vary", "Accept-Encoding")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(entry.gzipData)
		return
	}
	response.WriteRawJSON(w, http.StatusOK, entry.data)
}

func (c *ReadCache) storeLocked(key string, entry readCacheEntry, epoch uint64) {
	now, old := time.Now(), c.snap.Load()
	next := make(map[string]readCacheEntry, 4)
	if old != nil && old.epoch == epoch {
		next = make(map[string]readCacheEntry, min(len(old.entries)+1, c.maxEntries))
		for k, v := range old.entries {
			if len(old.entries) < c.maxEntries || now.Before(v.staleUntil) {
				next[k] = v
			}
		}
		if len(next) >= c.maxEntries {
			// Evict oldest ~25% entries by expiry instead of discarding the entire cache.
			type keyedExp struct {
				k   string
				exp time.Time
			}
			order := make([]keyedExp, 0, len(next))
			for k, v := range next {
				if k != key {
					order = append(order, keyedExp{k: k, exp: v.expiresAt})
				}
			}
			slices.SortFunc(order, func(a, b keyedExp) int {
				return cmp.Or(a.exp.Compare(b.exp), cmp.Compare(a.k, b.k))
			})
			evictN := max(len(next)-c.maxEntries+1, c.maxEntries/4)
			for i := 0; i < evictN && i < len(order); i++ {
				delete(next, order[i].k)
			}
		}
	}
	next[key] = entry
	c.snap.Store(&readCacheSnap{epoch: epoch, entries: next})
}

func (c *ReadCache) InvalidateAll() {
	if c != nil {
		c.epoch.Add(1)
	}
}

// InvalidateAllThrottled invalidates immediately when quiet and cached entries
// exist, but suppresses repeated global wipes within minInterval so
// high-frequency activity bursts cannot collapse singleflight.
func (c *ReadCache) InvalidateAllThrottled(minInterval time.Duration) {
	if c == nil {
		return
	}
	snap := c.snap.Load()
	if snap == nil || snap.epoch != c.epoch.Load() || len(snap.entries) == 0 {
		return
	}
	now := time.Now()
	c.mu.Lock()
	if !c.lastAllInval.IsZero() && now.Sub(c.lastAllInval) < minInterval {
		c.mu.Unlock()
		return
	}
	c.lastAllInval = now
	c.mu.Unlock()
	c.epoch.Add(1)
}

// InvalidateScopeThrottled invalidates scope immediately when quiet and cached
// entries exist for scope, while capping invalidation frequency to once per
// minInterval under event storms.
func (c *ReadCache) InvalidateScopeThrottled(scope string, minInterval time.Duration) {
	if c == nil {
		return
	}
	if scope == "" {
		c.InvalidateAllThrottled(minInterval)
		return
	}
	snap := c.snap.Load()
	if snap == nil || snap.epoch != c.epoch.Load() {
		return
	}
	hasScope := false
	for _, e := range snap.entries {
		if e.scope == scope {
			hasScope = true
			break
		}
	}
	if !hasScope {
		return
	}
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.scopeLastInval == nil {
		c.scopeLastInval = make(map[string]time.Time, 8)
	}
	if last, ok := c.scopeLastInval[scope]; ok && now.Sub(last) < minInterval {
		return
	}
	c.scopeLastInval[scope] = now
	if len(c.scopeLastInval) > c.maxEntries*8 {
		clear(c.scopeLastInval)
		c.scopeLastInval[scope] = now
	}
	c.invalidateScopeLocked(scope)
}

func (c *ReadCache) InvalidateScope(scope string) {
	if c == nil {
		return
	}
	if scope == "" {
		c.InvalidateAll()
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalidateScopeLocked(scope)
}

func (c *ReadCache) invalidateScopeLocked(scope string) {
	if c.scopeEpoch == nil {
		c.scopeEpoch = make(map[string]uint64, 8)
	}
	c.scopeEpoch[scope]++
	if len(c.scopeEpoch) > c.maxEntries*8 {
		c.epoch.Add(1)
		clear(c.scopeEpoch)
		return
	}
	curEpoch := c.epoch.Load()
	if old := c.snap.Load(); old != nil && old.epoch == curEpoch {
		matched := false
		for _, v := range old.entries {
			if v.scope == scope {
				matched = true
				break
			}
		}
		if !matched {
			return
		}
		next := make(map[string]readCacheEntry, len(old.entries))
		for k, v := range old.entries {
			if v.scope != scope {
				next[k] = v
			}
		}
		c.snap.Store(&readCacheSnap{epoch: curEpoch, entries: next})
	}
}
