package network

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/puddle/v2"
)

// connIdleTTL discards a pooled connection idle for longer than this rather
// than risk handing out one the server has already dropped. It is below
// typical server idle limits.
const connIdleTTL = 45 * time.Second

// pooledConn is a stateful connection that serves one operation at a time.
type pooledConn interface {
	// abort unblocks any call in progress on the connection. It must be safe
	// to call from another goroutine. The connection is discarded afterwards.
	abort()
	// close releases the connection.
	close()
}

// connPool keeps the connections of a protocol whose connections are stateful
// and serve one operation at a time: FTP and SFTP. HTTP and object stores
// have none.
//
// The pool is the same size as the server's limiter, which has already
// admitted every caller, so the pool never queues anyone: it only chooses
// between an idle connection and dialing a new one.
type connPool[C pooledConn] struct {
	pool *puddle.Pool[C]
	srv  *server
}

// newConnPool returns a pool of at most size connections opened with dial.
// dial is given a deadline of timeout.
func newConnPool[C pooledConn](size int, timeout time.Duration, srv *server, dial func(context.Context) (C, error)) (*connPool[C], error) {
	p := &connPool[C]{srv: srv}
	pool, err := puddle.NewPool(&puddle.Config[C]{
		MaxSize: int32(size),
		// The pool calls the constructor with a context that is not cancelled
		// when the caller that prompted it gives up, so a dial always runs to
		// a real outcome and the connection, if it comes up, is there for the
		// next caller.
		Constructor: func(ctx context.Context) (C, error) {
			ctx, cancel := context.WithTimeoutCause(ctx, timeout, ErrTimeout)
			defer cancel()
			c, err := dial(ctx)
			if err != nil {
				srv.stats.dialFailures.Add(1)
				if ctx.Err() != nil {
					err = fmt.Errorf("%w (%w)", context.Cause(ctx), err)
				}
				var zero C
				return zero, err
			}
			srv.stats.dials.Add(1)
			return c, nil
		},
		Destructor: func(c C) { c.close() },
	})
	if err != nil {
		return nil, &localError{err}
	}
	p.pool = pool
	return p, nil
}

// with runs fn on a pooled connection. The connection goes back to the pool
// only if fn left it in a known state; anything other than success or a
// definite "not found" may have left it mid-protocol, and a fresh connection
// is cheaper than a wedged one.
//
// The protocols pooled here have calls that do not consult the context, so
// the connection is aborted when ctx ends, which is what unblocks them.
func (p *connPool[C]) with(ctx context.Context, fn func(C) error) error {
	var res *puddle.Resource[C]
	for {
		var err error
		res, err = p.pool.Acquire(ctx)
		if err != nil {
			switch {
			case ctx.Err() != nil:
				return context.Cause(ctx)
			case errors.Is(err, puddle.ErrClosedPool):
				return ErrClosed
			}
			return err
		}
		if res.IdleDuration() <= connIdleTTL {
			break
		}
		p.srv.stats.expired.Add(1)
		res.Destroy()
	}

	c := res.Value()
	stop := context.AfterFunc(ctx, c.abort)
	err := fn(c)
	aborted := !stop()
	if aborted {
		p.srv.stats.aborts.Add(1)
	}
	if !aborted && (err == nil || errors.Is(err, ErrNotFound)) {
		res.Release()
	} else {
		res.Destroy()
	}
	return err
}

// close closes every pooled connection. It waits for connections in use to be
// returned.
func (p *connPool[C]) close() { p.pool.Close() }
