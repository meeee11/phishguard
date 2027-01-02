// Package ttlcache provides generic bounded and TTL-aware in-memory caches
// with fractional eviction to avoid full-clear cache stampedes.
package ttlcache

import (
	"maps"
	"sync"
	"sync/atomic"
	"time"
)

const NumShards = 64

// FNV32a computes a fast 32-bit FNV-1a hash suitable for shard selection.
func FNV32a(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h = (h ^ uint32(s[i])) * 16777619
	}
	return h
}

// Entry stores a cached value alongside an optional expiration timestamp.
// A zero ExpiresAt means the entry does not expire by time.
type Entry[V any] struct {
	Val       V
	ExpiresAt time.Time
}

func (e Entry[V]) expired(now time.Time) bool {
	return !e.ExpiresAt.IsZero() && now.After(e.ExpiresAt)
}

type shard[K comparable, V any] struct {
	mu    sync.RWMutex
	items map[K]Entry[V]
	epoch atomic.Uint64
	_     [16]byte // cache-line padding to reduce false sharing
}

// Sharded is a 64-shard concurrent TTL/bounded map. Its zero value is ready to use.
type Sharded[K comparable, V any] struct {
	shards [NumShards]shard[K, V]
}

func (s *Sharded[K, V]) shard(hash uint32) *shard[K, V] {
	return &s.shards[hash&(NumShards-1)]
}

func ensureShardCapLocked[K comparable, V any](sh *shard[K, V], now time.Time, perShard, evictFrac int, forceEvict bool) bool {
	if sh.items == nil {
		sh.items = make(map[K]Entry[V], 16)
		return true
	}
	if perShard <= 0 || len(sh.items) < perShard {
		return true
	}
	maps.DeleteFunc(sh.items, func(_ K, e Entry[V]) bool { return e.expired(now) })
	if len(sh.items) < perShard {
		return true
	}
	if !forceEvict {
		return false
	}
	drop := evictFrac
	if drop <= 0 {
		drop = max(perShard/8, 1)
	}
	target := max(perShard-drop, 0)
	for k := range sh.items {
		delete(sh.items, k)
		if len(sh.items) <= target {
			break
		}
	}
	return true
}

// Get returns a non-expired value for key, lazily removing expired entries.
func (s *Sharded[K, V]) Get(hash uint32, key K) (zero V, _ bool) {
	if s == nil {
		return zero, false
	}
	sh := s.shard(hash)
	sh.mu.RLock()
	e, ok := sh.items[key]
	sh.mu.RUnlock()
	if !ok {
		return zero, false
	}
	if !e.ExpiresAt.IsZero() {
		if now := time.Now(); now.After(e.ExpiresAt) {
			sh.mu.Lock()
			if cur, still := sh.items[key]; still && cur.expired(now) {
				delete(sh.items, key)
			}
			sh.mu.Unlock()
			return zero, false
		}
	}
	return e.Val, true
}

// Epoch returns the shard's current mutation counter.
func (s *Sharded[K, V]) Epoch(hash uint32) uint64 {
	if s == nil {
		return 0
	}
	return s.shard(hash).epoch.Load()
}

// Mutate runs fn under the shard's write lock, enforcing capacity limits first.
// When fn returns write=true, the returned Entry is stored for key.
func (s *Sharded[K, V]) Mutate(hash uint32, key K, perShard, evictFrac int, fn func(cur Entry[V], exists bool, now time.Time) (Entry[V], bool)) {
	s.MutateEpoch(hash, key, perShard, evictFrac, 0, false, false, true, fn)
}

// MutateEpoch is like Mutate with optional epoch validation, epoch bumping, and
// soft capacity enforcement (when forceEvict is false, inserts are skipped if the
// shard remains full after pruning expired entries).
func (s *Sharded[K, V]) MutateEpoch(hash uint32, key K, perShard, evictFrac int, expectedEpoch uint64, checkEpoch, bumpEpoch, forceEvict bool, fn func(cur Entry[V], exists bool, now time.Time) (Entry[V], bool)) {
	if s == nil {
		return
	}
	now, sh := time.Now(), s.shard(hash)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if checkEpoch && sh.epoch.Load() != expectedEpoch {
		return
	}
	cur, ok := sh.items[key]
	next, write := fn(cur, ok, now)
	if !write {
		return
	}
	if !ok && !ensureShardCapLocked(sh, now, perShard, evictFrac, forceEvict) {
		return
	}
	if sh.items == nil {
		sh.items = make(map[K]Entry[V], 16)
	}
	sh.items[key] = next
	if bumpEpoch {
		sh.epoch.Add(1)
	}
}

