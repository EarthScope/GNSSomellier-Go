package discover

import (
	"context"

	"github.com/EarthScope/GNSSomellier-Go/internal/transport"
)

// Lister lists one directory on one host. It is the seam between the search
// and the network: the Finder decides which copies to ask and in what order,
// and a Lister only answers. Tests script it to observe that order.
type Lister interface {
	// List returns the entries in dir on addr, where addr is
	// transport.Address(hostname, protocol). A missing directory is reported as
	// transport.ErrNotFound.
	List(ctx context.Context, addr, dir string) ([]transport.Entry, error)
}

// PoolLister lists through a transport.Pool, which owns connections, per-host
// limits and circuit breakers.
func PoolLister(p *transport.Pool) Lister { return poolLister{p} }

type poolLister struct{ pool *transport.Pool }

func (l poolLister) List(ctx context.Context, addr, dir string) ([]transport.Entry, error) {
	host, err := l.pool.Host(addr)
	if err != nil {
		return nil, err
	}
	return host.List(ctx, dir)
}
