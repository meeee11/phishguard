package util

import "sync"

type sfCall[V any] struct {
	wg  sync.WaitGroup
	val V
	err error
}

// Singleflight deduplicates concurrent in-flight computations for the same key.
// Unlike golang.org/x/sync/singleflight, it is generic, zero-dependency, and
// safe to embed by value.
type Singleflight[K comparable, V any] struct {
	mu sync.Mutex
	m  map[K]*sfCall[V]
}

// Do executes and returns the results of fn, ensuring that only one execution
// is in-flight for a given key at a time. Concurrent callers share the result.
func (g *Singleflight[K, V]) Do(key K, fn func() (V, error)) (V, error) {
	g.mu.Lock()
	if g.m == nil {
		g.m = make(map[K]*sfCall[V])
	}
	if c, ok := g.m[key]; ok {
		g.mu.Unlock()
		c.wg.Wait()
		return c.val, c.err
	}
	c := &sfCall[V]{}
	c.wg.Add(1)
	g.m[key] = c
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.m, key)
		g.mu.Unlock()
		c.wg.Done()
	}()

	c.val, c.err = fn()
	return c.val, c.err
}
