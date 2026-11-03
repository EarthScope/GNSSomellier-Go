// Package health remembers which mirror hosts were unreachable, across runs, so
// discovery can skip them instead of paying their timeout on every run.
//
// The record is advisory. A host loaded down is skipped and reported as
// unreachable until DownFor after its latest failure, then tried again; within
// a run a host is only demoted after runDownAfter failures and no success. A
// missing, corrupt or unwritable file never fails a run: Open falls back to an
// empty store and Save reports its error for the caller to log and ignore.
package health

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// DownFor is how long an unreachable host stays marked down after its latest
// failure. Long enough to spare a run's worth of timeouts, short enough that a
// recovered mirror is trusted again the same day.
const DownFor = 6 * time.Hour

// runDownAfter is how many failures in this run, with no success, demote a
// host for the rest of the run. One is not enough: a single transient failure
// would skip the primary mirror for every later date of a multi-date run and
// let the resolver fall through to a lower-preference center. Some demotion is
// still needed, because the transport breaker counts only dial failures: hosts
// that accept the login but whose data channels time out (IGN and Wuhan on
// 2026-11-02, about 70 s each) would otherwise be retried for every date.
const runDownAfter = 2

const version = 1

type host struct {
	// Failures counts consecutive failures; a success resets it.
	Failures    int       `json:"failures"`
	LastFailure time.Time `json:"last_failure"`
	LastSuccess time.Time `json:"last_success"`
}

type file struct {
	Version int             `json:"version"`
	Hosts   map[string]host `json:"hosts"`
}

// Store tracks host health. It is safe for concurrent use.
type Store struct {
	path string

	mu sync.Mutex
	// hosts is the record as it will be saved: loaded entries updated by
	// every Observe in this run.
	hosts map[string]host
	// loaded is the record as Open read it. Down judges the cross-run window
	// on it, not on hosts, so this run's failures go through runDownAfter.
	loaded map[string]host
	// runFailures and runSucceeded count Observe calls in this process only.
	runFailures  map[string]int
	runSucceeded map[string]bool
	// observed is set by the first Observe; until then Save writes nothing,
	// so commands that contact no host never create or rewrite the file.
	observed bool
}

// Open loads the store at path. A missing file is normal on a first run and
// gives an empty store silently; an unreadable or corrupt one gives an empty
// store and a warning. An empty path gives a memory-only store.
func Open(path string) *Store {
	s := &Store{
		path:         path,
		hosts:        map[string]host{},
		loaded:       map[string]host{},
		runFailures:  map[string]int{},
		runSucceeded: map[string]bool{},
	}
	if path == "" {
		return s
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s
	}
	if err != nil {
		slog.Warn("host health file unreadable, starting empty", "path", path, "err", err)
		return s
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil || f.Version != version {
		if err == nil {
			err = fmt.Errorf("unsupported version %d", f.Version)
		}
		slog.Warn("host health file corrupt, starting empty", "path", path, "err", err)
		return s
	}
	for k, v := range f.Hosts {
		s.hosts[k] = v
		s.loaded[k] = v
	}
	return s
}

// Down reports whether addr should be skipped: either its latest outcome as
// loaded by Open was a failure less than DownFor ago, or it failed at least
// runDownAfter times in this run without a success. A host loaded down stays
// down for the whole run, since skipping it means no in-run success can clear
// it.
func (s *Store) Down(addr string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h, ok := s.loaded[addr]; ok && h.Failures > 0 && time.Since(h.LastFailure) < DownFor {
		return true
	}
	return s.runFailures[addr] >= runDownAfter && !s.runSucceeded[addr]
}

// Observe records one outcome for addr, both in the record the next run loads
// and in this run's counts.
func (s *Store) Observe(addr string, reachable bool) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observed = true
	h := s.hosts[addr]
	if reachable {
		h.Failures = 0
		h.LastSuccess = now
		s.runSucceeded[addr] = true
	} else {
		h.Failures++
		h.LastFailure = now
		s.runFailures[addr]++
	}
	s.hosts[addr] = h
}

// Save writes the store to its file. It is a no-op for a memory-only store
// and when nothing was observed since Open, so a run that contacted no host
// leaves the file as it found it. The file is replaced by rename, so a
// concurrent reader or a second process saving to the same path never sees a
// torn file; the last writer wins.
func (s *Store) Save() error {
	if s.path == "" {
		return nil
	}
	s.mu.Lock()
	if !s.observed {
		s.mu.Unlock()
		return nil
	}
	snap := make(map[string]host, len(s.hosts))
	for k, v := range s.hosts {
		snap[k] = v
	}
	s.mu.Unlock()

	b, err := json.Marshal(file{Version: version, Hosts: snap})
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".hosts-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}
