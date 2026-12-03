package network

import (
	"context"
	"sync"

	"golang.org/x/sync/semaphore"
)

// limiter bounds the operations running against one server.
//
// all admits every operation and is sized to the server's limit. transfers
// admits downloads only and is one smaller, so one permit is always left for
// a listing or stat. With a limit of 1 there is nothing to hold back.
type limiter struct {
	all       *semaphore.Weighted
	transfers *semaphore.Weighted

	mu    sync.Mutex
	limit int
}

func newLimiter(limit int) *limiter {
	return &limiter{
		limit:     limit,
		all:       semaphore.NewWeighted(int64(limit)),
		transfers: semaphore.NewWeighted(int64(transferShare(limit))),
	}
}

// transferShare is how many of limit permits transfers may hold.
func transferShare(limit int) int { return max(limit-1, 1) }

// acquire waits for a permit and returns the func that gives it back.
func (l *limiter) acquire(ctx context.Context, k kind) (release func(), err error) {
	if k == opTransfer {
		if err := l.transfers.Acquire(ctx, 1); err != nil {
			return nil, context.Cause(ctx)
		}
	}
	if err := l.all.Acquire(ctx, 1); err != nil {
		if k == opTransfer {
			l.transfers.Release(1)
		}
		return nil, context.Cause(ctx)
	}
	return func() {
		l.all.Release(1)
		if k == opTransfer {
			l.transfers.Release(1)
		}
	}, nil
}

// lower reduces the limit to n, if n is smaller. Two centers may declare the
// same machine with different limits; the lowest wins. The permits removed are
// taken out of circulation as running operations return them.
func (l *limiter) lower(n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n < 1 || n >= l.limit {
		return
	}
	retire := func(s *semaphore.Weighted, count int) {
		if count > 0 {
			go func() { _ = s.Acquire(context.Background(), int64(count)) }()
		}
	}
	retire(l.all, l.limit-n)
	retire(l.transfers, transferShare(l.limit)-transferShare(n))
	l.limit = n
}
