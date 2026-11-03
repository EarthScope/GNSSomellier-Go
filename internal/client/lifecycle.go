package client

import (
	"context"
	"errors"
	"sync"
	"time"
)

var (
	// ErrShutdown is the cause of a run stopped by SIGTERM or an interrupt.
	ErrShutdown = errors.New("shutdown requested")
	// ErrRunDeadline is the cause of a run that reached its --max-runtime.
	ErrRunDeadline = errors.New("run deadline reached")
)

// Lifecycle is the context tree for a command:
//
//	Claim  cancelled on shutdown or at the run deadline: start no new work.
//	Work   cancelled `grace` after Claim, or at once on Abort: stop everything.
//
// The split is what makes shutdown on Fargate clean. ECS sends SIGTERM and then
// SIGKILL after the task's stopTimeout (at most 120 s). Cancelling Claim at once
// and Work only after a grace period lets in-flight dates finish and record
// their manifests, instead of throwing away nearly-finished downloads. Leases
// are then released on a cleanup context that survives Work's cancellation, so
// another task can pick up the remaining dates immediately.
//
// Contexts here carry cancellation only; loggers and configuration are passed
// explicitly.
type Lifecycle struct {
	Claim context.Context
	Work  context.Context

	cancelClaim context.CancelCauseFunc
	cancelWork  context.CancelCauseFunc
	deadline    *time.Timer
	stopAfter   func() bool
	stopParent  func() bool

	mu    sync.Mutex
	grace *time.Timer
}

// NewLifecycle derives the tree from parent. maxRuntime, if positive, cancels
// Claim with ErrRunDeadline after that long; Work then follows after grace, so
// a run lasts at most maxRuntime + grace. A zero grace makes Work follow Claim
// immediately, which suits interactive commands.
func NewLifecycle(parent context.Context, maxRuntime, grace time.Duration) *Lifecycle {
	claim, cancelClaim := context.WithCancelCause(parent)
	// Work deliberately does not inherit Claim's cancellation: it outlives it
	// by the grace period.
	work, cancelWork := context.WithCancelCause(context.WithoutCancel(parent))

	lc := &Lifecycle{Claim: claim, Work: work, cancelClaim: cancelClaim, cancelWork: cancelWork}
	if maxRuntime > 0 {
		lc.deadline = time.AfterFunc(maxRuntime, func() { cancelClaim(ErrRunDeadline) })
	}
	lc.stopAfter = context.AfterFunc(claim, func() {
		cause := context.Cause(claim)
		if grace <= 0 {
			cancelWork(cause)
			return
		}
		lc.mu.Lock()
		lc.grace = time.AfterFunc(grace, func() { cancelWork(cause) })
		lc.mu.Unlock()
	})
	// A parent cancelled outright (rather than via Shutdown) ends Work too.
	lc.stopParent = context.AfterFunc(parent, func() { cancelWork(context.Cause(parent)) })
	return lc
}

// Shutdown stops claiming new work; work in progress has the grace period.
func (lc *Lifecycle) Shutdown(cause error) { lc.cancelClaim(cause) }

// Abort stops everything immediately.
func (lc *Lifecycle) Abort(cause error) {
	lc.cancelClaim(cause)
	lc.cancelWork(cause)
}

// Close releases the lifecycle's timers. Call it when the command finishes.
func (lc *Lifecycle) Close() {
	if lc.deadline != nil {
		lc.deadline.Stop()
	}
	lc.stopAfter()
	lc.stopParent()
	lc.mu.Lock()
	if lc.grace != nil {
		lc.grace.Stop()
	}
	lc.mu.Unlock()
	lc.cancelClaim(context.Canceled)
	lc.cancelWork(context.Canceled)
}
