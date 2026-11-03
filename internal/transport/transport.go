// Package transport lists and fetches files over FTP, FTPS, HTTP(S) and the
// local filesystem, and owns every limit on talking to a remote server.
//
// The design rests on one structure: a Host's capacity lives in channels of
// tokens. Each slot is either an idle live connection (in the idle channel) or
// an empty slot with nothing dialed (in the empty channel). Checkout is a
// receive, checkin is a send, so the channels' combined capacity *is* the
// per-host connection limit, the idle list and the lazy-dial bookkeeping at
// once. A connection that dies goes back as an empty slot: capacity is
// conserved, never leaked and never exceeded.
//
// Idle connections and empty slots are kept in separate channels so that
// checkout always prefers reuse. A single mixed channel is FIFO, which hands out
// empty slots ahead of idle connections and makes the pool dial every slot
// before reusing any.
//
// Everything else follows from that:
//
//   - One slot is reserved for metadata (list, stat), so a listing never queues
//     behind bulk transfers on the same host.
//   - Retries release the slot before backing off; waiting never holds a
//     connection someone else could use.
//   - Each operation runs under a context shaped by its kind: a deadline for
//     metadata, a stall timer for transfers (a slow but moving download is fine;
//     a silent one is not), and context.AfterFunc wired to Driver.Abort so that
//     libraries with blocking, context-unaware calls (FTP) are cancellable.
//   - A circuit breaker turns a dead host into one round of timeouts per run
//     instead of one per listing.
//   - Directory listings are deduplicated and cached through flight, whose shared
//     call outlives any single caller's cancellation.
package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/flight"
	"golang.org/x/time/rate"
)

// Entry is one item in a directory listing.
type Entry struct {
	Name    string
	Size    int64
	IsDir   bool
	ModTime time.Time
}

// Driver is one connection to a server. A Driver is used by one operation at a
// time; the Host guarantees that.
type Driver interface {
	// List returns the entries directly under dir.
	List(ctx context.Context, dir string) ([]Entry, error)
	// Stat returns metadata for one file without transferring it.
	Stat(ctx context.Context, file string) (Entry, error)
	// Fetch copies file to w and reports how many bytes were written.
	Fetch(ctx context.Context, file string, w io.Writer) (int64, error)
	// Abort unblocks any call in progress on this driver. It must be safe to
	// call from another goroutine, concurrently with an operation or Close.
	// After Abort the driver is discarded.
	Abort()
	// Close releases the connection.
	Close() error
}

// Rewinder is a transfer destination that can be reset to empty. Fetch only
// retries a failed transfer when its destination is a Rewinder, since retrying
// into an ordinary writer would append to the partial data already written.
type Rewinder interface {
	io.Writer
	Rewind() error
}

// Kind classifies an operation for slot selection, timeouts and retry budget.
type Kind uint8

const (
	// Meta is a listing or stat: small, latency-bound, bounded by a deadline.
	Meta Kind = iota
	// Transfer is a download: bounded by lack of progress, not total duration.
	Transfer
)

var (
	// ErrNotFound reports a path the server says does not exist. It is never
	// retried and never discards the connection.
	ErrNotFound = errors.New("not found")
	// ErrUnsupported reports a protocol with no driver.
	ErrUnsupported = errors.New("unsupported protocol")
	// ErrCircuitOpen reports a host that has failed repeatedly and is being
	// skipped until its cooldown passes.
	ErrCircuitOpen = errors.New("circuit open: host repeatedly unreachable")
	// ErrClosed reports use of a Pool or Host after Close.
	ErrClosed = errors.New("transport closed")
	// ErrTimeout is the cause of a dial or metadata operation that exceeded its
	// deadline.
	ErrTimeout = errors.New("operation timed out")
	// ErrStalled is the cause of a transfer that made no progress for
	// Options.StallTimeout.
	ErrStalled = errors.New("transfer stalled")
)

