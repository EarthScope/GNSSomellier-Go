// Package discover executes a plan: it lists the planned directories, matches
// filenames, and returns ranked results.
//
// One behavioural change from the Python WormHole is worth calling out. Python
// turns every listing failure into an empty list plus a log warning, which makes
// "this center is unreachable" indistinguishable from "this center has no data
// for that day" — a search against a down server reports zero results and exit
// code 1, the same as a successful search that found nothing. Here failures are
// collected and returned alongside the results, so a caller can tell the two
// apart and the CLI can say so.
package discover

import (
	"context"
	"errors"
	"fmt"
	"path"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/EarthScope/gnssommelier/internal/plan"
	"github.com/EarthScope/gnssommelier/internal/transport"
	"golang.org/x/sync/errgroup"
)

// Result is one discovered file.
type Result struct {
	Product  string
	Center   string
	Host     string
	Protocol string
	Dir      string
	Filename string
	Size     int64
	Local    bool

	// Values holds the field values for this file, including any recovered
	// from the filename by the matcher's capture groups.
	Values map[string]string
	// Checksum is the expected digest declared by the center, when it pins one.
	Checksum string

	target *plan.Target
}

// URI is the absolute location of the file.
func (r Result) URI() string {
	if r.Local {
		return path.Join(r.Host, r.Dir, r.Filename)
	}
	return strings.TrimRight(r.Host, "/") + "/" +
		strings.Trim(r.Dir, "/") + "/" + r.Filename
}

// RemotePath is the path to pass to the transport for a fetch.
func (r Result) RemotePath() string { return path.Join(r.Dir, r.Filename) }

// Center code and timeliness are the two fields geodetic callers reach for most,
// so they get accessors rather than map lookups at every call site.

// AnalysisCenter returns the AAA field, or "" when the product has none.
func (r Result) AnalysisCenter() string { return r.Values["AAA"] }

// Timeliness returns the TTT field ("FIN", "RAP", "ULT"), or "".
func (r Result) Timeliness() string { return r.Values["TTT"] }

// Target returns the plan target this result came from.
func (r Result) Target() *plan.Target { return r.target }

// Failure records a directory that could not be listed.
type Failure struct {
	Center string
	Host   string
	Dir    string
	Err    error
}

func (f Failure) Error() string {
	loc := f.Host
	if f.Dir != "" {
		loc = strings.TrimRight(f.Host, "/") + "/" + strings.TrimLeft(f.Dir, "/")
	}
	if f.Center != "" {
		return fmt.Sprintf("%s (%s): %v", f.Center, loc, f.Err)
	}
	return fmt.Sprintf("%s: %v", loc, f.Err)
}

// Report is the outcome of a search.
type Report struct {
	Results []Result
	// Failures lists directories that could not be listed. A non-empty
	// Failures with empty Results means "could not tell", not "nothing there".
	Failures []Failure
	// Listed counts the unique directories successfully listed.
	Listed int
}

// Absent reports whether the search completed everywhere and genuinely found
// nothing, as opposed to failing to reach some sources.
func (r Report) Absent() bool { return len(r.Results) == 0 && len(r.Failures) == 0 }

// Finder runs searches.
type Finder struct {
	pool    *transport.Pool
	planner *plan.Planner
	// fanout caps concurrent listing goroutines. The transport pool bounds
	// network concurrency; this bounds goroutines and memory.
	fanout int
}

// New returns a Finder.
func New(p *plan.Planner, pool *transport.Pool) *Finder {
	return &Finder{pool: pool, planner: p, fanout: max(4*runtime.NumCPU(), 16)}
}

// Query describes a search.
type Query struct {
	plan.Request
	// Prefer ranks results without excluding any. Applied in order, so the
	// first preference is the primary sort key.
	Prefer []Preference
	// Locals are workspace host addresses to search before remote centers.
	Locals []LocalSource
}

// LocalSource is a workspace directory to search alongside remote centers.
type LocalSource struct {
	// ID is the workspace alias, reported as the result's center.
	ID string
	// Root is the base directory or bucket URI.
	Root string
	// Dir is the rendered directory beneath Root that holds this product.
	Dir string
}

