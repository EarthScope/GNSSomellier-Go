package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/app"
)

// withSignals builds a Lifecycle driven by SIGINT and SIGTERM, and returns a
// function that releases it.
//
// The first signal shuts down gracefully: claiming stops, and in-flight work
// has the grace period. A second signal aborts at once. Interactive commands
// use zero grace, so a single Ctrl-C stops them immediately.
//
// This and the app package are the only places that know about process
// signals; everything below sees a context cancelled with a cause.
func withSignals(maxRuntime, grace time.Duration) (*app.Lifecycle, func()) {
	lc := app.NewLifecycle(context.Background(), maxRuntime, grace)

	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case <-sig:
			lc.Shutdown(app.ErrShutdown)
		case <-done:
			return
		}
		select {
		case <-sig:
			lc.Abort(app.ErrShutdown)
		case <-done:
		}
	}()

	return lc, func() {
		signal.Stop(sig)
		close(done)
		lc.Close()
	}
}

// exitError carries a specific process exit status out of a command.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }
