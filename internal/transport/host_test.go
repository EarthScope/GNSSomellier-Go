package transport

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

var errTransient = errors.New("transient server error")

// fakeServer is a scripted server. Its drivers ignore their context, like the
// FTP library does, so the only way to interrupt one is Abort.
type fakeServer struct {
	// dialErr scripts dial n's outcome. It receives the dial context because
	// real dialers (net.Dialer.DialContext) honour it.
	dialErr func(ctx context.Context, n int64) error
	list    func(d *fakeDriver, dir string) ([]Entry, error)
	fetch   func(d *fakeDriver, file string, w io.Writer) (int64, error)

	dials  atomic.Int64
	lists  atomic.Int64
	mu     sync.Mutex
	live   int // drivers dialed and not yet closed
	peak   int
	inOp   int // operations currently running
	peakOp int
}

type fakeDriver struct {
	srv     *fakeServer
	aborted chan struct{}
	abort   sync.Once
	close   sync.Once
}

func (s *fakeServer) dial(ctx context.Context, _ *Host) (Driver, error) {
	n := s.dials.Add(1)
	if s.dialErr != nil {
		if err := s.dialErr(ctx, n); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	s.live++
	s.peak = max(s.peak, s.live)
	s.mu.Unlock()
	return &fakeDriver{srv: s, aborted: make(chan struct{})}, nil
}

func (s *fakeServer) enter() func() {
	s.mu.Lock()
	s.inOp++
	s.peakOp = max(s.peakOp, s.inOp)
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		s.inOp--
		s.mu.Unlock()
	}
}

func (s *fakeServer) liveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.live
}

func (d *fakeDriver) List(_ context.Context, dir string) ([]Entry, error) {
	defer d.srv.enter()()
	d.srv.lists.Add(1)
	if d.srv.list != nil {
		return d.srv.list(d, dir)
	}
	return []Entry{{Name: "a"}}, nil
}

func (d *fakeDriver) Stat(_ context.Context, file string) (Entry, error) {
	defer d.srv.enter()()
	return Entry{Name: file, Size: 1}, nil
}

func (d *fakeDriver) Fetch(_ context.Context, file string, w io.Writer) (int64, error) {
	defer d.srv.enter()()
	if d.srv.fetch != nil {
		return d.srv.fetch(d, file, w)
	}
	n, err := w.Write([]byte("data"))
	return int64(n), err
}

func (d *fakeDriver) Abort() { d.abort.Do(func() { close(d.aborted) }) }

func (d *fakeDriver) Close() error {
	d.close.Do(func() {
		d.srv.mu.Lock()
		d.srv.live--
		d.srv.mu.Unlock()
	})
	return nil
}

// block waits until the driver is aborted or release closes.
func (d *fakeDriver) block(release <-chan struct{}) error {
	select {
	case <-d.aborted:
		return errors.New("connection aborted")
	case <-release:
		return nil
	}
}

func newTestHost(srv *fakeServer, o Options) *Host {
	if o.DialRate == 0 {
		// Effectively unlimited: rate.Limiter treats MaxFloat64 as Inf, so no
		// dial ever waits on a timer. Dial pacing is tested on its own.
		o.DialRate = math.MaxFloat64
	}
	h := &Host{addr: "fake://srv", scheme: "fake", opts: o.withDefaults(), done: make(chan struct{})}
	h.dial = srv.dial
	h.init()
	return h
}

// idleSlots counts slots currently in the channels. With nothing checked out it
// must equal the host's capacity.
func idleSlots(h *Host) int {
	n := len(h.general.idle) + len(h.general.empty)
	if h.reserved != nil {
		n += len(h.reserved.idle) + len(h.reserved.empty)
	}
	return n
}

// ---------------------------------------------------------------------------

