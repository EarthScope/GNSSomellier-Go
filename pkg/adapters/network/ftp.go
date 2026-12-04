package network

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/jlaffaye/ftp"
)

// anonymous credentials are what every configured IGS center expects.
const (
	anonUser = "anonymous"
	anonPass = "anonymous@earthscope.org"
)

// FTP modes remembered per server.
const (
	modeUnknown int32 = iota
	modePlain
	modeTLS
)

// ftpBackend serves FTP and FTPS from a pool of control connections.
//
// An FTP connection is stateful and serves one command at a time, so the
// backend keeps its connections in a connPool.
type ftpBackend struct {
	addr        string // host:port
	tlsName     string // server name for TLS
	explicit    bool   // declared FTPS: always dial with explicit TLS
	user, pass  string
	dialTimeout time.Duration
	srv         *server

	pool *connPool[*ftpConn]
	// mode remembers whether plain FTP or explicit TLS worked, so a server is
	// dialed the way that succeeded rather than probed every time.
	mode atomic.Int32
	// tlsSessions lets FTPS data connections resume the control connection's
	// TLS session, which servers that enforce session reuse require.
	tlsSessions tls.ClientSessionCache
}

// ftpConn is one control connection plus whatever data connections the
// current command opened.
//
// jlaffaye/ftp's commands (LIST, RETR, SIZE) take no context and block on the
// socket. To make them cancellable every connection is dialed through a dial
// func that records it, and abort closes them all, which fails the blocked
// read immediately.
type ftpConn struct {
	conn  *ftp.ServerConn
	socks *sockets
	// control is the control connection's socket. See ftpBackend.with.
	control net.Conn
}

func (c *ftpConn) close() {
	_ = c.conn.Quit()
	c.socks.abort()
}

// abort closes every socket the connection opened, unblocking any command.
func (c *ftpConn) abort() { c.socks.abort() }

func newFTPBackend(srv catalog.Server, o Options, s *server) (*ftpBackend, error) {
	b := &ftpBackend{
		addr:        srv.Host,
		explicit:    srv.Protocol == catalog.FTPS,
		user:        anonUser,
		pass:        anonPass,
		dialTimeout: o.DialTimeout,
		srv:         s,
		tlsSessions: tls.NewLRUClientSessionCache(16),
	}
	if host, _, err := net.SplitHostPort(srv.Host); err == nil {
		b.tlsName = host
	} else {
		b.tlsName = srv.Host
		b.addr = net.JoinHostPort(srv.Host, "21")
	}
	if srv.User != "" {
		b.user, b.pass = srv.User, srv.Password
	}
	pool, err := newConnPool(limitOf(srv), o.DialTimeout, s, b.dialAnyMode)
	if err != nil {
		return nil, err
	}
	b.pool = pool
	return b, nil
}

// with runs fn on a pooled control connection.
func (b *ftpBackend) with(ctx context.Context, fn func(*ftp.ServerConn) error) error {
	return b.pool.with(ctx, func(c *ftpConn) error {
		// After every data transfer the library sets a deadline on the
		// control connection (DialWithShutTimeout) and never clears it, so a
		// connection reused later than that would fail its next command with
		// a timeout.
		_ = c.control.SetDeadline(time.Time{})
		return fn(c.conn)
	})
}

func (b *ftpBackend) List(ctx context.Context, dir string) ([]Entry, error) {
	var out []Entry
	err := b.with(ctx, func(c *ftp.ServerConn) error {
		items, err := c.List(dir)
		if err != nil {
			return ftpErr(dir, err)
		}
		out = make([]Entry, 0, len(items))
		for _, it := range items {
			if it.Name == "." || it.Name == ".." {
				continue
			}
			out = append(out, Entry{
				Name:    it.Name,
				Size:    int64(it.Size),
				IsDir:   it.Type == ftp.EntryTypeFolder,
				ModTime: it.Time,
			})
		}
		return nil
	})
	return out, err
}

func (b *ftpBackend) Stat(ctx context.Context, file string) (Entry, error) {
	var out Entry
	err := b.with(ctx, func(c *ftp.ServerConn) error {
		// SIZE is widely supported and cheap; MLST is not universal among the
		// configured centers.
		n, err := c.FileSize(file)
		if err != nil {
			return ftpErr(file, err)
		}
		out = Entry{Name: base(file), Size: n}
		if t, err := c.GetTime(file); err == nil {
			out.ModTime = t
		}
		return nil
	})
	return out, err
}

func (b *ftpBackend) Fetch(ctx context.Context, file string, w io.Writer) (int64, error) {
	var n int64
	err := b.with(ctx, func(c *ftp.ServerConn) error {
		r, err := c.Retr(file)
		if err != nil {
			return ftpErr(file, err)
		}
		n, err = io.Copy(w, r)
		if cerr := r.Close(); err == nil && cerr != nil {
			err = cerr
		}
		return err
	})
	return n, err
}

// Close closes every pooled connection. It waits for connections in use to be
// returned.
func (b *ftpBackend) Close() error {
	b.pool.close()
	return nil
}

