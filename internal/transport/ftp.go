package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"strings"
	"time"

	"github.com/jlaffaye/ftp"
)

// ftpDriver holds one FTP control connection. Unlike the HTTP and file drivers
// it is stateful, which is why Host pools drivers rather than just bounding
// concurrency.
type ftpDriver struct {
	conn *ftp.ServerConn
}

// anonymous credentials are what every configured IGS center expects. A center
// needing real credentials would supply them through the spec's auth_required
// flag, which is not yet wired up.
const (
	anonUser = "anonymous"
	anonPass = "anonymous@earthscope.org"
)

func dialFTP(ctx context.Context, h *Host) (Driver, error) {
	addr := h.url.Host
	if !strings.Contains(addr, ":") {
		addr += ":21"
	}

	opts := []ftp.DialOption{
		ftp.DialWithContext(ctx),
		ftp.DialWithTimeout(30 * time.Second),
	}
	// A spec declaring ftps means explicit TLS (AUTH TLS) on the control
	// channel. CDDIS requires it.
	if h.scheme == "ftps" {
		opts = append(opts, ftp.DialWithExplicitTLS(&tls.Config{
			ServerName: h.url.Hostname(),
			MinVersion: tls.VersionTLS12,
		}))
	}

	conn, err := ftp.Dial(addr, opts...)
	if err != nil {
		// A center declared as plain ftp may still have been upgraded to
		// require TLS. Python tries both orders unconditionally; retrying once
		// with TLS covers the same case without a second dial on every host.
		if h.scheme == "ftp" {
			tlsConn, tlsErr := ftp.Dial(addr, append(opts,
				ftp.DialWithExplicitTLS(&tls.Config{
					ServerName: h.url.Hostname(),
					MinVersion: tls.VersionTLS12,
				}))...)
			if tlsErr == nil {
				conn = tlsConn
				err = nil
			}
		}
		if err != nil {
			return nil, fmt.Errorf("ftp dial %s: %w", addr, err)
		}
	}

	if err := conn.Login(anonUser, anonPass); err != nil {
		_ = conn.Quit()
		return nil, fmt.Errorf("ftp login %s: %w", addr, err)
	}
	return &ftpDriver{conn: conn}, nil
}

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

func (d *ftpDriver) Fetch(ctx context.Context, file string, w io.Writer) (int64, error) {
	r, err := d.conn.Retr(file)
	if err != nil {
		return 0, ftpErr(file, err)
	}
	defer r.Close()
	return io.Copy(w, &ctxReader{ctx: ctx, r: r})
}

func (d *ftpDriver) Close() error {
	if d.conn == nil {
		return nil
	}
	err := d.conn.Quit()
	d.conn = nil
	return err
}

// ftpErr maps reply 550 onto ErrNotFound so a genuinely absent path is
// reported as absence rather than retried as a failure.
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