// UpdateExisting mutates an existing entry in place without creating or evicting keys.
func (s *Sharded[K, V]) UpdateExisting(hash uint32, key K, fn func(*Entry[V])) {
	if s == nil {
		return
	}
	sh := s.shard(hash)
	sh.mu.Lock()
	if cur, ok := sh.items[key]; ok {
		fn(&cur)
		sh.items[key] = cur
	}
	sh.mu.Unlock()
}

// WithShard executes fn while holding the write lock for key's shard.
func (s *Sharded[K, V]) WithShard(hash uint32, fn func(items *map[K]Entry[V], now time.Time)) {
	if s == nil {
		return
	}
	sh := s.shard(hash)
	sh.mu.Lock()
	fn(&sh.items, time.Now())
	sh.mu.Unlock()
}

// Delete removes key from its shard and bumps the shard epoch.
func (s *Sharded[K, V]) Delete(hash uint32, key K) {
	if s == nil {
		return
	}
	sh := s.shard(hash)
	sh.mu.Lock()
	sh.epoch.Add(1)
	delete(sh.items, key)
	sh.mu.Unlock()
}

// Prune removes expired entries and any entry for which match returns true.
func (s *Sharded[K, V]) Prune(match func(K, V) bool) int {
	if s == nil {
		return 0
	}
	removed, now := 0, time.Now()
	for i := range s.shards {
		sh := &s.shards[i]
		sh.mu.Lock()
		before := len(sh.items)
		maps.DeleteFunc(sh.items, func(k K, e Entry[V]) bool {
			return (match != nil && match(k, e.Val)) || e.expired(now)
		})
		removed += before - len(sh.items)
		sh.mu.Unlock()
	}
	return removed
}

// Map is a single-lock bounded map with fractional eviction (25% on cap).
type Map[K comparable, V any] struct {
	mu    sync.RWMutex
	items map[K]V
}

func (m *Map[K, V]) Get(key K) (zero V, _ bool) {
	m.mu.RLock()
	v, ok := m.items[key]
	m.mu.RUnlock()
	return v, ok
}

func (m *Map[K, V]) Clear() {
	m.mu.Lock()
	clear(m.items)
	m.mu.Unlock()
}

func (m *Map[K, V]) Delete(key K) {
	m.mu.Lock()
	delete(m.items, key)
	m.mu.Unlock()
}

func (m *Map[K, V]) DeleteFunc(pred func(K, V) bool) {
	m.mu.Lock()
	maps.DeleteFunc(m.items, pred)
	m.mu.Unlock()
}

func evictFractionLocked[K comparable, V any](items map[K]V, capLimit int) {
	if capLimit <= 0 || len(items) < capLimit {
		return
	}
	target := capLimit - max(capLimit/4, 1)
	for k := range items {
		delete(items, k)
		if len(items) <= target {
			break
		}
	}
}

func (m *Map[K, V]) UpdateAlive(capLimit int, alive func(V) bool, fn func(map[K]V)) {
	m.mu.Lock()
	if m.items == nil {
		m.items = make(map[K]V, 16)
	}
	if capLimit > 0 && len(m.items) >= capLimit {
		if alive != nil {
			maps.DeleteFunc(m.items, func(_ K, v V) bool { return !alive(v) })
		}
		evictFractionLocked(m.items, capLimit)
	}
	fn(m.items)
	m.mu.Unlock()
}

func (m *Map[K, V]) SetBounded(key K, val V, capLimit int) {
	m.mu.Lock()
	if m.items == nil {
		m.items = make(map[K]V, 16)
	} else if _, exists := m.items[key]; !exists {
		evictFractionLocked(m.items, capLimit)
	}
	m.items[key] = val
	m.mu.Unlock()
}

// StartSweep launches a periodic background sweeper and returns an idempotent stop function.
func StartSweep(interval time.Duration, fn func()) func() {
	stopCh := make(chan struct{})
	var wg sync.WaitGroup
	var once sync.Once
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-t.C:
				fn()
			}
		}
	}()
	return func() {
		once.Do(func() { close(stopCh) })
		wg.Wait()
	}
}
