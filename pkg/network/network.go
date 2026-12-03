// Package network reads files and directory listings from GNSS data centers
// and object stores: FTP, FTPS, HTTP(S), and directories declared as servers.
//
// A Client is addressed with catalog.Server values. Servers that name the same
// machine (the same protocol and host) share one set of state, whichever
// centers declare them:
//
//   - A limiter. At most Server.MaxConns operations run against a server at
//     once, and all but one of those may be transfers, so a listing never
//     queues behind a server's worth of downloads. Any number of concurrent
//     calls is safe; the excess waits.
//   - Health. A server that repeatedly fails to answer is marked down, and
//     operations on it fail at once with ErrServerDown. The record is kept in
//     Options.HealthFile, so the next run skips it too.
//   - Listings. Identical concurrent listings share one request, and a
//     successful listing is kept for the life of the Client.
//
// Each protocol is a backend behind those. Only FTP holds connections of its
// own, in a pool the same size as the limiter; HTTP leaves pooling to net/http.
package network

import (
	"errors"
	"io"
	"time"
)

// Entry is one item in a directory listing.
type Entry struct {
	Name string
	// Size is the size in bytes, or -1 when the server does not report one.
	Size    int64
	IsDir   bool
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
	// ErrClosed reports use of a Client after Close.
	ErrClosed = errors.New("network client closed")
	// ErrTimeout is the cause of a connection or metadata operation that
	// exceeded its deadline. It is not retried: a server that timed out once
	// rarely answers the next attempt, and each attempt costs a full timeout.
	ErrTimeout = errors.New("operation timed out")
	// ErrStalled is the cause of a transfer that made no progress for
	// Options.StallTimeout.
	ErrStalled = errors.New("transfer stalled")
)

// Options configures a Client. The zero value of any field selects its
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
	// between runs. Empty keeps the record in memory for this Client only.
	HealthFile string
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
