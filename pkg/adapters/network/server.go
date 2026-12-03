package network

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/textproto"
	"strings"
	"sync/atomic"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/failsafe-go/failsafe-go"
	"github.com/failsafe-go/failsafe-go/retrypolicy"
	"github.com/pkg/sftp"
	"gocloud.dev/gcerrors"
)

// backend performs operations against one server over one protocol. It is safe
// for concurrent use: the server's limiter, not the backend, bounds how many
// calls run at once. Paths are relative to the server root.
type backend interface {
	// List returns the entries directly under dir.
	List(ctx context.Context, dir string) ([]Entry, error)
	// Stat returns metadata for one file without transferring it.
	Stat(ctx context.Context, file string) (Entry, error)
	// Fetch copies file to w and reports how many bytes were written.
	Fetch(ctx context.Context, file string, w io.Writer) (int64, error)
	// Close releases whatever the backend holds open.
	Close() error
}

// prefixLister is a backend that can filter a listing by filename prefix on
// the server, as object stores can.
type prefixLister interface {
	ListPrefix(ctx context.Context, dir, prefix string) ([]Entry, error)
}

// kind classifies an operation for the limiter and its timeout.
type kind uint8

const (
	// opMeta is a listing or stat: small, bounded by a deadline.
	opMeta kind = iota
	// opTransfer is a download: bounded by lack of progress, not duration.
	opTransfer
)

// localError marks a failure on this side of the connection, such as a
// destination that could not be written. It is not retried and says nothing
// about the server.
type localError struct{ err error }

func (e *localError) Error() string { return e.err.Error() }
func (e *localError) Unwrap() error { return e.err }

// server is the state shared by every catalog.Server naming one machine.
type server struct {
	key  string
	opts Options
	be   backend
	lim  *limiter
	// health is nil for a File server, which is always there.
	health *health
	// listings shares and keeps directory listings. It is nil for a File
	// server: a local listing is cheap, and the directory may be one this
	// process is writing into.
	listings *shared[string, []Entry]

	meta, transfer, once retrypolicy.RetryPolicy[any]

	// answered is when the server last answered, in UnixNano; zero if never.
	answered atomic.Int64
	closed   atomic.Bool
	stats    counters
}

func newServer(srv catalog.Server, key string, o Options, h *health, hc *http.Client) (*server, error) {
	s := &server{key: key, opts: o, lim: newLimiter(limitOf(srv))}
	be, err := newBackend(srv, o, s, hc)
	if err != nil {
		return nil, err
	}
	s.be = be
	if srv.Protocol != catalog.File {
		s.health = h
		s.listings = newShared[string, []Entry]()
	}
	s.meta = s.retryPolicy(o.MetaAttempts)
	s.transfer = s.retryPolicy(o.TransferAttempts)
	s.once = s.retryPolicy(1)
	return s, nil
}

// limitOf is the server's connection limit. A Server built by hand rather than
// compiled from a spec may leave it unset.
func limitOf(srv catalog.Server) int {
	if srv.MaxConns < 1 {
		return catalog.DefaultMaxConns
	}
	return srv.MaxConns
}

func newBackend(srv catalog.Server, o Options, s *server, hc *http.Client) (backend, error) {
	switch srv.Protocol {
	case catalog.FTP, catalog.FTPS:
		return newFTPBackend(srv, o, s)
	case catalog.HTTP, catalog.HTTPS:
		return newHTTPBackend(srv, s, hc), nil
	case catalog.File:
		return fileBackend{root: srv.Base}, nil
	case catalog.S3:
		return newBlobBackend(srv)
	case catalog.SFTP:
		return newSFTPBackend(srv, o, s)
	default:
		return nil, fmt.Errorf("network: %w: %s (%s)", ErrUnsupported, srv.Protocol, srv.URL())
	}
}