func TestSlotConservationUnderLoad(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := &fakeServer{}
		srv.list = func(d *fakeDriver, _ string) ([]Entry, error) {
			time.Sleep(time.Duration(rand.IntN(50)) * time.Millisecond)
			if rand.IntN(4) == 0 {
				return nil, errTransient
			}
			return nil, nil
		}
		srv.fetch = func(d *fakeDriver, _ string, w io.Writer) (int64, error) {
			time.Sleep(time.Duration(rand.IntN(200)) * time.Millisecond)
			if rand.IntN(4) == 0 {
				return 0, errTransient
			}
			return 0, nil
		}
		h := newTestHost(srv, Options{MaxConns: 3, NoListingCache: true})

		var wg sync.WaitGroup
		for i := range 60 {
			wg.Go(func() {
				if i%3 == 0 {
					h.Fetch(t.Context(), "f", io.Discard)
				} else {
					h.List(t.Context(), "d"+string(rune('a'+i)))
				}
			})
		}
		wg.Wait()

		if srv.peak > 3 {
			t.Errorf("peak live connections = %d, MaxConns = 3", srv.peak)
		}
		if srv.peakOp > 3 {
			t.Errorf("peak concurrent operations = %d, MaxConns = 3", srv.peakOp)
		}
		if got := idleSlots(h); got != h.capacity {
			t.Errorf("idle slots after load = %d, want capacity %d", got, h.capacity)
		}
		h.Close()
		if n := srv.liveCount(); n != 0 {
			t.Errorf("%d connections left open after Close", n)
		}
		if got := idleSlots(h); got != h.capacity {
			t.Errorf("idle slots after Close = %d, want capacity %d", got, h.capacity)
		}
	})
}

// The sketch acquired a pool-wide token before the per-host one, so callers
// queued on a saturated host held tokens every other host needed.
func TestSaturatedHostDoesNotStarveAnother(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		slow := &fakeServer{fetch: func(d *fakeDriver, _ string, _ io.Writer) (int64, error) {
			return 0, d.block(release)
		}}
		fast := &fakeServer{}
		a := newTestHost(slow, Options{MaxConns: 2})
		b := newTestHost(fast, Options{MaxConns: 2})

		var wg sync.WaitGroup
		for range 40 {
			wg.Go(func() { a.Fetch(t.Context(), "f", io.Discard) })
		}
		synctest.Wait()

		done := make(chan error, 1)
		go func() {
			_, err := b.Fetch(t.Context(), "f", io.Discard)
			done <- err
		}()
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("host B fetch: %v", err)
			}
		default:
			t.Error("host B was blocked by host A's queue")
		}
		close(release)
		wg.Wait()
		a.Close()
		b.Close()
	})
}

func TestReservedSlotLetsListingPassTransfers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		srv := &fakeServer{fetch: func(d *fakeDriver, _ string, _ io.Writer) (int64, error) {
			return 0, d.block(release)
		}}
		h := newTestHost(srv, Options{MaxConns: 3}) // 2 general + 1 reserved

		var wg sync.WaitGroup
		for range 5 {
			wg.Go(func() { h.Fetch(t.Context(), "f", io.Discard) })
		}
		synctest.Wait() // two transfers running, three queued

		listed := make(chan error, 1)
		go func() {
			_, err := h.List(t.Context(), "dir")
			listed <- err
		}()
		synctest.Wait()
		select {
		case err := <-listed:
			if err != nil {
				t.Errorf("listing: %v", err)
			}
		default:
			t.Error("listing queued behind transfers despite the reserved slot")
		}
		close(release)
		wg.Wait()
		h.Close()
	})
}

func TestListingDedupeSurvivesOneCallerLeaving(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		srv := &fakeServer{list: func(d *fakeDriver, _ string) ([]Entry, error) {
			if err := d.block(release); err != nil {
				return nil, err
			}
			return []Entry{{Name: "x"}}, nil
		}}
		h := newTestHost(srv, Options{MaxConns: 2})

		first, cancelFirst := context.WithCancel(t.Context())
		firstErr := make(chan error, 1)
		go func() {
			_, err := h.List(first, "dir")
			firstErr <- err
		}()
		synctest.Wait()

		others := make(chan []Entry, 2)
		for range 2 {
			go func() {
				e, _ := h.List(t.Context(), "dir")
				others <- e
			}()
		}
		synctest.Wait()
		cancelFirst()
		if err := <-firstErr; !errors.Is(err, context.Canceled) {
			t.Errorf("first caller: %v", err)
		}
		close(release)
		for range 2 {
			if e := <-others; len(e) != 1 {
				t.Errorf("remaining caller got %v", e)
			}
		}
		if n := srv.lists.Load(); n != 1 {
			t.Errorf("server listed %d times, want 1", n)
		}
		h.Close()
	})
}