// Options configures a Pool. The zero value of any field selects its default.
type Options struct {
	// MaxConns caps concurrent connections per host. Centers vary: CDDIS
	// throttles anonymous FTPS, so keep it to 2-4 there; COD, WUM and GFZ
	// tolerate 6-8. Default 4.
	MaxConns int
	// DialTimeout bounds connecting, TLS and login. Default 20s.
	DialTimeout time.Duration
	// MetaTimeout bounds one listing or stat. Default 30s.
	MetaTimeout time.Duration
	// StallTimeout ends a transfer that has received nothing for this long.
	// There is deliberately no total transfer deadline. Default 60s.
	StallTimeout time.Duration
	// IdleTTL discards a pooled connection idle for longer than this rather
	// than risk handing out one the server has already dropped. Default 45s,
	// below typical FTP server idle limits.
	IdleTTL time.Duration
	// CacheTTL keeps successful directory listings. Zero selects the default
	// of 5 minutes; flight.Forever keeps them for the life of the pool, which
	// suits batch runs that revisit the same directories.
	CacheTTL time.Duration
	// NoListingCache disables listing caching; concurrent identical listings
	// are still shared.
	NoListingCache bool
	// DialRate limits new connections per second per host, since centers
	// throttle on connection rate. Default 2.
	DialRate float64
	// MetaAttempts and TransferAttempts are total tries per operation,
	// including the first. Defaults 3 and 2.
	MetaAttempts     int
	TransferAttempts int
	// BackoffBase and BackoffMax shape exponential backoff with full jitter
	// between attempts. Defaults 500ms and 10s.
	BackoffBase time.Duration
	BackoffMax  time.Duration
	// BreakerThreshold consecutive dial failures open a host's circuit for
	// BreakerCooldown. Defaults 3 and 2 minutes.
	BreakerThreshold int
	BreakerCooldown  time.Duration
}

func (o Options) withDefaults() Options {
	def := func(d *time.Duration, v time.Duration) {
		if *d == 0 {
			*d = v
		}
	}
	defInt := func(n *int, v int) {
		if *n <= 0 {
			*n = v
		}
	}
	defInt(&o.MaxConns, 4)
	def(&o.DialTimeout, 20*time.Second)
	def(&o.MetaTimeout, 30*time.Second)
	def(&o.StallTimeout, 60*time.Second)
	def(&o.IdleTTL, 45*time.Second)
	def(&o.CacheTTL, 5*time.Minute)
	if o.DialRate <= 0 {
		o.DialRate = 2
	}
	defInt(&o.MetaAttempts, 3)
	defInt(&o.TransferAttempts, 2)
	def(&o.BackoffBase, 500*time.Millisecond)
	def(&o.BackoffMax, 10*time.Second)
	defInt(&o.BreakerThreshold, 3)
	def(&o.BreakerCooldown, 2*time.Minute)
	return o
}

// ---------------------------------------------------------------------------
// Pool
// ---------------------------------------------------------------------------

// Pool owns one Host per server address.
//
// There is no pool-wide operation limit. The scarce resource is connections to
// each center, which Host bounds; a global cap only lets callers queued on a
// saturated host hold tokens that other hosts could use.
type Pool struct {
	opts Options

	mu     sync.Mutex
	hosts  map[string]*Host
	closed bool
}

// NewPool returns a Pool. Close it to release connections.
func NewPool(o Options) *Pool {
	return &Pool{opts: o.withDefaults(), hosts: map[string]*Host{}}
}

// Host returns the Host for addr, creating it on first use.
//
// addr is the hostname exactly as the spec declares it: a URL such as
// "ftp://ftp.aiub.unibe.ch" for a remote center, or a directory path for a local
// workspace.
func (p *Pool) Host(addr string) (*Host, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, ErrClosed
	}
	if h, ok := p.hosts[addr]; ok {
		return h, nil
	}
	h, err := newHost(addr, p.opts)
	if err != nil {
		return nil, err
	}
	p.hosts[addr] = h
	return h, nil
}

// Close closes every Host. Operations in progress finish or fail on their own;
// their connections are closed as they are checked in.
func (p *Pool) Close() error {
	p.mu.Lock()
	p.closed = true
	hosts := make([]*Host, 0, len(p.hosts))
	for _, h := range p.hosts {
		hosts = append(hosts, h)
	}
	p.mu.Unlock()

	var errs []error
	for _, h := range hosts {
		if err := h.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Stats snapshots every host's counters, sorted by address.
func (p *Pool) Stats() []HostStats {
	p.mu.Lock()
	out := make([]HostStats, 0, len(p.hosts))
	for _, h := range p.hosts {
		out = append(out, h.Stats())
	}
	p.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Addr < out[j].Addr })
	return out
}

