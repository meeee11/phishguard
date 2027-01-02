package ttlcache

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func TestShardedTTLAndEpoch(t *testing.T) {
	var c Sharded[string, int]
	h := FNV32a("k1")
	ep0 := c.Epoch(h)
	c.MutateEpoch(h, "k1", 8, 2, ep0, true, true, true, func(_ Entry[int], _ bool, now time.Time) (Entry[int], bool) {
		return Entry[int]{Val: 42, ExpiresAt: now.Add(time.Minute)}, true
	})
	if v, ok := c.Get(h, "k1"); !ok || v != 42 {
		t.Fatalf("got (%d, %v), want (42, true)", v, ok)
	}
	if c.Epoch(h) == ep0 {
		t.Fatal("expected epoch bump")
	}
	// Stale epoch write must be ignored.
	c.MutateEpoch(h, "k1", 8, 2, ep0, true, false, true, func(_ Entry[int], _ bool, now time.Time) (Entry[int], bool) {
		return Entry[int]{Val: 99, ExpiresAt: now.Add(time.Minute)}, true
	})
	if v, _ := c.Get(h, "k1"); v != 42 {
		t.Fatalf("stale epoch overwrote value: got %d", v)
	}
	c.UpdateExisting(h, "k1", func(e *Entry[int]) { e.Val = 77 })
	if v, _ := c.Get(h, "k1"); v != 77 {
		t.Fatalf("UpdateExisting got %d, want 77", v)
	}
	c.Delete(h, "k1")
	if _, ok := c.Get(h, "k1"); ok {
		t.Fatal("expected deleted key to be absent")
	}
}

func TestShardedFractionalEvictionAndExpiry(t *testing.T) {
	var c Sharded[string, int]
	// Put 12 keys into the same shard (hash=0) with perShard=8, evictFrac=2.
	for i := 0; i < 12; i++ {
		key := fmt.Sprintf("k%d", i)
		c.Mutate(0, key, 8, 2, func(_ Entry[int], _ bool, now time.Time) (Entry[int], bool) {
			return Entry[int]{Val: i, ExpiresAt: now.Add(time.Minute)}, true
		})
	}
	// Should retain most entries rather than wiping to 1.
	present := 0
	for i := 0; i < 12; i++ {
		if _, ok := c.Get(0, fmt.Sprintf("k%d", i)); ok {
			present++
		}
	}
	if present < 5 || present > 8 {
		t.Fatalf("fractional eviction retained %d entries, want 5..8", present)
	}

	// Expired entry returns false and is pruned.
	c.Mutate(1, "exp", 8, 2, func(_ Entry[int], _ bool, now time.Time) (Entry[int], bool) {
		return Entry[int]{Val: 1, ExpiresAt: now.Add(-time.Second)}, true
	})
	if removed := c.Prune(nil); removed != 1 {
		t.Fatalf("Prune removed %d, want 1", removed)
	}
}

func TestMapFractionalEvictionAndSweep(t *testing.T) {
	var m Map[int, int]
	for i := 0; i < 12; i++ {
		m.SetBounded(i, i*10, 8)
	}
	present := 0
	for i := 0; i < 12; i++ {
		if _, ok := m.Get(i); ok {
			present++
		}
	}
	if present < 5 || present > 8 {
		t.Fatalf("Map fractional eviction retained %d entries, want 5..8", present)
	}

	var ticks atomic.Int32
	stop := StartSweep(5*time.Millisecond, func() { ticks.Add(1) })
	time.Sleep(25 * time.Millisecond)
	stop()
	stop() // idempotent
	if ticks.Load() == 0 {
		t.Fatal("expected sweeper to tick at least once")
	}
}
