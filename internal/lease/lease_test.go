package lease_test

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/lease"
)

func store(t *testing.T) *lease.Dir {
	t.Helper()
	d, err := lease.NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestExclusive(t *testing.T) {
	d := store(t)
	if _, err := d.Acquire(t.Context(), "set/block-2349", "a", time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Acquire(t.Context(), "set/block-2349", "b", time.Hour); !errors.Is(err, lease.ErrHeld) {
		t.Errorf("second owner: err = %v, want ErrHeld", err)
	}
	if _, err := d.Acquire(t.Context(), "set/block-2350", "b", time.Hour); err != nil {
		t.Errorf("different key: %v", err)
	}
}

// The property the resolver depends on: N tasks racing for one block, exactly
// one wins. Each Acquire opens its own lock file descriptor, so this exercises
// flock the same way separate processes would.
func TestConcurrentAcquireHasOneWinner(t *testing.T) {
	d := store(t)
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			_, err := d.Acquire(t.Context(), "k", string(rune('a'+i)), time.Hour)
			if err == nil {
				wins.Add(1)
			} else if !errors.Is(err, lease.ErrHeld) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := wins.Load(); n != 1 {
		t.Errorf("%d owners acquired the same lease, want 1", n)
	}
}

func TestExpiredLeaseIsTakenOverAndOldOwnerLosesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := store(t)
		old, err := d.Acquire(t.Context(), "k", "killed-task", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute + time.Second)

		if _, err := d.Acquire(t.Context(), "k", "new-task", time.Minute); err != nil {
			t.Fatalf("takeover of expired lease: %v", err)
		}
		// The old owner may only now notice; its renewal must not extend the
		// new owner's grant.
		if err := old.Renew(t.Context()); !errors.Is(err, lease.ErrLost) {
			t.Errorf("stale renew: err = %v, want ErrLost", err)
		}
	})
}

func TestRenewExtends(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := store(t)
		l, err := d.Acquire(t.Context(), "k", "a", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		for range 5 {
			time.Sleep(40 * time.Second)
			if err := l.Renew(t.Context()); err != nil {
				t.Fatalf("renew: %v", err)
			}
		}
		// 200s have passed, far beyond the original minute.
		if _, err := d.Acquire(t.Context(), "k", "b", time.Minute); !errors.Is(err, lease.ErrHeld) {
			t.Errorf("renewed lease was taken over: %v", err)
		}
	})
}

func TestReleaseOnlyRemovesOwnGrant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := store(t)
		old, _ := d.Acquire(t.Context(), "k", "a", time.Minute)
		time.Sleep(2 * time.Minute)
		if _, err := d.Acquire(t.Context(), "k", "b", time.Hour); err != nil {
			t.Fatal(err)
		}
		// a's late cleanup must not free b's lease.
		if err := old.Release(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Acquire(t.Context(), "k", "c", time.Hour); !errors.Is(err, lease.ErrHeld) {
			t.Errorf("stale release freed another owner's lease: %v", err)
		}
	})
}

func TestReleaseFreesImmediately(t *testing.T) {
	d := store(t)
	l, _ := d.Acquire(t.Context(), "k", "a", time.Hour)
	if err := l.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Acquire(t.Context(), "k", "b", time.Hour); err != nil {
		t.Errorf("after release: %v", err)
	}
}