// ---------------------------------------------------------------------------
// Host
// ---------------------------------------------------------------------------

// dialer opens a new driver for a host.
type dialer func(ctx context.Context, h *Host) (Driver, error)

// conn is a pooled connection. lastUsed decides idle expiry.
type conn struct {
	d        Driver
	lastUsed time.Time
}

// slotClass is one partition of a host's capacity. Every slot in it is, at any
// moment, an idle connection, an empty slot, or checked out:
// len(idle) + len(empty) + checked-out == size.
type slotClass struct {
	size  int
	idle  chan *conn
	empty chan struct{}
}

func newSlotClass(size int) *slotClass {
	c := &slotClass{size: size, idle: make(chan *conn, size), empty: make(chan struct{}, size)}
	for range size {
		c.empty <- struct{}{}
	}
	return c
}

// put returns a slot to the class. The send never blocks: a slot only exists
// because it was taken from this class.
func (c *slotClass) put(cn *conn) {
	if cn == nil {
		c.empty <- struct{}{}
		return
	}
	c.idle <- cn
}

// Host is one server: its slots, its breaker, its dial rate and its listing
// cache.
type Host struct {
	addr   string
	scheme string // "ftp", "ftps", "http", "https", "file"
	url    *url.URL
	opts   Options
	dial   dialer

	// general serves every operation; reserved serves only metadata, so a
	// listing never queues behind a host's worth of transfers. reserved is nil
	// when MaxConns == 1.
	general  *slotClass
	reserved *slotClass
	capacity int

	dialRate *rate.Limiter
	brk      breaker
	listings *flight.Group[string, []Entry]

	// ftpMode remembers whether plain FTP or explicit TLS worked, so a host
	// is dialed the way that succeeded rather than probing every time.
	ftpMode atomic.Int32
	// tlsSessions lets FTPS data connections resume the control connection's
	// TLS session, which servers that enforce session reuse require.
	tlsSessions tls.ClientSessionCache

	closed  atomic.Bool
	done    chan struct{}
	drainMu sync.Mutex

	stats hostCounters
}

func newHost(addr string, o Options) (*Host, error) {
	h := &Host{addr: addr, scheme: schemeOf(addr), opts: o, done: make(chan struct{})}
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
		h.tlsSessions = tls.NewLRUClientSessionCache(16)
	default:
		return nil, fmt.Errorf("transport: %w: %s (%s)", ErrUnsupported, h.scheme, addr)
	}
	h.init()
	return h, nil
}

// init allocates slots and limits from h.opts. Split from newHost so tests can
// build a Host around a fake dialer.
func (h *Host) init() {
	h.capacity = h.opts.MaxConns
	general := h.capacity
	if h.capacity > 1 {
		// Reserve one slot for metadata so a listing is never stuck behind a
		// host's worth of multi-minute downloads.
		general = h.capacity - 1
		h.reserved = newSlotClass(1)
	}
	h.general = newSlotClass(general)
	h.dialRate = rate.NewLimiter(rate.Limit(h.opts.DialRate), h.capacity)
	h.brk = breaker{threshold: h.opts.BreakerThreshold, cooldown: h.opts.BreakerCooldown}
	if !h.opts.NoListingCache {
		h.listings = flight.New[string, []Entry](h.opts.CacheTTL)
	} else {
		h.listings = flight.New[string, []Entry](0)
	}
}

// Address combines a spec's hostname and declared protocol into the address a
// Host is created from. The declared protocol wins over the hostname's scheme:
// CDDIS, for instance, is declared "ftps" with hostname "ftp://gdc...", and must
// be dialed with explicit TLS rather than probed over plain FTP first.
func Address(hostname, protocol string) string {
	p := strings.ToLower(protocol)
	if p != "ftps" {
		return hostname
	}
	if rest, ok := strings.CutPrefix(hostname, "ftp://"); ok {
		return "ftps://" + rest
	}
	return hostname
}

// schemeOf classifies an address. Anything without "://" is a local path.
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

// Resolve turns a spec-relative path into the path its driver expects: joined to
// the base directory for local hosts, appended to the base URL for HTTP, and
// used as-is for FTP, where spec directories are absolute from the server root.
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

