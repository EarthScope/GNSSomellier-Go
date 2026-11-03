package client

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestShutdownGivesWorkTheGracePeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lc := NewLifecycle(context.Background(), 0, 90*time.Second)
		defer lc.Close()

		lc.Shutdown(ErrShutdown)
		synctest.Wait()
		if !errors.Is(context.Cause(lc.Claim), ErrShutdown) {
			t.Errorf("claim cause = %v, want ErrShutdown", context.Cause(lc.Claim))
		}
		if lc.Work.Err() != nil {
			t.Fatal("work cancelled immediately; in-flight dates get no grace")
		}

		start := time.Now()
		<-lc.Work.Done()
		if d := time.Since(start); d != 90*time.Second {
			t.Errorf("work cancelled after %v, want the 90s grace", d)
		}
		if !errors.Is(context.Cause(lc.Work), ErrShutdown) {
			t.Errorf("work cause = %v, want ErrShutdown carried through", context.Cause(lc.Work))
		}
	})
}

func TestRunDeadlineStopsClaimingThenWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		lc := NewLifecycle(context.Background(), 50*time.Minute, 2*time.Minute)
		defer lc.Close()

		<-lc.Claim.Done()
		if d := time.Since(start); d != 50*time.Minute {
			t.Errorf("claim ended after %v, want --max-runtime", d)
		}
		<-lc.Work.Done()
		if d := time.Since(start); d != 52*time.Minute {
			t.Errorf("work ended after %v, want max-runtime + grace", d)
		}
		if !errors.Is(context.Cause(lc.Work), ErrRunDeadline) {
			t.Errorf("cause = %v, want ErrRunDeadline", context.Cause(lc.Work))
		}
	})
}

func TestAbortStopsEverythingAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lc := NewLifecycle(context.Background(), 0, time.Hour)
		defer lc.Close()
		lc.Shutdown(ErrShutdown) // first signal
		lc.Abort(ErrShutdown)    // second signal
		synctest.Wait()
		if lc.Work.Err() == nil {
			t.Error("abort did not cancel work")
		}
	})
}

func TestZeroGraceForInteractiveCommands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lc := NewLifecycle(context.Background(), 0, 0)
		defer lc.Close()
		lc.Shutdown(ErrShutdown)
		synctest.Wait()
		if lc.Work.Err() == nil {
			t.Error("with zero grace, Ctrl-C should cancel work immediately")
		}
	})
}

func TestCloseEndsBothContextsAndDisarmsTimers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lc := NewLifecycle(context.Background(), time.Hour, time.Hour)
		lc.Close()
		if lc.Claim.Err() == nil || lc.Work.Err() == nil {
			t.Fatal("Close left a context live")
		}
		// Neither the run deadline nor a grace timer may fire afterwards and
		// rewrite the reason the run ended.
		time.Sleep(3 * time.Hour)
		for name, ctx := range map[string]context.Context{"claim": lc.Claim, "work": lc.Work} {
			if c := context.Cause(ctx); !errors.Is(c, context.Canceled) {
				t.Errorf("%s cause = %v after Close, want context.Canceled", name, c)
			}
		}
	})
}
