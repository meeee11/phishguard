package util

import (
	"context"
	"sync"
)

type sfCall[V any] struct {
	done     chan struct{}
	val      V
	err      error
	panicked bool
	panicVal any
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
	return g.DoCtx(context.Background(), key, fn)
}

// DoCtx is like Do, except concurrent waiters abort early if ctx is canceled
// while the leader computation continues independently.
func (g *Singleflight[K, V]) DoCtx(ctx context.Context, key K, fn func() (V, error)) (V, error) {
	g.mu.Lock()
	if g.m == nil {
		g.m = make(map[K]*sfCall[V])
	}
	if c, ok := g.m[key]; ok {
		g.mu.Unlock()
		select {
		case <-c.done:
			if c.panicked {
				panic(c.panicVal)
			}
			return c.val, c.err
		case <-ctx.Done():
			var zero V
			return zero, ctx.Err()
		}
	}
	c := &sfCall[V]{done: make(chan struct{})}
	g.m[key] = c
	g.mu.Unlock()

	normalReturn := false
	defer func() {
		if !normalReturn {
			c.panicked = true
			c.panicVal = recover()
		}
		g.mu.Lock()
		delete(g.m, key)
		g.mu.Unlock()
		close(c.done)
		if !normalReturn {
			panic(c.panicVal)
		}
	}()

	c.val, c.err = fn()
	normalReturn = true
	return c.val, c.err
}