// dialAnyMode connects using whichever mode last worked for the server.
//
// For a server of unknown mode declared as plain ftp, plain is tried first and
// explicit TLS only if the server *answered* and refused the plain login. A
// connection-level failure (timeout, refused, unreachable) will fail
// identically over TLS, so retrying it would only double the cost of a dead
// server.
func (b *ftpBackend) dialAnyMode(ctx context.Context) (*ftpConn, error) {
	if b.explicit {
		return b.dialMode(ctx, true)
	}
	switch b.mode.Load() {
	case modePlain:
		return b.dialMode(ctx, false)
	case modeTLS:
		return b.dialMode(ctx, true)
	}

	c, err := b.dialMode(ctx, false)
	if err == nil {
		b.mode.Store(modePlain)
		return c, nil
	}
	var te *textproto.Error
	if !errors.As(err, &te) || ctx.Err() != nil {
		return nil, err
	}
	c, tlsErr := b.dialMode(ctx, true)
	if tlsErr != nil {
		// Only the TLS attempt's error is wrapped: it is the one that decides
		// how the failure is classified. A plain login refused with 530 says
		// "use TLS", not "your credentials are wrong".
		return nil, fmt.Errorf("plain: %v; explicit TLS: %w", err, tlsErr)
	}
	b.mode.Store(modeTLS)
	return c, nil
}

func (b *ftpBackend) dialMode(ctx context.Context, useTLS bool) (*ftpConn, error) {
	socks := newSockets()
	// Greeting, AUTH TLS and login are reads on the control connection that
	// ignore ctx; abort the sockets if ctx ends while they are in progress.
	stop := context.AfterFunc(ctx, socks.abort)
	defer stop()

	var tlsCfg *tls.Config
	if useTLS {
		tlsCfg = &tls.Config{
			ServerName:         b.tlsName,
			MinVersion:         tls.VersionTLS12,
			ClientSessionCache: b.tlsSessions,
		}
	}

	nd := &net.Dialer{Timeout: b.dialTimeout, KeepAlive: 30 * time.Second}
	var controlUp atomic.Bool
	var control net.Conn
	dialFunc := func(network, address string) (net.Conn, error) {
		if !controlUp.Load() {
			// The control connection: bounded by the dial context.
			c, err := nd.DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			control = c
			return socks.add(c)
		}
		// A data connection, opened by a later command. Supplying a dial
		// func turns off the library's own TLS wrapping of data connections
		// (ftp.go openDataConn), so wrap it here exactly as the library would
		// have: plain dial, then a tls.Client whose handshake runs on first
		// use. Sharing tlsCfg shares its session cache with the control
		// connection, for servers that require TLS session reuse.
		c, err := nd.Dial(network, address)
		if err != nil {
			return nil, err
		}
		tc, err := socks.add(c)
		if err != nil {
			return nil, err
		}
		// The server is serving this operation, not merely accepting logins.
		b.srv.markAnswered()
		if tlsCfg != nil {
			return tls.Client(tc, tlsCfg), nil
		}
		return tc, nil
	}

	opts := []ftp.DialOption{
		ftp.DialWithDialFunc(dialFunc),
		ftp.DialWithShutTimeout(5 * time.Second),
	}
	if tlsCfg != nil {
		opts = append(opts, ftp.DialWithExplicitTLS(tlsCfg))
	}

	conn, err := ftp.Dial(b.addr, opts...)
	if err != nil {
		socks.abort()
		return nil, fmt.Errorf("ftp dial %s: %w", b.addr, err)
	}
	if err := conn.Login(b.user, b.pass); err != nil {
		socks.abort()
		var te *textproto.Error
		if errors.As(err, &te) && te.Code == ftp.StatusNotLoggedIn {
			return nil, fmt.Errorf("ftp login %s: %w: %w", b.addr, ErrDenied, err)
		}
		return nil, fmt.Errorf("ftp login %s: %w", b.addr, err)
	}
	controlUp.Store(true)
	return &ftpConn{conn: conn, socks: socks, control: control}, nil
}

// ftpErr maps reply 550 onto ErrNotFound so a genuinely absent path is reported
// as absence and not retried.
//
// 450 is deliberately not treated as absence: it means the file exists but is
// temporarily unavailable (typically mid-upload at the center), which is exactly
// the case a retry should cover.
func ftpErr(path string, err error) error {
	var te *textproto.Error
	if errors.As(err, &te) && te.Code == ftp.StatusFileUnavailable {
		return fmt.Errorf("%s: %w", path, ErrNotFound)
	}
	return fmt.Errorf("%s: %w", path, err)
}

// ---------------------------------------------------------------------------
// Socket tracking
// ---------------------------------------------------------------------------

// errAborted is returned for a dial attempted after the driver was aborted.
var errAborted = errors.New("ftp: connection aborted")

// sockets records every open connection of one driver so they can be closed
// together from another goroutine.
type sockets struct {
	mu      sync.Mutex
	open    map[*trackedConn]struct{}
	aborted bool
}

func newSockets() *sockets { return &sockets{open: map[*trackedConn]struct{}{}} }

func (s *sockets) add(c net.Conn) (net.Conn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.aborted {
		_ = c.Close()
		return nil, errAborted
	}
	tc := &trackedConn{Conn: c, owner: s}
	s.open[tc] = struct{}{}
	return tc, nil
}

func (s *sockets) remove(tc *trackedConn) {
	s.mu.Lock()
	delete(s.open, tc)
	s.mu.Unlock()
}

func (s *sockets) abort() {
	s.mu.Lock()
	s.aborted = true
	conns := make([]*trackedConn, 0, len(s.open))
	for tc := range s.open {
		conns = append(conns, tc)
	}
	clear(s.open)
	s.mu.Unlock()
	for _, tc := range conns {
		_ = tc.Conn.Close()
	}
}

// trackedConn forgets itself when closed normally, so a long-lived control
// connection does not accumulate one entry per finished data transfer.
type trackedConn struct {
	net.Conn
	owner *sockets
}

func (t *trackedConn) Close() error {
	t.owner.remove(t)
	return t.Conn.Close()
}
