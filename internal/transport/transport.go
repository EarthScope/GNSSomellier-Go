// Package transport lists and fetches files over FTP, FTPS, HTTP(S) and the
// local filesystem behind one interface.
//
// It replaces the fsspec-backed ConnectionPoolFactory. The differences that
// matter operationally:
//
//   - Every call takes a context. The Python code has no cancellation at all:
//     a stalled FTP listing occupies a pool thread until the socket times out,
//     and there is no way to abandon an in-flight search.
//   - Concurrent requests for the same directory collapse into one network
//     call. Python's cache is check-then-act, so N goroutines asking for the
//     same directory at once all hit the server.
//   - The listing cache has a TTL. Python's cache lives as long as the
//     process, so a long-running worker never observes newly published files.
//   - Per-host concurrency is a real limit shared by listings and downloads.
//     Python's semaphore only bounds connection checkout, so a burst of
//     downloads can still exceed what a center tolerates.
package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"
	"golang.org/x/sync/singleflight"
)

// Entry is one item in a directory listing.
type Entry struct {
	Name    string
	Size    int64
	IsDir   bool
	ModTime time.Time
}

// Driver is a protocol implementation. A driver may be stateful (FTP holds a
// control connection) or stateless (HTTP, local files).
type Driver interface {
	// List returns the entries directly under dir.
	List(ctx context.Context, dir string) ([]Entry, error)
	// Stat returns metadata for one file without transferring it.
	Stat(ctx context.Context, file string) (Entry, error)
	// Fetch copies file to w and reports how many bytes were written.
	Fetch(ctx context.Context, file string, w io.Writer) (int64, error)
	// Close releases any connection the driver holds.
	Close() error
}

// ErrNotFound reports a path the server says does not exist. It is distinct
// from a transport failure so callers can tell "no data for this day" from
// "the center is down".
var ErrNotFound = errors.New("not found")

// ErrUnsupported reports a protocol with no driver.
var ErrUnsupported = errors.New("unsupported protocol")

// dialer opens a fresh driver for a host.
type dialer func(ctx context.Context, h *Host) (Driver, error)

// Options configures a Pool.
type Options struct {
	// PerHost caps concurrent operations against any single host. Centers vary
	// widely in tolerance: CDDIS throttles anonymous FTPS aggressively, while
	// COD and GFZ handle 6-8 comfortably.
	PerHost int
	// Total caps concurrent operations across all hosts.
	Total int
	// CacheTTL is how long a directory listing stays fresh. Zero disables
	// caching.
	CacheTTL time.Duration
	// Timeout bounds a single operation. Zero means no per-operation deadline
	// beyond the caller's context.
	Timeout time.Duration
	// Retries is the number of additional attempts after a retryable failure.
	Retries int
}

func (o Options) withDefaults() Options {
	if o.PerHost <= 0 {
		o.PerHost = 4
	}
	if o.Total <= 0 {
		o.Total = 32
	}
	if o.CacheTTL == 0 {
		o.CacheTTL = 5 * time.Minute
	}
	if o.Timeout == 0 {
		o.Timeout = 60 * time.Second
	}
	if o.Retries < 0 {
		o.Retries = 0
	}
	return o
}

// Pool owns one Host per address and bounds total concurrency.
type Pool struct {
	opts  Options
	total *semaphore.Weighted

	mu    sync.Mutex
	hosts map[string]*Host
}

// NewPool returns a Pool. Close it when finished to release connections.
func NewPool(o Options) *Pool {
	o = o.withDefaults()
	return &Pool{
		opts:  o,
		total: semaphore.NewWeighted(int64(o.Total)),
		hosts: map[string]*Host{},
	}
}

// Host returns the Host for addr, creating it on first use.
//
// addr is the hostname exactly as the spec declares it: a URL such as
// "ftp://ftp.aiub.unibe.ch" for a remote center, or a filesystem path for a
// local workspace.
func (p *Pool) Host(addr string) (*Host, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if h, ok := p.hosts[addr]; ok {
		return h, nil
	}
	h, err := newHost(addr, p)
	if err != nil {
		return nil, err
	}
	p.hosts[addr] = h
	return h, nil
}