// URI returns the absolute location of p on this host, for display and records.
func (h *Host) URI(p string) string {
	if h.scheme == "file" {
		return filepath.Join(h.addr, p)
	}
	return strings.TrimRight(h.addr, "/") + "/" + strings.TrimLeft(p, "/")
}

// List returns the entries in dir. Concurrent calls for the same directory share
// one request, and successful results are cached per Options.CacheTTL.
func (h *Host) List(ctx context.Context, dir string) ([]Entry, error) {
	full := h.Resolve(dir)
	return h.listings.Do(ctx, full, func(ctx context.Context) ([]Entry, error) {
		var out []Entry
		err := h.do(ctx, Meta, h.opts.MetaAttempts, func(ctx context.Context, d Driver, _ *watchdog) error {
			// Counted here, on a live connection, so that a listing refused by
			// an open circuit or a failed dial is not counted as one sent.
			h.stats.listings.Add(1)
			var err error
			out, err = d.List(ctx, full)
			return err
		})
		if err != nil {
			return nil, h.wrap(err)
		}
		return out, nil
	})
}

// Stat returns metadata for one file.
func (h *Host) Stat(ctx context.Context, file string) (Entry, error) {
	full := h.Resolve(file)
	var out Entry
	err := h.do(ctx, Meta, h.opts.MetaAttempts, func(ctx context.Context, d Driver, _ *watchdog) error {
		var err error
		out, err = d.Stat(ctx, full)
		return err
	})
	return out, h.wrap(err)
}

// Fetch copies file into w. A transfer that makes no progress for
// Options.StallTimeout fails with ErrStalled; one that keeps receiving data may
// take as long as it needs. Failed transfers are retried only when w is a
// Rewinder.
func (h *Host) Fetch(ctx context.Context, file string, w io.Writer) (int64, error) {
	full := h.Resolve(file)
	attempts := h.opts.TransferAttempts
	rw, rewindable := w.(Rewinder)
	if !rewindable {
		attempts = 1
	}

	var n int64
	tries := 0
	err := h.do(ctx, Transfer, attempts, func(ctx context.Context, d Driver, wd *watchdog) error {
		tries++
		if tries > 1 {
			if err := rw.Rewind(); err != nil {
				return fmt.Errorf("rewind for retry: %w", err)
			}
		}
		var err error
		n, err = d.Fetch(ctx, full, &progressWriter{w: w, wd: wd})
		return err
	})
	if err != nil {
		return n, h.wrap(err)
	}
	h.stats.bytes.Add(n)
	return n, nil
}

// Do runs op on a pooled connection with the slot, timeout, cancellation and
// retry handling of the given kind. It is the extension point for operations
// beyond List, Stat and Fetch. A Transfer run through Do has no stall detection,
// since Do cannot see the bytes moving.
func (h *Host) Do(ctx context.Context, k Kind, op func(context.Context, Driver) error) error {
	attempts := h.opts.MetaAttempts
	if k == Transfer {
		attempts = h.opts.TransferAttempts
	}
	return h.wrap(h.do(ctx, k, attempts, func(ctx context.Context, d Driver, _ *watchdog) error {
		return op(ctx, d)
	}))
}

// Invalidate drops any cached listing for dir. Call it after writing into a
// directory that may be listed again.
func (h *Host) Invalidate(dir string) { h.listings.Forget(h.Resolve(dir)) }

// Close discards every idle connection and makes later operations fail with
// ErrClosed. Connections checked out at the time are closed as they come back.
func (h *Host) Close() error {
	if h.closed.Swap(true) {
		return nil
	}
	close(h.done)
	return h.drain()
}

// ---------------------------------------------------------------------------
// The operation path
// ---------------------------------------------------------------------------

type opFunc func(ctx context.Context, d Driver, wd *watchdog) error

// do runs op up to attempts times. Backoff happens between attempts, after the
// slot has been returned, so waiting never holds a connection.
func (h *Host) do(ctx context.Context, k Kind, attempts int, op opFunc) error {
	var last error
	for a := 1; a <= attempts; a++ {
		if a > 1 {
			h.stats.retries.Add(1)
			t := time.NewTimer(h.backoff(a - 1))
			select {
			case <-ctx.Done():
				t.Stop()
				return context.Cause(ctx)
			case <-t.C:
			}
		}
		err := h.attempt(ctx, k, op)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if permanent(err) {
			return err
		}
		last = err
	}
	return last
}

