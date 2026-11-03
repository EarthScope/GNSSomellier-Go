// Package lease grants time-limited exclusive claims on units of work, so that
// identical tasks running concurrently divide a date range between them instead
// of duplicating it.
//
// A lease is held by one owner until it is released or its expiry passes. An
// owner keeps a lease alive by renewing it; a renewal that finds the lease
// re-granted to someone else fails with ErrLost, which is the signal to stop
// working on that unit. An expired lease may be taken over by anyone, so a task
// that is killed never blocks its work for longer than one TTL.
//
// Dir stores leases as files in a directory, serialised with flock. It suits a
// local or shared-POSIX workspace. An object-store implementation would use
// conditional writes (If-None-Match / If-Match) for the same three operations.
package lease

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

var (
	// ErrHeld reports that a live lease belongs to another owner.
	ErrHeld = errors.New("lease held by another owner")
	// ErrLost reports that a lease this owner held has been re-granted.
	ErrLost = errors.New("lease lost")
)

// Store grants leases.
type Store interface {
	// Acquire claims key for owner for ttl, or fails with ErrHeld when a
	// live lease belongs to someone else. An expired lease is taken over.
	Acquire(ctx context.Context, key, owner string, ttl time.Duration) (Lease, error)
}

// Lease is a granted claim.
type Lease interface {
	// Renew extends the lease by its TTL, or fails with ErrLost when it has
	// been re-granted.
	Renew(ctx context.Context) error
	// Release gives the lease up early, if this owner still holds it.
	Release(ctx context.Context) error
	// Expires is when the lease lapses unless renewed.
	Expires() time.Time
}

// record is the on-disk form. Token, not owner, identifies a grant: the same
// owner re-acquiring after expiry gets a new token, so a stale renewal from its
// earlier grant cannot extend the new one.
type record struct {
	Owner   string    `json:"owner"`
	Token   string    `json:"token"`
	Expires time.Time `json:"expires"`
}

// Dir is a Store backed by a directory.
type Dir struct {
	root string
}

// NewDir returns a Store rooted at root, creating it if needed.
func NewDir(root string) (*Dir, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &Dir{root: root}, nil
}

// Acquire implements Store.
func (d *Dir) Acquire(_ context.Context, key, owner string, ttl time.Duration) (Lease, error) {
	var out *dirLease
	err := d.locked(func() error {
		cur, err := d.read(key)
		switch {
		case err == nil && time.Now().Before(cur.Expires):
			return fmt.Errorf("%w: %s held by %s until %s",
				ErrHeld, key, cur.Owner, cur.Expires.Format(time.RFC3339))
		case err != nil && !errors.Is(err, os.ErrNotExist):
			return err
		}
		rec := record{Owner: owner, Token: token(), Expires: time.Now().Add(ttl)}
		if err := d.write(key, rec); err != nil {
			return err
		}
		out = &dirLease{dir: d, key: key, ttl: ttl, rec: rec}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

type dirLease struct {
	dir *Dir
	key string
	ttl time.Duration
	rec record
}

func (l *dirLease) Renew(_ context.Context) error {
	return l.dir.locked(func() error {
		cur, err := l.dir.read(l.key)
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s was removed", ErrLost, l.key)
		}
		if err != nil {
			return err
		}
		if cur.Token != l.rec.Token {
			return fmt.Errorf("%w: %s now held by %s", ErrLost, l.key, cur.Owner)
		}
		next := l.rec
		next.Expires = time.Now().Add(l.ttl)
		if err := l.dir.write(l.key, next); err != nil {
			return err
		}
		l.rec = next
		return nil
	})
}

func (l *dirLease) Release(_ context.Context) error {
	return l.dir.locked(func() error {
		cur, err := l.dir.read(l.key)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if cur.Token != l.rec.Token {
			return nil // someone else's now; not ours to remove
		}
		return os.Remove(l.dir.path(l.key))
	})
}

func (l *dirLease) Expires() time.Time { return l.rec.Expires }

// locked runs fn holding an exclusive lock on the directory. Every lease
// operation is a read-compare-write, and the lock is what makes it atomic
// across processes. Critical sections are a few small file operations.
func (d *Dir) locked(fn func() error) error {
	f, err := os.OpenFile(filepath.Join(d.root, ".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}

func (d *Dir) path(key string) string { return filepath.Join(d.root, key+".json") }

func (d *Dir) read(key string) (record, error) {
	b, err := os.ReadFile(d.path(key))
	if err != nil {
		return record{}, err
	}
	var r record
	if err := json.Unmarshal(b, &r); err != nil {
		return record{}, fmt.Errorf("lease %s: %w", key, err)
	}
	return r, nil
}

// write replaces the record atomically, so a reader never sees a partial one.
func (d *Dir) write(key string, r record) error {
	p := d.path(key)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".lease-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

func token() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	return hex.EncodeToString(b[:])
}