// Drivers here ignore ctx, as FTP does. Only Abort can unblock them.
func TestCancellationAbortsBlockedDriver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		never := make(chan struct{})
		srv := &fakeServer{list: func(d *fakeDriver, _ string) ([]Entry, error) {
			return nil, d.block(never)
		}}
		h := newTestHost(srv, Options{MaxConns: 2, NoListingCache: true})

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := h.List(ctx, "dir")
			done <- err
		}()
		synctest.Wait()

		start := time.Now()
		cancel()
		err := <-done
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want Canceled", err)
		}
		if d := time.Since(start); d != 0 {
			t.Errorf("returned %v after cancel, want immediately", d)
		}
		// The caller returns at once; the shared listing is torn down in the
		// background once its last waiter has left. Let that finish.
		synctest.Wait()
		if s := h.Stats(); s.Aborts != 1 {
			t.Errorf("aborts = %d, want 1", s.Aborts)
		}
		// The aborted connection must not be handed out again.
		srv.list = nil
		if _, err := h.List(t.Context(), "dir"); err != nil {
			t.Fatal(err)
		}
		if n := srv.dials.Load(); n != 2 {
			t.Errorf("dials = %d, want 2 (aborted connection discarded)", n)
		}
		h.Close()
		if n := srv.liveCount(); n != 0 {
			t.Errorf("%d connections left open", n)
		}
	})
}

func TestMetaTimeoutAbortsAndRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		never := make(chan struct{})
		var calls atomic.Int32
		srv := &fakeServer{list: func(d *fakeDriver, _ string) ([]Entry, error) {
			if calls.Add(1) == 1 {
				return nil, d.block(never)
			}
			return []Entry{{Name: "ok"}}, nil
		}}
		h := newTestHost(srv, Options{MaxConns: 2, MetaTimeout: 5 * time.Second, NoListingCache: true})

		got, err := h.List(t.Context(), "dir")
		if err != nil || len(got) != 1 {
			t.Fatalf("got %v, %v", got, err)
		}
		s := h.Stats()
		if s.Aborts != 1 || s.Retries != 1 {
			t.Errorf("aborts=%d retries=%d, want 1 and 1", s.Aborts, s.Retries)
		}
		h.Close()
	})
}

func TestSlowTransferIsNotAStall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := &fakeServer{fetch: func(_ *fakeDriver, _ string, w io.Writer) (int64, error) {
			// Twelve bytes over a minute: far longer than StallTimeout, but
			// never silent for longer than it.
			for range 12 {
				time.Sleep(5 * time.Second)
				w.Write([]byte{'x'})
			}
			return 12, nil
		}}
		h := newTestHost(srv, Options{MaxConns: 2, StallTimeout: 10 * time.Second})
		var buf bytes.Buffer
		n, err := h.Fetch(t.Context(), "f", &buf)
		if err != nil || n != 12 {
			t.Errorf("slow transfer: n=%d err=%v", n, err)
		}
		h.Close()
	})
}

func TestSilentTransferStalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		never := make(chan struct{})
		var lastWrite time.Time
		srv := &fakeServer{fetch: func(d *fakeDriver, _ string, w io.Writer) (int64, error) {
			time.Sleep(3 * time.Second)
			w.Write([]byte("first"))
			lastWrite = time.Now()
			return 5, d.block(never)
		}}
		h := newTestHost(srv, Options{MaxConns: 2, StallTimeout: 10 * time.Second})

		_, err := h.Fetch(t.Context(), "f", io.Discard) // not a Rewinder: one attempt
		if !errors.Is(err, ErrStalled) {
			t.Fatalf("err = %v, want ErrStalled", err)
		}
		if d := time.Since(lastWrite); d != 10*time.Second {
			t.Errorf("stalled %v after the last byte, want exactly StallTimeout", d)
		}
		if s := h.Stats(); s.Stalls != 1 {
			t.Errorf("stalls = %d, want 1", s.Stalls)
		}
		h.Close()
	})
}

// rewinder records what ended up in the destination across retries.
type rewinder struct{ bytes.Buffer }

func (r *rewinder) Rewind() error { r.Reset(); return nil }

func TestTransferRetryRewindsDestination(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		srv := &fakeServer{fetch: func(_ *fakeDriver, _ string, w io.Writer) (int64, error) {
			if calls.Add(1) == 1 {
				w.Write([]byte("partial"))
				return 7, errTransient
			}
			n, _ := w.Write([]byte("complete"))
			return int64(n), nil
		}}
		h := newTestHost(srv, Options{MaxConns: 2})

		var dst rewinder
		if _, err := h.Fetch(t.Context(), "f", &dst); err != nil {
			t.Fatal(err)
		}
		if got := dst.String(); got != "complete" {
			t.Errorf("destination = %q, want %q (retry must not append)", got, "complete")
		}

		// An ordinary writer cannot be rewound, so the transfer is not retried.
		calls.Store(0)
		var plain bytes.Buffer
		if _, err := h.Fetch(t.Context(), "f", &plain); !errors.Is(err, errTransient) {
			t.Errorf("non-rewindable fetch err = %v, want the first attempt's error", err)
		}
		if n := calls.Load(); n != 1 {
			t.Errorf("non-rewindable fetch attempted %d times, want 1", n)
		}
		h.Close()
	})
}

// The sketch slept through its backoff while holding the host's tokens.
func TestBackoffReleasesTheSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		srv := &fakeServer{list: func(_ *fakeDriver, dir string) ([]Entry, error) {
			if dir == "flaky" && calls.Add(1) == 1 {
				return nil, errTransient
			}
			return nil, nil
		}}
		h := newTestHost(srv, Options{
			MaxConns: 1, NoListingCache: true,
			BackoffBase: time.Minute, BackoffMax: time.Minute,
		})

		flaky := make(chan error, 1)
		go func() {
			_, err := h.List(t.Context(), "flaky")
			flaky <- err
		}()
		synctest.Wait() // first attempt failed; now backing off

		other := make(chan error, 1)
		go func() {
			_, err := h.List(t.Context(), "other")
			other <- err
		}()
		synctest.Wait()
		select {
		case err := <-other:
			if err != nil {
				t.Errorf("other: %v", err)
			}
		default:
			t.Fatal("the only slot was held during backoff")
		}
		if err := <-flaky; err != nil {
			t.Errorf("flaky listing after retry: %v", err)
		}
		h.Close()
	})
}

func TestBreakerOpensAndProbes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		down := errors.New("connection refused")
		srv := &fakeServer{dialErr: func(context.Context, int64) error { return down }}
		h := newTestHost(srv, Options{
			MaxConns: 2, MetaAttempts: 1, NoListingCache: true,
			BreakerThreshold: 3, BreakerCooldown: time.Minute,
		})

		for range 3 {
			if _, err := h.List(t.Context(), "d"); !errors.Is(err, down) {
				t.Fatalf("err = %v, want dial failure", err)
			}
		}
		if _, err := h.List(t.Context(), "d"); !errors.Is(err, ErrCircuitOpen) {
			t.Fatalf("err = %v, want ErrCircuitOpen", err)
		}
		if n := srv.dials.Load(); n != 3 {
			t.Errorf("dials = %d, want 3 (open circuit must not dial)", n)
		}
		if !h.Stats().CircuitOpen {
			t.Error("stats do not report the open circuit")
		}

		// After the cooldown exactly one concurrent caller probes.
		time.Sleep(time.Minute)
		var wg sync.WaitGroup
		for range 5 {
			wg.Go(func() { h.List(t.Context(), "d") })
		}
		wg.Wait()
		if n := srv.dials.Load(); n != 4 {
			t.Errorf("dials after cooldown = %d, want one probe (4)", n)
		}

		// A successful probe closes the circuit.
		time.Sleep(time.Minute)
		srv.dialErr = nil
		if _, err := h.List(t.Context(), "d"); err != nil {
			t.Errorf("after recovery: %v", err)
		}
		if h.Stats().CircuitOpen {
			t.Error("circuit still open after a successful probe")
		}
		h.Close()
	})
}

func TestCallerCancellationIsNotABreakerFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slowDial := &fakeServer{}
		slowDial.dialErr = func(ctx context.Context, _ int64) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Hour):
				return nil
			}
		}
		h := newTestHost(slowDial, Options{MaxConns: 2, MetaAttempts: 1, BreakerThreshold: 1})

		for range 3 {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			h.List(ctx, "d")
			cancel()
		}
		if h.Stats().CircuitOpen || h.Stats().DialFailures != 0 {
			t.Errorf("caller cancellations counted against the server: %+v", h.Stats())
		}
		h.Close()
	})
}

