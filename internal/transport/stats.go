package transport

import (
	"sync/atomic"
	"time"
)

// hostCounters are updated from every operation goroutine, so they are atomics
// rather than fields behind the host's locks.
type hostCounters struct {
	dials        atomic.Int64
	dialFailures atomic.Int64
	reuses       atomic.Int64
	expired      atomic.Int64
	listings     atomic.Int64
	retries      atomic.Int64
	stalls       atomic.Int64
	aborts       atomic.Int64
	checkoutWait atomic.Int64 // nanoseconds
	bytes        atomic.Int64
}

// HostStats is a snapshot of one host's activity.
type HostStats struct {
	Addr string
	// Dials counts connections opened; Reuses counts operations served by an
	// already-open connection. A healthy run reuses far more than it dials.
	Dials, DialFailures, Reuses int64
	// Expired counts pooled connections discarded for idling past IdleTTL.
	Expired int64
	// Listings counts directory listings sent to the server, retries included.
	// Requests answered from the cache, shared with a concurrent caller, or
	// refused before reaching the server (open circuit, failed dial) are not.
	Listings int64
	// Retries counts attempts after the first; Stalls counts transfers ended by
	// the watchdog; Aborts counts operations interrupted mid-flight.
	Retries, Stalls, Aborts int64
	// CheckoutWait is the total time operations spent waiting for a slot. A
	// large value means MaxConns for this host is the bottleneck.
	CheckoutWait time.Duration
	Bytes        int64
	// CircuitOpen reports the host is currently being skipped.
	CircuitOpen bool
}

// Stats snapshots the host's counters.
func (h *Host) Stats() HostStats {
	c := &h.stats
	return HostStats{
		Addr:         h.addr,
		Dials:        c.dials.Load(),
		DialFailures: c.dialFailures.Load(),
		Reuses:       c.reuses.Load(),
		Expired:      c.expired.Load(),
		Listings:     c.listings.Load(),
		Retries:      c.retries.Load(),
		Stalls:       c.stalls.Load(),
		Aborts:       c.aborts.Load(),
		CheckoutWait: time.Duration(c.checkoutWait.Load()),
		Bytes:        c.bytes.Load(),
		CircuitOpen:  h.brk.isOpen(),
	}
}
