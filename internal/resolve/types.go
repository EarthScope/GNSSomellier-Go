package resolve

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/discover"
	"github.com/EarthScope/GNSSomellier-Go/internal/spec"
)

// Set is a fetch set: the products to keep complete for each date, with the
// preference cascade used to choose between sources. It uses the dependency
// spec YAML shape.
type Set struct {
	Name   string
	Spec   *spec.DependencySpec
	Digest string // sha256 of the file's bytes; changing the set invalidates its manifests
}

// LoadSet reads a fetch set from a YAML file.
func LoadSet(path string) (*Set, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := spec.LoadDependencies(path)
	if err != nil {
		return nil, err
	}
	if len(s.Deps) == 0 {
		return nil, fmt.Errorf("%s: fetch set lists no dependencies", path)
	}
	if strings.ContainsAny(s.Name, `/\`) {
		return nil, fmt.Errorf("%s: fetch set name %q must not contain a path separator", path, s.Name)
	}
	sum := sha256.Sum256(b)
	return &Set{Name: s.Name, Spec: s, Digest: "sha256:" + hex.EncodeToString(sum[:])}, nil
}

// Status is the outcome for one date.
type Status string

const (
	// Complete: every required product is present and the manifest was
	// written by this run.
	Complete Status = "complete"
	// AlreadyComplete: a valid manifest showed nothing to do.
	AlreadyComplete Status = "already-complete"
	// Resolved: a dry run found every required product.
	Resolved Status = "resolved"
	// Missing: a required product was not found, and every source answered.
	Missing Status = "missing"
	// Unreachable: a required product was not found, and some sources could
	// not be asked. The answer may change when they recover.
	Unreachable Status = "unreachable"
	// Failed: a product was found but could not be fetched or recorded.
	Failed Status = "failed"
	// Held: another task holds this date's block.
	Held Status = "held"
	// Cancelled: work stopped before the date finished: shutdown grace
	// expired, the run deadline passed, or the block's lease was lost.
	Cancelled Status = "cancelled"
	// NotStarted: claiming stopped before this date's block was reached.
	NotStarted Status = "not-started"
)

// ItemStatus is the outcome for one dependency on one date.
type ItemStatus string

const (
	ItemLocal       ItemStatus = "workspace"
	ItemFetched     ItemStatus = "fetched"
	ItemRemote      ItemStatus = "remote" // found, not fetched (dry run)
	ItemMissing     ItemStatus = "missing"
	ItemUnreachable ItemStatus = "unreachable"
	ItemFailed      ItemStatus = "failed"
)

// ItemResult is one dependency's outcome.
type ItemResult struct {
	Product  string
	Required bool
	Status   ItemStatus
	// Source is "workspace" or "remote".
	Source string
	Path   string
	Size   int64
	// Bytes transferred by this item's fetch; zero when shared or cached.
	Bytes  int64
	URI    string
	Values map[string]string
	Err    error
}

// DateResult is one date's outcome.
type DateResult struct {
	Date   time.Time
	Status Status
	Items  []ItemResult
	Err    error
}

// Report accounts for every date in a run.
type Report struct {
	Dates                     []DateResult
	BlocksClaimed, BlocksHeld int
	// Stopped is why claiming ended early (shutdown or run deadline), or nil
	// if every block was attempted.
	Stopped error
	// Errors are failures to claim blocks, other than being held.
	Errors []error
}

// Count returns how many dates ended with status s.
func (r Report) Count(s Status) int {
	n := 0
	for _, d := range r.Dates {
		if d.Status == s {
			n++
		}
	}
	return n
}

// Bytes totals the bytes transferred.
func (r Report) Bytes() int64 {
	var n int64
	for _, d := range r.Dates {
		for _, it := range d.Items {
			n += it.Bytes
		}
	}
	return n
}

// ---------------------------------------------------------------------------

// days returns each UTC date from start to end inclusive.
func days(start, end time.Time) []time.Time {
	start = truncateDay(start)
	end = truncateDay(end)
	var out []time.Time
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		out = append(out, d)
	}
	return out
}

func truncateDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// gpsEpoch is the start of GPS week 0 (a Sunday).
var gpsEpoch = time.Date(1980, time.January, 6, 0, 0, 0, 0, time.UTC)

// blocksOf groups dates into blocks of n days counted from the GPS epoch, so a
// 7-day block is exactly a GPS week and its id is the GPS week number.
func blocksOf(dates []time.Time, n int) []block {
	var out []block
	for _, d := range dates {
		id := int(d.Sub(gpsEpoch).Hours()/24) / n
		if len(out) == 0 || out[len(out)-1].id != id {
			out = append(out, block{id: id})
		}
		out[len(out)-1].dates = append(out[len(out)-1].dates, d)
	}
	return out
}

func constraints(c map[string]spec.Str) map[string][]string {
	if len(c) == 0 {
		return nil
	}
	out := make(map[string][]string, len(c))
	for k, v := range c {
		out[k] = []string{string(v)}
	}
	return out
}

func preferences(ps []spec.Preference) []discover.Preference {
	out := make([]discover.Preference, 0, len(ps))
	for _, p := range ps {
		out = append(out, discover.Preference{Field: p.Parameter, Order: p.Sorting})
	}
	return out
}

func cloneWhere(w map[string][]string) map[string][]string {
	out := make(map[string][]string, len(w)+1)
	for k, v := range w {
		out[k] = v
	}
	return out
}

// statSize prefers the size on disk (after any decompression) to the size the
// server listed, since the manifest validates against what is on disk.
func statSize(path string, listed int64) int64 {
	if fi, err := os.Stat(path); err == nil {
		return fi.Size()
	}
	return listed
}
