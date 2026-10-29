package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jlaffaye/ftp"
)

// ftpDriver holds one FTP control connection plus whatever data connections the
// current command opened.
//
// jlaffaye/ftp's commands (LIST, RETR, SIZE) take no context and block on the
// socket. To make them cancellable every connection is dialed through a dial
// func that records it, and Abort closes them all, which fails the blocked read
// immediately. The Host arms Abort with context.AfterFunc for each operation.
type ftpDriver struct {
	conn  *ftp.ServerConn
	socks *sockets
}

// anonymous credentials are what every configured IGS center expects. A center
// requiring real credentials would need auth_required wiring, which the specs
// declare but nothing uses yet.
const (
	anonUser = "anonymous"
	anonPass = "anonymous@earthscope.org"
)

// FTP modes remembered per host.
const (
	modeUnknown int32 = iota
	modePlain
	modeTLS
)

// dialFTP connects using whichever mode last worked for the host.
//
// For a host of unknown mode declared as plain ftp, plain is tried first and
// explicit TLS only if the server *answered* and refused the plain login. A
// connection-level failure (timeout, refused, unreachable) will fail identically
// over TLS, so retrying it would only double the cost of a dead host.
func dialFTP(ctx context.Context, h *Host) (Driver, error) {
	addr := h.url.Host
	if !strings.Contains(addr, ":") {
		addr += ":21"
	}

	if h.scheme == "ftps" {
		return dialFTPMode(ctx, h, addr, true)
	}
	switch h.ftpMode.Load() {
	case modePlain:
		return dialFTPMode(ctx, h, addr, false)
	case modeTLS:
		return dialFTPMode(ctx, h, addr, true)
	}

	d, err := dialFTPMode(ctx, h, addr, false)
	if err == nil {
		h.ftpMode.Store(modePlain)
		return d, nil
	}
	var te *textproto.Error
	if !errors.As(err, &te) || ctx.Err() != nil {
		return nil, err
	}
	d, tlsErr := dialFTPMode(ctx, h, addr, true)
	if tlsErr != nil {
		return nil, fmt.Errorf("plain: %w; explicit TLS: %w", err, tlsErr)
	}
	h.ftpMode.Store(modeTLS)
	return d, nil
}

func dialFTPMode(ctx context.Context, h *Host, addr string, useTLS bool) (Driver, error) {
	socks := newSockets()
	// Greeting, AUTH TLS and login are reads on the control connection that
	// ignore ctx; abort the sockets if ctx ends while they are in progress.
	stop := context.AfterFunc(ctx, socks.abort)
	defer stop()

	var tlsCfg *tls.Config
	if useTLS {
		tlsCfg = &tls.Config{
			ServerName:         h.url.Hostname(),
			MinVersion:         tls.VersionTLS12,
			ClientSessionCache: h.tlsSessions,
		}
	}

	nd := &net.Dialer{Timeout: h.opts.DialTimeout, KeepAlive: 30 * time.Second}
	var controlUp atomic.Bool
	dialFunc := func(network, address string) (net.Conn, error) {
		if !controlUp.Load() {
			// The control connection: bounded by the dial context.
			c, err := nd.DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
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

	conn, err := ftp.Dial(addr, opts...)
	if err != nil {
		socks.abort()
		return nil, fmt.Errorf("ftp dial %s: %w", addr, err)
	}
	if err := conn.Login(anonUser, anonPass); err != nil {
		socks.abort()
		return nil, fmt.Errorf("ftp login %s: %w", addr, err)
	}
	controlUp.Store(true)
	return &ftpDriver{conn: conn, socks: socks}, nil
}

// The operations below ignore ctx: the library cannot use it. Cancellation
// reaches them through Abort.

func (d *ftpDriver) List(_ context.Context, dir string) ([]Entry, error) {
	items, err := d.conn.List(dir)
	if err != nil {
		return nil, ftpErr(dir, err)
	}
	out := make([]Entry, 0, len(items))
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
	return out, nil
}

func (d *ftpDriver) Stat(_ context.Context, file string) (Entry, error) {
	// SIZE is widely supported and cheap; MLST is not universal among the
	// configured centers.
	n, err := d.conn.FileSize(file)
	if err != nil {
		return Entry{}, ftpErr(file, err)
	}
	e := Entry{Name: base(file), Size: n}
	if t, err := d.conn.GetTime(file); err == nil {
		e.ModTime = t
	}
	return e, nil
}

func (d *ftpDriver) Fetch(_ context.Context, file string, w io.Writer) (int64, error) {
	r, err := d.conn.Retr(file)
	if err != nil {
		return 0, ftpErr(file, err)
	}
	n, err := io.Copy(w, r)
	if cerr := r.Close(); err == nil && cerr != nil {
		err = cerr
	}
	return n, err
}

// Abort closes every socket this driver opened, unblocking any command.
func (d *ftpDriver) Abort() { d.socks.abort() }

func (d *ftpDriver) Close() error {
	err := d.conn.Quit()
	d.socks.abort()
	return err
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
