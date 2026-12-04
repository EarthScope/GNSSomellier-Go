// Package network reads files and directory listings from GNSS data centers
// and object stores: FTP, FTPS, SFTP, HTTP(S), S3, and directories declared as
// servers.
//
// The model is one Manager, many servers, several connections to each:
//
//	Manager
//	├── ftps://gdc.cddis.eosdis.nasa.gov   up to 4 at once   pool of 4 FTP connections
//	├── sftp://ftp.gfz-potsdam.de          up to 4 at once   pool of 4 SFTP sessions
//	├── https://igs.bkg.bund.de            up to 4 at once   net/http's own connections
//	└── s3://aiub                          up to 4 at once   the SDK's own connections
//
// A program makes one Manager and shares it. The Manager makes an entry for a
// server the first time it is asked about it and keeps it until Close. Each
// server's limit is its own (Server.MaxConns, from its center's spec), so the
// most a Manager does at once is the sum of the limits of the servers in use;
// there is no limit across servers.
//
// A Manager is addressed with catalog.Server values. Servers that name the same
// machine (the same protocol and host) share one entry, whichever centers
// declare them. An entry holds:
//
//   - A limiter. At most Server.MaxConns operations run against a server at
//     once, and all but one of those may be transfers, so a listing never
//     queues behind a server's worth of downloads. Any number of concurrent
//     calls is safe; the excess waits.
//   - Health. A server that repeatedly fails to answer is marked down, and
//     operations on it fail at once with ErrServerDown. The record is kept in
//     Options.HealthFile, so the next run skips it too.
//   - Listings. Identical concurrent listings share one request, and a
//     successful listing is kept for the life of the Manager.
//
// Each protocol is a backend behind those. FTP and SFTP hold connections of
// their own, in a pool the same size as the limiter; HTTP leaves pooling to
// net/http, and an object store to its SDK.
package network

import (
	"errors"
	"io"
	"time"
)

// Entry is one item in a directory listing.
type Entry struct {
	// Name is the entry's name, without its directory.
	Name string
	// Size is the size in bytes, or -1 when the server does not report one.
	Size int64
	// IsDir reports that the entry is a directory.
	IsDir bool
	// ModTime is when the entry was last changed, or the zero time when the
	// server does not say.
	ModTime time.Time
}

// Rewinder is a transfer destination that can be reset to empty. Fetch only
// retries a failed transfer when its destination is a Rewinder, since retrying
// into an ordinary writer would append to the partial data already written.
type Rewinder interface {
	io.Writer
	Rewind() error
}

var (
	// ErrNotFound reports a path the server says does not exist. It is never
	// retried.
	ErrNotFound = errors.New("not found")
	// ErrUnsupported reports a protocol with no backend.
	ErrUnsupported = errors.New("unsupported protocol")
	// ErrServerDown reports a server that is being skipped because it failed
	// to answer, in a recent run or repeatedly in this one. The message
	// carries the remedy, since it reaches users verbatim.
	ErrServerDown = errors.New(`server skipped: it failed to answer recently (retried after 6h; delete the health file or pass -health-file "" to retry now)`)
	// ErrClosed reports use of a Manager after Close.
	ErrClosed = errors.New("network manager closed")
	// ErrTimeout is the cause of a connection or metadata operation that
	// exceeded its deadline. It is not retried: a server that timed out once
	// rarely answers the next attempt, and each attempt costs a full timeout.
	ErrTimeout = errors.New("operation timed out")
	// ErrStalled is the cause of a transfer that made no progress for
	// Options.StallTimeout.
	ErrStalled = errors.New("transfer stalled")
	// ErrDenied reports a server that refused the credentials it was given,
	// or asked for some: an HTTP 401 or 403, an FTP 530, an SSH login
	// refused, or an object store's permission error. It is never retried,
	// since the next attempt would send the same credentials, and it says
	// nothing against the server's health.
	ErrDenied = errors.New("access denied: credentials missing or refused")
)

// Options configures a Manager. The zero value of any field selects its
// default. Connection limits are not here: each server declares its own.
type Options struct {
	// DialTimeout bounds connecting, TLS and login. Default 20s.
	DialTimeout time.Duration
	// MetaTimeout bounds one listing or stat. Default 30s.
	MetaTimeout time.Duration
	// StallTimeout ends a transfer that has received nothing for this long.
	// There is deliberately no total transfer deadline. Default 60s.
	StallTimeout time.Duration
	// MetaAttempts and TransferAttempts are total tries per operation,
	// including the first. Defaults 3 and 2.
	MetaAttempts     int
	TransferAttempts int
	// BackoffBase and BackoffMax shape exponential backoff between attempts.
	// Defaults 500ms and 10s.
	BackoffBase time.Duration
	BackoffMax  time.Duration
	// HealthFile is where servers that failed to answer are remembered
	// between runs. Empty keeps the record in memory for this Manager only.
	HealthFile string
	// Credentials supplies logins for HTTPS hosts, such as NASA Earthdata's
	// for CDDIS, or a bearer token for an API. Nil sends none beyond what
	// server specs carry. See Credentials, Netrc and DefaultNetrc.
	Credentials Credentials
}

func (o Options) withDefaults() Options {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	defInt := func(n *int, v int) {
		if *n <= 0 {
			*n = v
		}
	}
	def(&o.DialTimeout, 20*time.Second)
	def(&o.MetaTimeout, 30*time.Second)
	def(&o.StallTimeout, 60*time.Second)
	defInt(&o.MetaAttempts, 3)
	defInt(&o.TransferAttempts, 2)
	def(&o.BackoffBase, 500*time.Millisecond)
	def(&o.BackoffMax, 10*time.Second)
	return o
}