// attempt is one try: check out a slot, make sure it holds a usable connection,
// run op under a kind-shaped context, and check the slot back in.
func (h *Host) attempt(ctx context.Context, k Kind, op opFunc) error {
	c, home, err := h.checkout(ctx, k)
	if err != nil {
		return err
	}

	if c != nil && time.Since(c.lastUsed) > h.opts.IdleTTL {
		h.stats.expired.Add(1)
		_ = c.d.Close()
		c = nil
	}
	if c == nil {
		d, err := h.dialNew(ctx)
		if err != nil {
			h.checkin(nil, home, false)
			return err
		}
		c = &conn{d: d}
	} else {
		h.stats.reuses.Add(1)
	}

	opCtx, cancel, wd := h.opContext(ctx, k)
	// Libraries that block without consulting the context (FTP) are unblocked
	// by aborting the connection when the operation's context ends.
	stop := context.AfterFunc(opCtx, c.d.Abort)
	err = op(opCtx, c.d, wd)
	aborted := !stop()
	if wd != nil {
		wd.stop()
	}
	if err != nil && opCtx.Err() != nil && ctx.Err() == nil {
		// The operation's own limit fired (deadline or stall), not the caller's.
		// Report the cause so it is classified as retryable.
		cause := context.Cause(opCtx)
		if errors.Is(cause, ErrStalled) {
			h.stats.stalls.Add(1)
		}
		err = fmt.Errorf("%w (%w)", cause, err)
	}
	cancel()
	if aborted {
		h.stats.aborts.Add(1)
	}

	// Anything other than a definite "not found" may have left a stateful
	// connection mid-protocol; a fresh connection is cheaper than a wedged one.
	healthy := !aborted && (err == nil || errors.Is(err, ErrNotFound))
	if !healthy {
		_ = c.d.Close()
		c = nil
	}
	h.checkin(c, home, healthy)
	return err
}

// opContext derives the context an operation runs under.
func (h *Host) opContext(ctx context.Context, k Kind) (context.Context, func(), *watchdog) {
	if k == Meta {
		c, cancel := context.WithTimeoutCause(ctx, h.opts.MetaTimeout, ErrTimeout)
		return c, cancel, nil
	}
	c, cancel := context.WithCancelCause(ctx)
	wd := newWatchdog(h.opts.StallTimeout, cancel)
	return c, func() { cancel(nil) }, wd
}

// checkout takes a slot, preferring an idle connection over an empty slot so
// that the pool reuses before it dials. Metadata may use the reserved class or
// the general one; transfers only the general one. The returned class is where
// the slot must be checked back in. A nil conn means "dial into this slot".
func (h *Host) checkout(ctx context.Context, k Kind) (*conn, *slotClass, error) {
	if h.closed.Load() {
		return nil, nil, ErrClosed
	}
	start := time.Now()
	defer func() { h.stats.checkoutWait.Add(int64(time.Since(start))) }()

	meta := k == Meta && h.reserved != nil
	g, r := h.general, h.reserved

	// Take the first available slot in strict preference order, without
	// blocking:
	//   1. an idle connection: reserved first for metadata, keeping general
	//      connections free for transfers
	//   2. an empty general slot to dial into
	//   3. for metadata only, the empty reserved slot
	// The reserved slot is a fallback for when every general slot is checked
	// out. Dialing into it while general slots are free would create a
	// connection transfers can never use, forcing a second dial.
	if meta {
		if c, ok := tryIdle(r); ok {
			return h.claimed(c, r)
		}
	}
	if c, ok := tryIdle(g); ok {
		return h.claimed(c, g)
	}
	if tryEmpty(g) {
		return h.claimed(nil, g)
	}
	if meta && tryEmpty(r) {
		return h.claimed(nil, r)
	}

	// Everything is checked out: wait for whichever slot frees first.
	if meta {
		select {
		case c := <-r.idle:
			return h.claimed(c, r)
		case c := <-g.idle:
			return h.claimed(c, g)
		case <-r.empty:
			return h.claimed(nil, r)
		case <-g.empty:
			return h.claimed(nil, g)
		case <-ctx.Done():
			return nil, nil, context.Cause(ctx)
		case <-h.done:
			return nil, nil, ErrClosed
		}
	}
	select {
	case c := <-g.idle:
		return h.claimed(c, g)
	case <-g.empty:
		return h.claimed(nil, g)
	case <-ctx.Done():
		return nil, nil, context.Cause(ctx)
	case <-h.done:
		return nil, nil, ErrClosed
	}
}

