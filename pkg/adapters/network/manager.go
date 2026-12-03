package network

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
)

// Manager reads from servers, and manages every connection to them: one
// Manager is shared by everything in a program that talks to a server, so
// each server has one connection limit, one pool, one health record and one
// set of kept listings, whoever is asking. Construct one with New and Close
// it when done. It is safe for concurrent use.
type Manager struct {
	opts   Options
	health *health
	// http is the client every HTTP server uses: one cookie jar and one set
	// of credentials per Manager.
	http *http.Client

	mu      sync.Mutex
	servers map[string]*server
	closed  bool
}

// New constructs a Manager.
func New(o Options) *Manager {
	o = o.withDefaults()
	return &Manager{
		opts: o, health: openHealth(o.HealthFile),
		http:    newHTTPClient(o.Credentials),
		servers: map[string]*server{},
	}
}

// List returns the entries in dir on srv whose names start with prefix; an
// empty prefix returns them all. Object stores filter on the server, which is
// much cheaper for a large directory; other protocols list the directory and
// filter here. Identical concurrent listings share one request, and a
// successful listing is kept for the life of the Manager.
func (c *Manager) List(ctx context.Context, srv catalog.Server, dir, prefix string) ([]Entry, error) {
	s, err := c.server(srv)
	if err != nil {
		return nil, err
	}
	return s.list(ctx, under(srv, dir), prefix)
}

// Stat returns metadata for file on srv.
func (c *Manager) Stat(ctx context.Context, srv catalog.Server, file string) (Entry, error) {
	s, err := c.server(srv)
	if err != nil {
		return Entry{}, err
	}
	return s.stat(ctx, under(srv, file))
}

// Fetch copies file on srv into w. A transfer that receives nothing for
// Options.StallTimeout fails with ErrStalled; one that keeps receiving data
// may take as long as it needs. A failed transfer is retried, from the start,
// only when w is a Rewinder.
func (c *Manager) Fetch(ctx context.Context, srv catalog.Server, file string, w io.Writer) (int64, error) {
	s, err := c.server(srv)
	if err != nil {
		return 0, err
	}
	return s.fetch(ctx, under(srv, file), w)
}

// Down reports whether srv is being skipped because it failed to answer.
// Operations on a down server fail at once with ErrServerDown.
func (c *Manager) Down(srv catalog.Server) bool {
	return srv.Protocol != catalog.File && c.health.down(serverKey(srv))
}

// AnsweredSince reports whether srv has answered at or after t: opened the
// connection an operation needed to exchange data, or completed an operation,
// success or "not found". A login alone does not count, since a server can
// accept one and then never open a data connection. A File server always
// answers.
func (c *Manager) AnsweredSince(srv catalog.Server, t time.Time) bool {
	if srv.Protocol == catalog.File {
		return true
	}
	c.mu.Lock()
	s := c.servers[serverKey(srv)]
	c.mu.Unlock()
	return s != nil && s.answeredSince(t)
}

// Stats snapshots the activity of every server used so far, sorted by address.
func (c *Manager) Stats() []ServerStats {
	c.mu.Lock()
	out := make([]ServerStats, 0, len(c.servers))
	for _, s := range c.servers {
		out = append(out, s.snapshot())
	}
	c.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Addr < out[j].Addr })
	return out
}

// Close waits for operations in progress to finish, releases connections, and
// saves the health record. Cancel the operations' contexts first to end them
// early.
func (c *Manager) Close() error {
	c.mu.Lock()
	c.closed = true
	servers := make([]*server, 0, len(c.servers))
	for _, s := range c.servers {
		servers = append(servers, s)
	}
	c.mu.Unlock()

	var errs []error
	for _, s := range servers {
		errs = append(errs, s.close())
	}
	errs = append(errs, c.health.save())
	return errors.Join(errs...)
}

// server returns the shared state for srv, creating it on first use.
func (c *Manager) server(srv catalog.Server) (*server, error) {
	key := serverKey(srv)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrClosed
	}
	if s, ok := c.servers[key]; ok {
		s.lim.lower(limitOf(srv))
		return s, nil
	}
	s, err := newServer(srv, key, c.opts, c.health, c.http)
	if err != nil {
		return nil, err
	}
	c.servers[key] = s
	return s, nil
}

// serverKey identifies the machine a server names. Servers with the same
// protocol and host share a limiter, health and listings whichever centers
// declare them. A File server is its directory.
func serverKey(srv catalog.Server) string {
	if srv.Protocol == catalog.File {
		return "file://" + srv.Base
	}
	return srv.Protocol.String() + "://" + srv.Host
}

// under returns p as a path from the server root: below the server's base
// path, when it has one. A File server's backend is already rooted at its
// directory.
func under(srv catalog.Server, p string) string {
	if srv.Base == "" || srv.Protocol == catalog.File {
		return p
	}
	return "/" + srv.Base + "/" + strings.TrimLeft(p, "/")
}

// counters are updated from every operation goroutine, so they are atomics.
type counters struct {
	dials        atomic.Int64
	dialFailures atomic.Int64
	expired      atomic.Int64
	aborts       atomic.Int64
	listings     atomic.Int64
	retries      atomic.Int64
	stalls       atomic.Int64
	wait         atomic.Int64 // nanoseconds
	bytes        atomic.Int64
}

// ServerStats is a snapshot of one server's activity.
type ServerStats struct {
	// Addr is the server's protocol and host.
	Addr string
	// Dials counts connections opened and DialFailures those that could not
	// be; Expired counts pooled connections discarded for sitting idle; Aborts
	// counts operations interrupted mid-flight. Only FTP and SFTP hold connections, so
	// these are zero for other protocols.
	Dials, DialFailures, Expired, Aborts int64
	// Listings counts directory listings sent to the server, retries
	// included. Requests answered from a kept listing, shared with a
	// concurrent caller, or refused for a down server are not.
	Listings int64
	// Retries counts attempts after the first; Stalls counts transfers ended
	// for making no progress.
	Retries, Stalls int64
	// Wait is the total time operations spent queued for the server's limit.
	// A large value means the limit is the bottleneck.
	Wait time.Duration
	// Bytes is how many bytes were transferred from the server.
	Bytes int64
	// Down reports the server is being skipped.
	Down bool
}

func (s *server) snapshot() ServerStats {
	c := &s.stats
	return ServerStats{
		Addr:         s.key,
		Dials:        c.dials.Load(),
		DialFailures: c.dialFailures.Load(),
		Expired:      c.expired.Load(),
		Aborts:       c.aborts.Load(),
		Listings:     c.listings.Load(),
		Retries:      c.retries.Load(),
		Stalls:       c.stalls.Load(),
		Wait:         time.Duration(c.wait.Load()),
		Bytes:        c.bytes.Load(),
		Down:         s.health != nil && s.health.down(s.key),
	}
}
