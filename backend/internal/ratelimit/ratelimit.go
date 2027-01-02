// Package ratelimit provides fixed-window counters and bounded eviction maps.
package ratelimit

import "time"

type FixedWindow struct {
	Count        int
	WindowStart  time.Time
	BlockedUntil time.Time
	LastSeen     time.Time
}

func (w *FixedWindow) Blocked(now time.Time) bool { return w.BlockedUntil.After(now) }
func (w *FixedWindow) WindowExpired(now time.Time, window time.Duration) bool {
	return now.Sub(w.WindowStart) >= window
}
func (w *FixedWindow) Block(now time.Time, d time.Duration) { w.BlockedUntil = now.Add(d) }
func (w *FixedWindow) ClearBlock()                          { w.BlockedUntil, w.Count = time.Time{}, 0 }

func (w *FixedWindow) Bump(now time.Time, window time.Duration) int {
	if w.WindowStart.IsZero() || w.WindowExpired(now, window) {
		w.Count, w.WindowStart = 0, now
	}
	w.Count++
	w.LastSeen = now
	return w.Count
}

type Map[V any] struct {
	entries  map[string]V
	capacity int
}

func NewMap[V any](capacity int) *Map[V] {
	return &Map[V]{entries: make(map[string]V), capacity: capacity}
}

func (m *Map[V]) Get(key string) (V, bool) {
	var zero V
	if m == nil {
		return zero, false
	}
	v, ok := m.entries[key]
	return v, ok
}

func (m *Map[V]) Put(key string, v V) {
	if m == nil {
		return
	}
	if m.entries == nil {
		m.entries = make(map[string]V)
	}
	m.entries[key] = v
}

func (m *Map[V]) Delete(key string) {
	if m != nil {
		delete(m.entries, key)
	}
}

func (m *Map[V]) DeleteFunc(pred func(string, V) bool) {
	if m == nil || pred == nil {
		return
	}
	for k, v := range m.entries {
		if pred(k, v) {
			delete(m.entries, k)
		}
	}
}

func (m *Map[V]) Cap() int {
	if m == nil {
		return 0
	}
	return m.capacity
}

func (m *Map[V]) Evict(expired, protected func(V) bool) {
	if m == nil || len(m.entries) <= m.capacity {
		return
	}
	m.EvictExpired(expired)
	for key, v := range m.entries {
		if len(m.entries) <= m.capacity {
			return
		}
		if protected == nil || !protected(v) {
			delete(m.entries, key)
		}
	}
	hardCap := m.capacity * 2
	for key := range m.entries {
		if len(m.entries) <= hardCap {
			return
		}
		delete(m.entries, key)
	}
}

func (m *Map[V]) EvictExpired(expired func(V) bool) {
	if m == nil || expired == nil {
		return
	}
	for key, v := range m.entries {
		if expired(v) {
			delete(m.entries, key)
		}
	}
}
