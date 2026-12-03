package network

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

// downFor is how long a server that failed to answer stays down after its
// latest failure. Long enough to spare a run's worth of timeouts, short enough
// that a recovered server is trusted again the same day.
const downFor = 6 * time.Hour

// runDownAfter is how many failures in this run, with no success, mark a
// server down for the rest of the run. One is not enough: a single transient
// failure would skip a center's primary server for every later date of a
// multi-date run.
const runDownAfter = 2

const healthVersion = 1

type serverHealth struct {
	// Failures counts consecutive failures; a success resets it.
	Failures    int       `json:"failures"`
	LastFailure time.Time `json:"last_failure"`
	LastSuccess time.Time `json:"last_success"`
}

type healthFile struct {
	Version int                     `json:"version"`
	Hosts   map[string]serverHealth `json:"hosts"`
}

// health remembers which servers failed to answer, within a run and across
// runs. It is safe for concurrent use.
//
// The record is advisory. A missing, corrupt or unwritable file never fails a
// run: openHealth falls back to an empty record, and save reports its error
// for the caller to pass on.
type health struct {
	path string

	mu sync.Mutex
	// servers is the record as it will be saved: loaded entries updated by
	// every observe in this run.
	servers map[string]serverHealth
	// loaded is the record as openHealth read it. down judges the cross-run
	// window on it, not on servers, so this run's failures go through
	// runDownAfter.
	loaded map[string]serverHealth
	// runFailures and runSucceeded count observe calls in this process only.
	runFailures  map[string]int
	runSucceeded map[string]bool
	// observed is set by the first observe; until then save writes nothing,
	// so a run that contacts no server never creates or rewrites the file.
	observed bool
}

// openHealth loads the record at path. A missing file is normal on a first run
// and gives an empty record silently; an unreadable or corrupt one gives an
// empty record and a warning. An empty path gives a memory-only record.
func openHealth(path string) *health {
	h := &health{
		path:         path,
		servers:      map[string]serverHealth{},
		loaded:       map[string]serverHealth{},
		runFailures:  map[string]int{},
		runSucceeded: map[string]bool{},
	}
	if path == "" {
		return h
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return h
	}
	if err != nil {
		slog.Warn("server health file unreadable, starting empty", "path", path, "err", err)
		return h
	}
	var f healthFile
	if err := json.Unmarshal(b, &f); err != nil || f.Version != healthVersion {
		if err == nil {
			err = fmt.Errorf("unsupported version %d", f.Version)
		}
		slog.Warn("server health file corrupt, starting empty", "path", path, "err", err)
		return h
	}
	for k, v := range f.Hosts {
		h.servers[k] = v
		h.loaded[k] = v
	}
	return h
}

// down reports whether the server is being skipped: either its latest outcome
// as loaded was a failure less than downFor ago, or it failed at least
// runDownAfter times in this run without a success. A server loaded down stays
// down for the whole run, since skipping it means no success can clear it.
func (h *health) down(key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.loaded[key]; ok && s.Failures > 0 && time.Since(s.LastFailure) < downFor {
		return true
	}
	return h.runFailures[key] >= runDownAfter && !h.runSucceeded[key]
}

// observe records that the server answered an operation, or failed to.
func (h *health) observe(key string, answered bool) {
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.observed = true
	s := h.servers[key]
	if answered {
		s.Failures = 0
		s.LastSuccess = now
		h.runSucceeded[key] = true
	} else {
		s.Failures++
		s.LastFailure = now
		h.runFailures[key]++
	}
	h.servers[key] = s
}

// save writes the record to its file. It is a no-op for a memory-only record
// and when nothing was observed, so a run that contacted no server leaves the
// file as it found it. The file is replaced by rename, so a concurrent reader
// or a second process never sees a torn file; the last writer wins.
func (h *health) save() error {
	if h.path == "" {
		return nil
	}
	h.mu.Lock()
	if !h.observed {
		h.mu.Unlock()
		return nil
	}
	snap := make(map[string]serverHealth, len(h.servers))
	for k, v := range h.servers {
		snap[k] = v
	}
	h.mu.Unlock()

	b, err := json.Marshal(healthFile{Version: healthVersion, Hosts: snap})
	if err != nil {
		return err
	}
	dir := filepath.Dir(h.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".hosts-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), h.path)
}
