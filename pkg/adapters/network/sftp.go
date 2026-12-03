package network

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sftpBackend serves SFTP from a pool of SSH connections.
//
// An SFTP session could carry several requests at once, but most of the
// library's calls take no context, and the only way to unblock one is to close
// its connection. Giving each operation a connection of its own, as FTP does,
// means cancelling one never disturbs another.
//
// The server's host key is not verified. The archives read here are public
// and nothing is uploaded, so the exposure is a forged listing or file, the
// same as over plain FTP or HTTP; verifying would need a known-hosts source
// that the specifications do not have.
type sftpBackend struct {
	addr string // host:port
	cfg  *ssh.ClientConfig
	srv  *server
	pool *connPool[*sftpConn]
}

// sftpConn is one SSH connection and the SFTP session on it.
type sftpConn struct {
	raw    net.Conn
	ssh    *ssh.Client
	client *sftp.Client
}

// abort closes the socket, which fails whatever call is blocked on it.
func (c *sftpConn) abort() { _ = c.raw.Close() }

func (c *sftpConn) close() {
	_ = c.client.Close()
	_ = c.ssh.Close()
}

func newSFTPBackend(srv catalog.Server, o Options, s *server) (*sftpBackend, error) {
	user, pass := anonUser, anonPass
	if srv.User != "" {
		user, pass = srv.User, srv.Password
	}
	b := &sftpBackend{
		addr: srv.Host,
		srv:  s,
		cfg: &ssh.ClientConfig{
			User: user,
			Auth: []ssh.AuthMethod{
				ssh.Password(pass),
				// Some servers offer only keyboard-interactive, and ask for
				// the password as its one question.
				ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
					answers := make([]string, len(questions))
					for i := range answers {
						answers[i] = pass
					}
					return answers, nil
				}),
			},
			HostKeyCallback: ssh.InsecureIgnoreHostKey(),
			Timeout:         o.DialTimeout,
		},
	}
	if _, _, err := net.SplitHostPort(srv.Host); err != nil {
		b.addr = net.JoinHostPort(srv.Host, "22")
	}
	pool, err := newConnPool(limitOf(srv), o.DialTimeout, s, b.dial)
	if err != nil {
		return nil, err
	}
	b.pool = pool
	return b, nil
}

// dial opens one SSH connection and starts an SFTP session on it.
func (b *sftpBackend) dial(ctx context.Context) (*sftpConn, error) {
	raw, err := (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", b.addr)
	if err != nil {
		return nil, fmt.Errorf("sftp dial %s: %w", b.addr, err)
	}
	// The handshake reads and writes the socket without consulting ctx.
	if deadline, ok := ctx.Deadline(); ok {
		_ = raw.SetDeadline(deadline)
	}
	conn, chans, reqs, err := ssh.NewClientConn(raw, b.addr, b.cfg)
	if err != nil {
		_ = raw.Close()
		// The ssh package has no typed error for a refused login, only this
		// message.
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, fmt.Errorf("sftp login %s: %w: %w", b.addr, ErrDenied, err)
		}
		return nil, fmt.Errorf("sftp login %s: %w", b.addr, err)
	}
	client := ssh.NewClient(conn, chans, reqs)
	session, err := sftp.NewClient(client)
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("sftp session %s: %w", b.addr, err)
	}
	_ = raw.SetDeadline(time.Time{})
	// An SFTP session is the server serving files, not merely accepting a
	// login.
	b.srv.markAnswered()
	return &sftpConn{raw: raw, ssh: client, client: session}, nil
}

func (b *sftpBackend) List(ctx context.Context, dir string) ([]Entry, error) {
	var out []Entry
	err := b.pool.with(ctx, func(c *sftpConn) error {
		items, err := c.client.ReadDirContext(ctx, dir)
		if err != nil {
			return sftpErr(dir, err)
		}
		out = make([]Entry, 0, len(items))
		for _, it := range items {
			out = append(out, Entry{Name: it.Name(), Size: it.Size(), IsDir: it.IsDir(), ModTime: it.ModTime()})
		}
		return nil
	})
	return out, err
}

func (b *sftpBackend) Stat(ctx context.Context, file string) (Entry, error) {
	var out Entry
	err := b.pool.with(ctx, func(c *sftpConn) error {
		fi, err := c.client.Stat(file)
		if err != nil {
			return sftpErr(file, err)
		}
		out = Entry{Name: fi.Name(), Size: fi.Size(), IsDir: fi.IsDir(), ModTime: fi.ModTime()}
		return nil
	})
	return out, err
}

func (b *sftpBackend) Fetch(ctx context.Context, file string, w io.Writer) (int64, error) {
	var n int64
	err := b.pool.with(ctx, func(c *sftpConn) error {
		f, err := c.client.Open(file)
		if err != nil {
			return sftpErr(file, err)
		}
		defer f.Close()
		// WriteTo reads the file with concurrent requests, which is much
		// faster over a long link than one read at a time.
		n, err = f.WriteTo(w)
		return err
	})
	return n, err
}

// Close closes every pooled connection. It waits for connections in use to be
// returned.
func (b *sftpBackend) Close() error {
	b.pool.close()
	return nil
}

// sftpErr reports a missing path as ErrNotFound and a refusal as ErrDenied.
func sftpErr(path string, err error) error {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("%s: %w", path, ErrNotFound)
	case errors.Is(err, os.ErrPermission):
		return fmt.Errorf("%s: %w: %w", path, ErrDenied, err)
	}
	return fmt.Errorf("%s: %w", path, err)
}