func tryIdle(c *slotClass) (*conn, bool) {
	select {
	case cn := <-c.idle:
		return cn, true
	default:
		return nil, false
	}
}

func tryEmpty(c *slotClass) bool {
	select {
	case <-c.empty:
		return true
	default:
		return false
	}
}

// claimed finishes a checkout, handing the slot straight back if the host was
// closed while the caller waited.
func (h *Host) claimed(c *conn, home *slotClass) (*conn, *slotClass, error) {
	if h.closed.Load() {
		if c != nil {
			_ = c.d.Close()
		}
		home.put(nil)
		return nil, nil, ErrClosed
	}
	return c, home, nil
}

// checkin returns a slot to its class: as an idle connection when healthy,
// otherwise as an empty slot.
func (h *Host) checkin(c *conn, home *slotClass, healthy bool) {
	if c != nil {
		if !healthy {
			_ = c.d.Close()
			c = nil
		} else {
			c.lastUsed = time.Now()
		}
	}
	home.put(c)
	// A live connection may have been returned after Close drained the
	// idle channels; drain again so it does not outlive the Host.
	if h.closed.Load() {
		_ = h.drain()
	}
}

// drain closes every idle connection, converting each to an empty slot so the
// capacity invariant still holds.
func (h *Host) drain() error {
	h.drainMu.Lock()
	defer h.drainMu.Unlock()
	var errs []error
	for _, cl := range []*slotClass{h.general, h.reserved} {
		if cl == nil {
			continue
		}
	take:
		for {
			select {
			case c := <-cl.idle:
				if err := c.d.Close(); err != nil {
					errs = append(errs, err)
				}
				cl.put(nil)
			default:
				break take
			}
		}
	}
	return errors.Join(errs...)
}

// dialNew opens a connection, subject to the breaker and the dial rate limit.
func (h *Host) dialNew(ctx context.Context) (Driver, error) {
	if !h.brk.allow() {
		return nil, ErrCircuitOpen
	}
	if err := h.dialRate.Wait(ctx); err != nil {
		h.brk.abandon()
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		return nil, err
	}
	dctx, cancel := context.WithTimeoutCause(ctx, h.opts.DialTimeout, ErrTimeout)
	defer cancel()
	d, err := h.dial(dctx, h)
	if err != nil {
		if ctx.Err() != nil {
			// The caller gave up; that says nothing about the server.
			h.brk.abandon()
			return nil, context.Cause(ctx)
		}
		if errors.Is(err, ErrUnsupported) {
			h.brk.abandon()
			return nil, err
		}
		h.brk.failure()
		h.stats.dialFailures.Add(1)
		if dctx.Err() != nil {
			return nil, fmt.Errorf("%w (%w)", context.Cause(dctx), err)
		}
		return nil, err
	}
	h.brk.success()
	h.stats.dials.Add(1)
	return d, nil
}

// backoff returns the wait before retry n (1-based): exponential with full
// jitter, so many callers retrying the same host do not do so in lockstep.
func (h *Host) backoff(n int) time.Duration {
	d := h.opts.BackoffBase << (n - 1)
	if d <= 0 || d > h.opts.BackoffMax {
		d = h.opts.BackoffMax
	}
	return time.Duration(rand.Int64N(int64(d)) + 1)
}

// permanent reports errors that retrying cannot fix.
func permanent(err error) bool {
	return errors.Is(err, ErrNotFound) ||
		errors.Is(err, ErrUnsupported) ||
		errors.Is(err, ErrCircuitOpen) ||
		errors.Is(err, ErrClosed)
}

// wrap prefixes an error with the host address, once.
func (h *Host) wrap(err error) error {
	if err == nil || strings.HasPrefix(err.Error(), h.addr+": ") {
		return err
	}
	return fmt.Errorf("%s: %w", h.addr, err)
}

// base returns the last element of a path, used by drivers to name entries.
func base(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndexAny(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return path.Base(p)
}