// retryPolicy retries transient failures up to attempts tries in all, backing
// off between them. Permanent failures and timeouts end it at once.
func (s *server) retryPolicy(attempts int) retrypolicy.RetryPolicy[any] {
	b := retrypolicy.NewBuilder[any]().
		WithMaxAttempts(attempts).
		ReturnLastFailure().
		AbortIf(func(_ any, err error) bool { return permanent(err) || timedOut(err) }).
		OnRetry(func(failsafe.ExecutionEvent[any]) { s.stats.retries.Add(1) })
	if s.opts.BackoffBase < s.opts.BackoffMax {
		b = b.WithBackoff(s.opts.BackoffBase, s.opts.BackoffMax).WithJitterFactor(0.5)
	} else {
		b = b.WithDelay(s.opts.BackoffMax)
	}
	return b.Build()
}

// markAnswered records that the server has just answered: a backend reached
// the point of exchanging data with it, or an operation completed.
func (s *server) markAnswered() { s.answered.Store(time.Now().UnixNano()) }

func (s *server) answeredSince(t time.Time) bool {
	at := s.answered.Load()
	return at != 0 && at >= t.UnixNano()
}

func (s *server) list(ctx context.Context, dir, prefix string) ([]Entry, error) {
	pl, pushdown := s.be.(prefixLister)
	pushdown = pushdown && prefix != ""

	key := dir
	if pushdown {
		key += "\x00" + prefix
	}
	fetch := func(ctx context.Context) ([]Entry, error) {
		var out []Entry
		err := s.do(ctx, opMeta, s.meta, func(ctx context.Context, _ *watchdog) error {
			// Counted here, once admitted, so a listing refused for a down
			// server is not counted as one sent.
			s.stats.listings.Add(1)
			var err error
			if pushdown {
				out, err = pl.ListPrefix(ctx, dir, prefix)
			} else {
				out, err = s.be.List(ctx, dir)
			}
			return err
		})
		return out, err
	}

	var entries []Entry
	var err error
	if s.listings == nil {
		entries, err = fetch(ctx)
	} else {
		entries, err = s.listings.do(ctx, key, fetch)
	}
	if err != nil || prefix == "" {
		return entries, s.wrap(err)
	}
	// The kept listing is shared between callers, so filter into a new slice.
	matched := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if strings.HasPrefix(e.Name, prefix) {
			matched = append(matched, e)
		}
	}
	return matched, nil
}

func (s *server) stat(ctx context.Context, file string) (Entry, error) {
	var out Entry
	err := s.do(ctx, opMeta, s.meta, func(ctx context.Context, _ *watchdog) error {
		var err error
		out, err = s.be.Stat(ctx, file)
		return err
	})
	return out, s.wrap(err)
}

func (s *server) fetch(ctx context.Context, file string, w io.Writer) (int64, error) {
	policy := s.once
	rw, rewindable := w.(Rewinder)
	if rewindable {
		policy = s.transfer
	}

	var n int64
	tries := 0
	err := s.do(ctx, opTransfer, policy, func(ctx context.Context, wd *watchdog) error {
		tries++
		if tries > 1 {
			if err := rw.Rewind(); err != nil {
				return &localError{fmt.Errorf("rewind for retry: %w", err)}
			}
		}
		pw := &progressWriter{w: w, wd: wd}
		var err error
		n, err = s.be.Fetch(ctx, file, pw)
		if pw.err != nil {
			return &localError{pw.err}
		}
		return err
	})
	if err != nil {
		return n, s.wrap(err)
	}
	s.stats.bytes.Add(n)
	return n, nil
}

type opFunc func(ctx context.Context, wd *watchdog) error

// do runs op under policy and records the outcome with the server's health.
// The limiter's permit is held only while an attempt runs, never during the
// backoff between attempts.
func (s *server) do(ctx context.Context, k kind, policy retrypolicy.RetryPolicy[any], op opFunc) error {
	if s.closed.Load() {
		return ErrClosed
	}
	if s.health != nil && s.health.down(s.key) {
		return ErrServerDown
	}
	err := failsafe.With[any](policy).WithContext(ctx).Run(func() error {
		return s.attempt(ctx, k, op)
	})
	if err == nil {
		s.observe(true)
		return nil
	}
	if ctx.Err() != nil {
		// The caller gave up; that says nothing about the server.
		return context.Cause(ctx)
	}
	switch {
	case answered(err):
		s.observe(true)
	case !permanent(err):
		s.observe(false)
	}
	return err
}

