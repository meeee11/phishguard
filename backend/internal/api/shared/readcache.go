package shared

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"fishtool/internal/api/response"
	"fishtool/pkg/apperr"
)

var errReadCachePanicked = errors.New("cached computation panicked")

type (
	readCacheEntry struct {
		data      []byte
		scope     string
		expiresAt time.Time
	}
	readCacheSnap struct {
		epoch   uint64
		entries map[string]readCacheEntry
	}
	readCacheCall struct {
		wg                sync.WaitGroup
		epoch, scopeEpoch uint64
		data              []byte
		err               error
	}
	ReadCache struct {
		ttl        time.Duration
		maxEntries int
		epoch      atomic.Uint64
		snap       atomic.Pointer[readCacheSnap]
		mu         sync.Mutex
		scopeEpoch map[string]uint64
		inflight   map[string]*readCacheCall
	}
)

func NewReadCache(ttl time.Duration, maxEntries int) *ReadCache {
	if maxEntries <= 0 {
		maxEntries = 64
	}
	return &ReadCache{ttl: ttl, maxEntries: maxEntries}
}

func (c *ReadCache) lookup(key string, curEpoch uint64) ([]byte, bool) {
	if snap := c.snap.Load(); snap != nil && snap.epoch == curEpoch {
		if e, ok := snap.entries[key]; ok && time.Now().Before(e.expiresAt) {
			return e.data, true
		}
	}
	return nil, false
}

func (c *ReadCache) GetOrCompute(key, scope string, compute func() ([]byte, error)) ([]byte, error) {
	if c == nil || c.ttl <= 0 {
		return compute()
	}
	if data, ok := c.lookup(key, c.epoch.Load()); ok {
		return data, nil
	}
	c.mu.Lock()
	curEpoch, curScopeEpoch := c.epoch.Load(), c.scopeEpoch[scope]
	if data, ok := c.lookup(key, curEpoch); ok {
		c.mu.Unlock()
		return data, nil
	}
	if call, ok := c.inflight[key]; ok && call.epoch == curEpoch && call.scopeEpoch == curScopeEpoch {
		c.mu.Unlock()
		call.wg.Wait()
		return call.data, call.err
	}
	call := &readCacheCall{epoch: curEpoch, scopeEpoch: curScopeEpoch}
	call.wg.Add(1)
	if c.inflight == nil {
		c.inflight = make(map[string]*readCacheCall, 4)
	}
	c.inflight[key] = call
	c.mu.Unlock()

	var (
		data     []byte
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
	data, err = compute()

	c.mu.Lock()
	call.data, call.err = data, err
	if c.inflight[key] == call {
		delete(c.inflight, key)
	}
	if err == nil && c.epoch.Load() == curEpoch && c.scopeEpoch[scope] == curScopeEpoch {
		c.storeLocked(key, scope, data, curEpoch)
	}
	finished = true
	c.mu.Unlock()
	call.wg.Done()
	return data, err
}

func (c *ReadCache) ServeJSON(w http.ResponseWriter, r *http.Request, key, scope, encErr string, build func(context.Context) (any, error)) {
	data, err := c.GetOrCompute(key, scope, func() ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
		defer cancel()
		v, err := build(ctx)
		if err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(v)
		if err != nil {
			return nil, apperr.NewInternal(encErr, err)
		}
		return encoded, nil
	})
	if err != nil {
		response.WriteAppError(w, r, err)
		return
	}
	response.WriteRawJSON(w, http.StatusOK, data)
}

func (c *ReadCache) storeLocked(key, scope string, data []byte, epoch uint64) {
	now, old := time.Now(), c.snap.Load()
	next := make(map[string]readCacheEntry, 4)
	if old != nil && old.epoch == epoch {
		next = make(map[string]readCacheEntry, min(len(old.entries)+1, c.maxEntries))
		for k, v := range old.entries {
			if len(old.entries) < c.maxEntries || now.Before(v.expiresAt) {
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
	next[key] = readCacheEntry{data: data, scope: scope, expiresAt: now.Add(c.ttl)}
	c.snap.Store(&readCacheSnap{epoch: epoch, entries: next})
}

func (c *ReadCache) InvalidateAll() {
	if c != nil {
		c.epoch.Add(1)
	}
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
		next, matched := make(map[string]readCacheEntry, len(old.entries)), false
		for k, v := range old.entries {
			if v.scope == scope {
				matched = true
			} else {
				next[k] = v
			}
		}
		if matched {
			c.snap.Store(&readCacheSnap{epoch: curEpoch, entries: next})
		}
	}
}
