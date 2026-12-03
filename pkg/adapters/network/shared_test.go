package network

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// blocking returns a call that counts invocations and waits for release or for
// its own context to end.
func blocking(calls *atomic.Int32, release <-chan struct{}, cancelled *atomic.Bool) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		calls.Add(1)
		select {
		case <-release:
			return "value", nil
		case <-ctx.Done():
			cancelled.Store(true)
			return "", ctx.Err()
		}
	}
}

func TestConcurrentCallersShareOneCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newShared[string, string]()
		var calls atomic.Int32
		var cancelled atomic.Bool
		release := make(chan struct{})

		results := make(chan string, 5)
		for range 5 {
			go func() {
				v, err := g.do(t.Context(), "k", blocking(&calls, release, &cancelled))
				if err != nil {
					t.Error(err)
				}
				results <- v
			}()
		}
		synctest.Wait()
		close(release)
		for range 5 {
			if v := <-results; v != "value" {
				t.Errorf("got %q", v)
			}
		}
		if n := calls.Load(); n != 1 {
			t.Errorf("fn ran %d times, want 1", n)
		}
	})
}

// The defect shared exists to fix: with singleflight.Do, the first caller's
// cancellation fails everyone waiting on the same key.
func TestOneWaiterLeavingDoesNotFailOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newShared[string, string]()
		var calls atomic.Int32
		var cancelled atomic.Bool
		release := make(chan struct{})

		firstCtx, cancelFirst := context.WithCancel(t.Context())
		firstErr := make(chan error, 1)
		go func() {
			_, err := g.do(firstCtx, "k", blocking(&calls, release, &cancelled))
			firstErr <- err
		}()
		synctest.Wait()

		others := make(chan string, 2)
		for range 2 {
			go func() {
				v, _ := g.do(t.Context(), "k", blocking(&calls, release, &cancelled))
				others <- v
			}()
		}
		synctest.Wait()

		cancelFirst()
		if err := <-firstErr; !errors.Is(err, context.Canceled) {
			t.Errorf("first caller err = %v, want Canceled", err)
		}
		synctest.Wait()
		if cancelled.Load() {
			t.Fatal("shared call was cancelled while other waiters remained")
		}

		close(release)
		for range 2 {
			if v := <-others; v != "value" {
				t.Errorf("remaining waiter got %q", v)
			}
		}
	})
}

func TestLastWaiterLeavingCancelsCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newShared[string, string]()
		var calls atomic.Int32
		var cancelled atomic.Bool
		release := make(chan struct{})

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{}, 2)
		for range 2 {
			go func() {
				g.do(ctx, "k", blocking(&calls, release, &cancelled))
				done <- struct{}{}
			}()
		}
		synctest.Wait()
		cancel()
		<-done
		<-done
		synctest.Wait()
		if !cancelled.Load() {
			t.Error("call kept running after every waiter left")
		}
	})
}

func TestCallerAfterAbandonmentStartsFresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newShared[string, string]()
		var calls atomic.Int32
		var cancelled atomic.Bool
		release := make(chan struct{})

		ctx, cancel := context.WithCancel(t.Context())
		go g.do(ctx, "k", blocking(&calls, release, &cancelled))
		synctest.Wait()
		cancel()
		synctest.Wait()

		// A new caller must not join the torn-down call and inherit its
		// cancellation error.
		got := make(chan error, 1)
		go func() {
			_, err := g.do(t.Context(), "k", blocking(&calls, release, &cancelled))
			got <- err
		}()
		synctest.Wait()
		close(release)
		if err := <-got; err != nil {
			t.Errorf("fresh caller got %v", err)
		}
		if n := calls.Load(); n != 2 {
			t.Errorf("fn ran %d times, want 2", n)
		}
	})
}

func TestErrorsAreNotCached(t *testing.T) {
	g := newShared[string, int]()
	var calls atomic.Int32
	boom := errors.New("boom")
	fn := func(context.Context) (int, error) {
		if calls.Add(1) == 1 {
			return 0, boom
		}
		return 7, nil
	}
	if _, err := g.do(t.Context(), "k", fn); !errors.Is(err, boom) {
		t.Fatalf("first call err = %v", err)
	}
	if v, err := g.do(t.Context(), "k", fn); err != nil || v != 7 {
		t.Errorf("retry got %d, %v; want 7, nil", v, err)
	}
}

type ctxKey struct{}

func TestCallKeepsValuesButNotCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newShared[string, string]()
		parent, cancel := context.WithCancel(context.WithValue(t.Context(), ctxKey{}, "trace-1"))
		callCtx := make(chan context.Context, 1)
		release := make(chan struct{})

		// The first caller must be the one that starts the call, so start it
		// and let it reach fn before anyone else joins.
		go g.do(parent, "k", func(ctx context.Context) (string, error) {
			callCtx <- ctx
			<-release
			return "", nil
		})
		synctest.Wait()
		ctx := <-callCtx
		if v, _ := ctx.Value(ctxKey{}).(string); v != "trace-1" {
			t.Errorf("value = %q, want trace-1 carried from the first caller", v)
		}

		// A second waiter keeps the call alive after the first leaves.
		joined := make(chan error, 1)
		go func() {
			_, err := g.do(t.Context(), "k", func(context.Context) (string, error) {
				t.Error("second caller started its own call instead of joining")
				return "", nil
			})
			joined <- err
		}()
		synctest.Wait()

		cancel()
		synctest.Wait()
		if ctx.Err() != nil {
			t.Error("the first caller's cancellation reached the shared call")
		}
		close(release)
		if err := <-joined; err != nil {
			t.Errorf("joined caller: %v", err)
		}
	})
}