func (s *server) observe(ok bool) {
	if s.health != nil {
		s.health.observe(s.key, ok)
	}
}

// attempt is one try: wait for a permit, run op under a kind-shaped context,
// and give the permit back.
func (s *server) attempt(ctx context.Context, k kind, op opFunc) error {
	start := time.Now()
	release, err := s.lim.acquire(ctx, k)
	s.stats.wait.Add(int64(time.Since(start)))
	if err != nil {
		return err
	}
	defer release()
	// The server may have been marked down while this call was queued behind
	// the ones that found it so. Fail now rather than repeat their timeout.
	if s.health != nil && s.health.down(s.key) {
		return ErrServerDown
	}

	opCtx, cancel, wd := s.opContext(ctx, k)
	defer cancel()
	err = op(opCtx, wd)
	if wd != nil {
		wd.stop()
	}
	if err == nil || errors.Is(err, ErrNotFound) {
		s.markAnswered()
	}
	if err != nil && opCtx.Err() != nil && ctx.Err() == nil {
		// The operation's own limit fired (deadline or stall), not the
		// caller's. Report the cause so it is classified correctly.
		cause := context.Cause(opCtx)
		if errors.Is(cause, ErrStalled) {
			s.stats.stalls.Add(1)
		}
		err = fmt.Errorf("%w (%w)", cause, err)
	}
	return err
}

// opContext derives the context an operation runs under: a deadline for
// metadata, a stall timer for transfers.
func (s *server) opContext(ctx context.Context, k kind) (context.Context, func(), *watchdog) {
	if k == opMeta {
		c, cancel := context.WithTimeoutCause(ctx, s.opts.MetaTimeout, ErrTimeout)
		return c, cancel, nil
	}
	c, cancel := context.WithCancelCause(ctx)
	wd := newWatchdog(s.opts.StallTimeout, cancel)
	return c, func() { cancel(nil) }, wd
}

func (s *server) close() error {
	if s.closed.Swap(true) {
		return nil
	}
	return s.be.Close()
}

// permanent reports errors that retrying cannot fix and that say nothing
// against the server.
func permanent(err error) bool {
	var le *localError
	return errors.Is(err, ErrNotFound) ||
		errors.Is(err, ErrDenied) ||
		errors.Is(err, ErrUnsupported) ||
		errors.Is(err, ErrServerDown) ||
		errors.Is(err, ErrClosed) ||
		errors.As(err, &le)
}

// timedOut reports whether err is the server failing to answer in time: the
// dial or metadata deadline (ErrTimeout), or a network timeout such as an FTP
// data connection that could not be opened. A stall is not one, since the
// server was answering.
func timedOut(err error) bool {
	if errors.Is(err, ErrStalled) {
		return false
	}
	if errors.Is(err, ErrTimeout) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// answered reports whether err is the server's own reply: an FTP reply code,
// an HTTP or SFTP status, an object store's refusal, or "not found". Such a failure is
// not held against it.
func answered(err error) bool {
	var te *textproto.Error
	var se *statusError
	var fe *sftp.StatusError
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrDenied) ||
		errors.As(err, &te) || errors.As(err, &se) || errors.As(err, &fe) {
		return true
	}
	switch gcerrors.Code(err) {
	case gcerrors.NotFound, gcerrors.PermissionDenied, gcerrors.InvalidArgument,
		gcerrors.FailedPrecondition, gcerrors.ResourceExhausted, gcerrors.Unimplemented:
		return true
	}
	return false
}

// wrap prefixes an error with the server, once.
func (s *server) wrap(err error) error {
	if err == nil || strings.HasPrefix(err.Error(), s.key+": ") {
		return err
	}
	return fmt.Errorf("%s: %w", s.key, err)
}
