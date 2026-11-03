// Package flight deduplicates concurrent calls for the same key and caches
// successful results.
//
// It replaces the singleflight + map + mutex combination the transport used for
// directory listings, and fixes two problems with it:
//
//   - singleflight.Do runs the shared call on the first caller's context. If
//     that caller is cancelled or times out, every other caller waiting on the
//     same key receives its error, even though their own contexts are fine.
//   - The result cache was a separate structure, consulted before the call and
//     written after it, so the two could disagree.
//
// Here the shared call runs on a context detached from any single caller and is
// cancelled only when the last waiter leaves. Each waiter can give up on its own
// without affecting the others.
package flight

import (
	"context"
	"sync"
	"time"
)

// Forever is a TTL under which cached results never expire. Batch runs use it so
// that a directory listed once is not listed again for the rest of the run.
const Forever time.Duration = -1

// Group deduplicates and caches calls keyed by K. The zero value is not usable;
// construct with New.
type Group[K comparable, V any] struct {
	ttl time.Duration

	mu    sync.Mutex
	calls map[K]*call[V]
	cache map[K]entry[V]
}

type call[V any] struct {
	done    chan struct{}
	val     V
	err     error
	waiters int
	cancel  context.CancelFunc
}

type entry[V any] struct {
	val V
	at  time.Time
}

// New returns a Group whose successful results are cached for ttl. A ttl of zero
// disables caching, so only concurrent calls are shared; Forever never expires.
func New[K comparable, V any](ttl time.Duration) *Group[K, V] {
	return &Group[K, V]{
		ttl:   ttl,
		calls: make(map[K]*call[V]),
		cache: make(map[K]entry[V]),
	}
}

// Do returns the cached value for key if it is fresh, joins a call already in
// flight for key, or starts fn.
//
// fn receives a context that carries ctx's values but not its cancellation. It is
// cancelled only once every caller waiting on it has returned, so a caller that
// gives up early never cuts off the others. Errors are returned to every waiter
// and never cached.
func (g *Group[K, V]) Do(ctx context.Context, key K, fn func(context.Context) (V, error)) (V, error) {
	g.mu.Lock()
	if e, ok := g.cache[key]; ok && g.fresh(e) {
		g.mu.Unlock()
		return e.val, nil
	}
	c, ok := g.calls[key]
	if !ok {
		callCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		c = &call[V]{done: make(chan struct{}), cancel: cancel}
		g.calls[key] = c
		go g.run(callCtx, key, c, fn)
	}
	c.waiters++
	g.mu.Unlock()

	select {
	case <-c.done:
		return c.val, c.err
	case <-ctx.Done():
		g.leave(key, c)
		var zero V
		return zero, context.Cause(ctx)
	}
}

// leave records that a waiter has given up. The last one to leave cancels the
// call and unregisters it, so a caller arriving afterwards starts a fresh call
// instead of joining one that is already being torn down.
func (g *Group[K, V]) leave(key K, c *call[V]) {
	g.mu.Lock()
	defer g.mu.Unlock()
	c.waiters--
	if c.waiters > 0 {
		return
	}
	if g.calls[key] == c {
		delete(g.calls, key)
	}
	c.cancel()
}

func (g *Group[K, V]) run(ctx context.Context, key K, c *call[V], fn func(context.Context) (V, error)) {
	val, err := fn(ctx)

	g.mu.Lock()
	// The call may already have been abandoned and replaced; only the current
	// registration may publish to the cache.
	if g.calls[key] == c {
		delete(g.calls, key)
		if err == nil && g.ttl != 0 {
			g.cache[key] = entry[V]{val: val, at: time.Now()}
		}
	}
	c.val, c.err = val, err
	close(c.done)
	g.mu.Unlock()
	c.cancel()
}

// Forget drops any cached result for key, so the next Do calls fn again. A call
// already in flight is unaffected.
func (g *Group[K, V]) Forget(key K) {
	g.mu.Lock()
	delete(g.cache, key)
	g.mu.Unlock()
}

func (g *Group[K, V]) fresh(e entry[V]) bool {
	return g.ttl == Forever || time.Since(e.at) < g.ttl
}
