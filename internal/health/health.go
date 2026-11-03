// Package health remembers which mirror hosts were unreachable, across runs, so
// discovery can skip them instead of paying their timeout on every run.
//
// The record is advisory. A host marked down is skipped and reported as
// unreachable until DownFor after its latest failure, then tried again; a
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

	mu    sync.Mutex
	hosts map[string]host
}

// Open loads the store at path. A missing file is normal on a first run and
// gives an empty store silently; an unreadable or corrupt one gives an empty
// store and a warning. An empty path gives a memory-only store.
func Open(path string) *Store {
	s := &Store{path: path, hosts: map[string]host{}}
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
	if f.Hosts != nil {
		s.hosts = f.Hosts
	}
	return s
}

// Down reports whether addr's latest outcome was a failure less than DownFor
// ago.
func (s *Store) Down(addr string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.hosts[addr]
	if !ok || h.Failures == 0 {
		return false
	}
	return time.Since(h.LastFailure) < DownFor
}

// Observe records one outcome for addr.
func (s *Store) Observe(addr string, reachable bool) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[addr]
	if reachable {
		h.Failures = 0
		h.LastSuccess = now
	} else {
		h.Failures++
		h.LastFailure = now
	}
	s.hosts[addr] = h
}

// Save writes the store to its file. It is a no-op for a memory-only store.
// The file is replaced by rename, so a concurrent reader or a second process
// saving to the same path never sees a torn file; the last writer wins.
func (s *Store) Save() error {
	if s.path == "" {
		return nil
	}
	s.mu.Lock()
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
