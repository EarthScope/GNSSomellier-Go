package transport

import (
	"sync"
	"time"
)

type breakerState uint8

const (
	closed breakerState = iota
	open
	halfOpen
)

// breaker stops dialing a host that keeps failing.
//
// Closed: dials proceed; consecutive failures are counted. Open: after threshold
// consecutive failures, dials fail immediately with ErrCircuitOpen until the
// cooldown passes. Half-open: one probe dial is admitted; success closes the
// circuit, failure reopens it for another cooldown.
//
// Without it, a center that is down costs a full dial timeout on every listing
// and every retry for the whole run.
type breaker struct {
	threshold int
	cooldown  time.Duration

	mu       sync.Mutex
	state    breakerState
	fails    int
	openedAt time.Time
	probing  bool
}

// allow reports whether a dial may proceed. In half-open state only one caller
// is admitted until it reports success, failure or abandonment.
func (b *breaker) allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch b.state {
	case open:
		if time.Since(b.openedAt) < b.cooldown {
			return false
		}
		b.state = halfOpen
		b.probing = true
		return true
	case halfOpen:
		if b.probing {
			return false
		}
		b.probing = true
		return true
	default:
		return true
	}
}

func (b *breaker) success() {
	b.mu.Lock()
	b.state, b.fails, b.probing = closed, 0, false
	b.mu.Unlock()
}

func (b *breaker) failure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.fails++
	if b.state == halfOpen || b.fails >= b.threshold {
		b.state = open
		b.openedAt = time.Now()
		b.probing = false
	}
}

// abandon records a dial that ended for reasons unrelated to the server, such as
// the caller's cancellation. It neither counts as a failure nor resets the count,
// but it frees the half-open probe for someone else.
func (b *breaker) abandon() {
	b.mu.Lock()
	b.probing = false
	b.mu.Unlock()
}

// isOpen reports whether the circuit is currently refusing dials.
func (b *breaker) isOpen() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state == open && time.Since(b.openedAt) < b.cooldown
}