func TestIdleConnectionsExpire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := &fakeServer{}
		h := newTestHost(srv, Options{MaxConns: 1, IdleTTL: 45 * time.Second, NoListingCache: true})

		h.List(t.Context(), "a")
		h.List(t.Context(), "b") // reused
		time.Sleep(46 * time.Second)
		h.List(t.Context(), "c") // the idle connection is replaced

		s := h.Stats()
		if s.Dials != 2 || s.Reuses != 1 || s.Expired != 1 {
			t.Errorf("dials=%d reuses=%d expired=%d, want 2, 1, 1", s.Dials, s.Reuses, s.Expired)
		}
		if n := srv.liveCount(); n != 1 {
			t.Errorf("live connections = %d, want 1 (expired one closed)", n)
		}
		h.Close()
	})
}

func TestDialRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Every dial fails, so every List dials anew; the breaker is set high
		// enough not to interfere. Burst equals MaxConns (2), so two dials are
		// immediate and the remaining three are paced at one per second.
		srv := &fakeServer{dialErr: func(context.Context, int64) error { return errTransient }}
		h := newTestHost(srv, Options{
			MaxConns: 2, DialRate: 1, MetaAttempts: 1, NoListingCache: true,
			BreakerThreshold: 100,
		})
		start := time.Now()
		for range 5 {
			h.List(t.Context(), "d")
		}
		if d := time.Since(start); d != 3*time.Second {
			t.Errorf("5 dials took %v, want 3s (burst 2, then 1/s)", d)
		}
		if n := srv.dials.Load(); n != 5 {
			t.Errorf("dials = %d, want 5", n)
		}
		h.Close()
	})
}

func TestCloseDuringOperation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		srv := &fakeServer{list: func(d *fakeDriver, _ string) ([]Entry, error) {
			return nil, d.block(release)
		}}
		h := newTestHost(srv, Options{MaxConns: 2, NoListingCache: true})

		inflight := make(chan error, 1)
		go func() {
			_, err := h.List(t.Context(), "d")
			inflight <- err
		}()
		synctest.Wait()

		h.Close()
		if _, err := h.List(t.Context(), "d2"); !errors.Is(err, ErrClosed) {
			t.Errorf("after Close: %v, want ErrClosed", err)
		}
		close(release)
		if err := <-inflight; err != nil {
			t.Errorf("in-flight op: %v", err)
		}
		// The in-flight connection was checked in after Close and must not
		// survive it.
		if n := srv.liveCount(); n != 0 {
			t.Errorf("%d connections outlived Close", n)
		}
		if got := idleSlots(h); got != h.capacity {
			t.Errorf("idle slots = %d, want %d", got, h.capacity)
		}
	})
}

func TestNotFoundIsPermanentAndKeepsTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := &fakeServer{list: func(*fakeDriver, string) ([]Entry, error) {
			return nil, ErrNotFound
		}}
		h := newTestHost(srv, Options{MaxConns: 2, NoListingCache: true})
		for range 3 {
			if _, err := h.List(t.Context(), "missing"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("err = %v", err)
			}
		}
		s := h.Stats()
		if s.Retries != 0 {
			t.Errorf("retries = %d, want 0 for not-found", s.Retries)
		}
		if s.Dials != 1 {
			t.Errorf("dials = %d, want 1 (not-found keeps the connection)", s.Dials)
		}
		h.Close()
	})
}

// A mixed FIFO channel of empty slots and live connections hands out empty
// slots first, so the pool dialed every slot before reusing any. Dials are what
// centers throttle; sequential work must stay on one connection.
func TestSequentialWorkReusesOneConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := &fakeServer{}
		h := newTestHost(srv, Options{MaxConns: 6, NoListingCache: true})
		for i := range 20 {
			if i%2 == 0 {
				h.List(t.Context(), "d")
			} else {
				h.Fetch(t.Context(), "f", io.Discard)
			}
		}
		if n := srv.dials.Load(); n != 1 {
			t.Errorf("dials = %d over 20 sequential operations, want 1", n)
		}
		h.Close()
	})
}