// Search plans the query, lists every planned directory once, and returns
// ranked results.
func (f *Finder) Search(ctx context.Context, q Query) (Report, error) {
	targets, err := f.planner.Plan(q.Request)
	if err != nil {
		return Report{}, err
	}

	groups := groupByDir(targets)
	if len(groups) == 0 {
		return Report{}, nil
	}

	var (
		mu       sync.Mutex
		results  []Result
		failures []Failure
		listed   int
	)

	// gctx is cancelled as soon as Wait returns, so the completion check below
	// must consult the caller's context, not this one.
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(f.fanout)

	for _, grp := range groups {
		grp := grp
		g.Go(func() error {
			host, err := f.pool.Host(grp.host)
			if err != nil {
				mu.Lock()
				failures = append(failures, Failure{
					Center: grp.center, Host: grp.host, Dir: grp.dir, Err: err,
				})
				mu.Unlock()
				return nil // a bad host must not abort the whole search
			}

			entries, err := host.List(gctx, grp.dir)
			if err != nil {
				// An absent directory is a normal negative result for a date a
				// center has not published; anything else is a real failure.
				if !errors.Is(err, transport.ErrNotFound) {
					mu.Lock()
					failures = append(failures, Failure{
						Center: grp.center, Host: grp.host, Dir: grp.dir, Err: err,
					})
					mu.Unlock()
				}
				return nil
			}

			found := matchGroup(grp, entries)

			mu.Lock()
			listed++
			results = append(results, found...)
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return Report{}, err
	}
	// A cancelled or timed-out search is an error, not a report of partial
	// failures: the caller must not read "nothing found" out of "gave up".
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}

	results = dedupe(results)
	Rank(results, q.Prefer)
	return Report{Results: results, Failures: failures, Listed: listed}, nil
}

// dirGroup collects every target that shares one host and directory, so the
// directory is listed once no matter how many product variants point at it.
type dirGroup struct {
	host    string
	dir     string
	center  string
	local   bool
	targets []*plan.Target
}

func groupByDir(targets []plan.Target) []dirGroup {
	index := map[string]int{}
	var out []dirGroup
	for i := range targets {
		t := &targets[i]
		if t.Dir == "" {
			continue
		}
		key := t.Host() + "\x00" + t.Dir
		if j, ok := index[key]; ok {
			out[j].targets = append(out[j].targets, t)
			continue
		}
		index[key] = len(out)
		out = append(out, dirGroup{
			host:    t.Host(),
			dir:     t.Dir,
			center:  t.Offering.Center,
			local:   t.Offering.Local,
			targets: []*plan.Target{t},
		})
	}
	return out
}

// ignoredSuffixes are the sidecar files the tool writes into product
// directories. Matching them back as products would let a lockfile sidecar be
// mistaken for the product it describes.
var ignoredSuffixes = []string{".lock", "_lock.json"}

// matchGroup pairs every entry in a listing against every target's filename
// matcher.
func matchGroup(grp dirGroup, entries []transport.Entry) []Result {
	var out []Result
	for _, e := range entries {
		if e.IsDir || ignored(e.Name) {
			continue
		}
		for _, t := range grp.targets {
			got := t.File.FindStringSubmatch(e.Name)
			if got == nil {
				continue
			}
			// Start from the values the plan bound, then add the fields the
			// filename itself revealed.
			values := t.Values.Map()
			for i, name := range t.File.SubexpNames() {
				if name != "" && i < len(got) && got[i] != "" {
					values[name] = got[i]
				}
			}
			out = append(out, Result{
				Product:  t.Offering.Product.ID,
				Center:   grp.center,
				Host:     grp.host,
				Protocol: t.Protocol(),
				Dir:      grp.dir,
				Filename: e.Name,
				Size:     e.Size,
				Local:    grp.local,
				Values:   values,
				Checksum: t.Offering.Checksum,
				target:   t,
			})
			break // first (most constrained) matching target wins
		}
	}
	return out
}

func ignored(name string) bool {
	for _, s := range ignoredSuffixes {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return false
}

// dedupe collapses results that name the same file on the same host, keeping
// the first occurrence.
func dedupe(in []Result) []Result {
	seen := make(map[string]bool, len(in))
	out := in[:0]
	for _, r := range in {
		key := r.Host + "\x00" + r.Dir + "\x00" + r.Filename
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}

// SortStable orders results by center then filename, for stable display.
func SortStable(rs []Result) {
	sort.SliceStable(rs, func(i, j int) bool {
		if rs[i].Center != rs[j].Center {
			return rs[i].Center < rs[j].Center
		}
		return rs[i].Filename < rs[j].Filename
	})
}