// Close releases every pooled connection.
func (p *Pool) Close() error {
	p.mu.Lock()
	hosts := make([]*Host, 0, len(p.hosts))
	for _, h := range p.hosts {
		hosts = append(hosts, h)
	}
	p.hosts = map[string]*Host{}
	p.mu.Unlock()

	var errs []error
	for _, h := range hosts {
		if err := h.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Host is one server address: its protocol, a bounded pool of drivers, and a
// deduplicated listing cache.
type Host struct {
	addr     string
	scheme   string // "ftp", "ftps", "sftp", "http", "https", "file"
	url      *url.URL
	pool     *Pool
	dial     dialer
	sem      *semaphore.Weighted
	inflight singleflight.Group

	mu    sync.Mutex
	idle  []Driver
	cache map[string]cacheEntry
}

type cacheEntry struct {
	entries []Entry
	at      time.Time
}

func newHost(addr string, p *Pool) (*Host, error) {
	h := &Host{
		addr:  addr,
		pool:  p,
		sem:   semaphore.NewWeighted(int64(p.opts.PerHost)),
		cache: map[string]cacheEntry{},
	}
	h.scheme = schemeOf(addr)
	if h.scheme != "file" {
		u, err := url.Parse(addr)
		if err != nil {
			return nil, fmt.Errorf("transport: bad host %q: %w", addr, err)
		}
		h.url = u
	}
	switch h.scheme {
	case "file":
		h.dial = dialFile
	case "http", "https":
		h.dial = dialHTTP
	case "ftp", "ftps":
		h.dial = dialFTP
	default:
		return nil, fmt.Errorf("transport: %w: %s (%s)", ErrUnsupported, h.scheme, addr)
	}
	return h, nil
}

// schemeOf classifies an address. Anything without a "://" is a local path,
// matching fsspec's get_protocol default.
func schemeOf(addr string) string {
	i := strings.Index(addr, "://")
	if i < 0 {
		return "file"
	}
	return strings.ToLower(addr[:i])
}

// Addr returns the address the Host was created for.
func (h *Host) Addr() string { return h.addr }

// Scheme returns the transport protocol.
func (h *Host) Scheme() string { return h.scheme }

// Resolve turns a spec-relative directory into the path its driver expects.
//
// The rules differ per protocol and match the Python ConnectionPool.full_path:
// local paths are joined onto the base directory, HTTP paths are appended to the
// base URL, and FTP paths are already absolute from the server root.
func (h *Host) Resolve(p string) string {
	switch h.scheme {
	case "file":
		return filepath.Join(h.addr, p)
	case "http", "https":
		return strings.TrimRight(h.addr, "/") + "/" + strings.TrimLeft(p, "/")
	default:
		return p
	}
}

// URI returns the absolute location of p on this host, for display and for
// lockfile records.
func (h *Host) URI(p string) string {
	if h.scheme == "file" {
		return filepath.Join(h.addr, p)
	}
	return strings.TrimRight(h.addr, "/") + "/" + strings.TrimLeft(p, "/")
}

// List returns the entries in dir, serving a cached result when one is fresh.
//
// Concurrent calls for the same directory share a single network round trip.
func (h *Host) List(ctx context.Context, dir string) ([]Entry, error) {
	key := h.Resolve(dir)

	if ttl := h.pool.opts.CacheTTL; ttl > 0 {
		h.mu.Lock()
		e, ok := h.cache[key]
		h.mu.Unlock()
		if ok && time.Since(e.at) < ttl {
			return e.entries, nil
		}
	}

	// singleflight collapses duplicate concurrent listings. Without it, a
	// query fanning out over many products in the same directory would list it
	// once per product.
	v, err, _ := h.inflight.Do(key, func() (any, error) {
		entries, err := run(ctx, h, func(ctx context.Context, d Driver) ([]Entry, error) {
			return d.List(ctx, key)
		})
		if err != nil {
			return nil, err
		}
		if ttl := h.pool.opts.CacheTTL; ttl > 0 {
			h.mu.Lock()
			h.cache[key] = cacheEntry{entries: entries, at: time.Now()}
			h.mu.Unlock()
		}
		return entries, nil
	})
	if err != nil {
		return nil, err
	}
	return v.([]Entry), nil
}

// Stat returns metadata for one file.
func (h *Host) Stat(ctx context.Context, file string) (Entry, error) {
	full := h.Resolve(file)
	return run(ctx, h, func(ctx context.Context, d Driver) (Entry, error) {
		return d.Stat(ctx, full)
	})
}

// Fetch copies file into w.
func (h *Host) Fetch(ctx context.Context, file string, w io.Writer) (int64, error) {
	full := h.Resolve(file)
	return run(ctx, h, func(ctx context.Context, d Driver) (int64, error) {
		return d.Fetch(ctx, full, w)
	})
}

// Invalidate drops any cached listing for dir. Call it after writing a file into
// a directory that may be listed again.
func (h *Host) Invalidate(dir string) {
	h.mu.Lock()
	delete(h.cache, h.Resolve(dir))
	h.mu.Unlock()
}

// Close releases pooled drivers.
func (h *Host) Close() error {
	h.mu.Lock()
	idle := h.idle
	h.idle = nil
	h.mu.Unlock()
	var errs []error
	for _, d := range idle {
		if err := d.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// acquire takes a driver from the idle pool or dials a new one. The caller must
// already hold both semaphores.
func (h *Host) acquire(ctx context.Context) (Driver, error) {
	h.mu.Lock()
	if n := len(h.idle); n > 0 {
		d := h.idle[n-1]
		h.idle = h.idle[:n-1]
		h.mu.Unlock()
		return d, nil
	}
	h.mu.Unlock()
	return h.dial(ctx, h)
}

// release returns a healthy driver to the pool, or closes it when the operation
// failed in a way that may have left the connection unusable.
func (h *Host) release(d Driver, opErr error) {
	if opErr != nil && !errors.Is(opErr, ErrNotFound) {
		// A transport error may have desynchronised a stateful control
		// connection; a fresh one is cheaper than a wedged one.
		_ = d.Close()
		return
	}
	h.mu.Lock()
	if len(h.idle) < h.pool.opts.PerHost {
		h.idle = append(h.idle, d)
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	_ = d.Close()
}

// run executes op against a driver for h, honouring both concurrency limits,
// the per-operation timeout and the retry budget.
//
// Generic over the result so List, Stat and Fetch share one control path rather
// than each reimplementing acquire/retry/release as the Python code does.
func run[T any](ctx context.Context, h *Host, op func(context.Context, Driver) (T, error)) (T, error) {
	var zero T

	if err := h.pool.total.Acquire(ctx, 1); err != nil {
		return zero, err
	}
	defer h.pool.total.Release(1)
	if err := h.sem.Acquire(ctx, 1); err != nil {
		return zero, err
	}
	defer h.sem.Release(1)

	var lastErr error
	for attempt := 0; attempt <= h.pool.opts.Retries; attempt++ {
		if attempt > 0 {
			// Brief linear backoff. Centers rate-limit by connection rate, so
			// retrying instantly tends to earn another refusal.
			select {
			case <-ctx.Done():
				return zero, ctx.Err()
			case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
			}
		}

		opCtx := ctx
		var cancel context.CancelFunc
		if t := h.pool.opts.Timeout; t > 0 {
			opCtx, cancel = context.WithTimeout(ctx, t)
		}

		d, err := h.acquire(opCtx)
		if err != nil {
			if cancel != nil {
				cancel()
			}
			lastErr = err
			continue
		}
		out, err := op(opCtx, d)
		if cancel != nil {
			cancel()
		}
		h.release(d, err)

		if err == nil {
			return out, nil
		}
		lastErr = err
		// A definitive "no such path" will not change on retry.
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrUnsupported) {
			return zero, err
		}
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
	}
	return zero, fmt.Errorf("%s: %w", h.addr, lastErr)
}

// base returns the last element of a listing path, used by drivers to turn
// full paths into entry names.
func base(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndexAny(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return path.Base(p)
}
