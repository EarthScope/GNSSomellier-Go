package network

import (
	"context"
	"sync"
)

// shared runs a call once per key. Callers that ask for the same key while a
// call is running join it, and a call that succeeds is kept, so later callers
// get its result without running anything. It is how identical concurrent
// listings share one request and how a listing is kept for the life of the
// Manager.
//
// The call does not run on any one caller's context: it carries the first
// caller's values, and is cancelled only when every caller waiting on it has
// given up. So one caller timing out never fails the others, which is what
// singleflight.Do would do. Errors go to every waiter and are never kept.
type shared[K comparable, V any] struct {
	mu    sync.Mutex
	calls map[K]*sharedCall[V]
	kept  map[K]V
}

type sharedCall[V any] struct {
	done    chan struct{}
	val     V
	err     error
	waiters int
	cancel  context.CancelFunc
}

func newShared[K comparable, V any]() *shared[K, V] {
	return &shared[K, V]{calls: map[K]*sharedCall[V]{}, kept: map[K]V{}}
}

// do returns the kept value for key, joins a call already running for key, or
// starts fn.
func (g *shared[K, V]) do(ctx context.Context, key K, fn func(context.Context) (V, error)) (V, error) {
	g.mu.Lock()
	if v, ok := g.kept[key]; ok {
		g.mu.Unlock()
		return v, nil
	}
	c, ok := g.calls[key]
	if !ok {
		callCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		c = &sharedCall[V]{done: make(chan struct{}), cancel: cancel}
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
func (g *shared[K, V]) leave(key K, c *sharedCall[V]) {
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

func (g *shared[K, V]) run(ctx context.Context, key K, c *sharedCall[V], fn func(context.Context) (V, error)) {
	val, err := fn(ctx)

	g.mu.Lock()
	// The call may already have been abandoned and replaced; only the current
	// registration may keep its result.
	if g.calls[key] == c {
		delete(g.calls, key)
		if err == nil {
			g.kept[key] = val
		}
	}
	c.val, c.err = val, err
	close(c.done)
	g.mu.Unlock()
	c.cancel()
}
