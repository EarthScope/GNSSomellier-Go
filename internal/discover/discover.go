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
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/plan"
	"github.com/EarthScope/GNSSomellier-Go/internal/transport"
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
	// Listed counts the unique directories successfully listed. It includes
	// listings by hedged copies that lost but answered before Search
	// cancelled them, so it can exceed the copies a result came from.
	Listed int
}

// Absent reports whether the search completed everywhere and genuinely found
// nothing, as opposed to failing to reach some sources.
func (r Report) Absent() bool { return len(r.Results) == 0 && len(r.Failures) == 0 }

// ErrHostDown is the error of a copy that was not contacted because its host
// failed recently (see HostHealth.Down). The message carries the remedy, since
// it reaches users verbatim in failure lists and mirror logs.
var ErrHostDown = errors.New(`skipped: host failed recently (retried after 6h; delete the health file or pass -health-file "" to retry now)`)

// DefaultHedgeDelay is how long a copy may go unanswered before the next copy
// in its set is started alongside it.
const DefaultHedgeDelay = 2 * time.Second

// Options tunes a Finder. The zero value is ready to use.
type Options struct {
	// HedgeDelay is how long to wait on a copy before also starting the next
	// one. Zero means DefaultHedgeDelay; a negative value never hedges, so
	// each copy is waited for until it answers.
	HedgeDelay time.Duration
	// Health, when set, names hosts to skip: a remote copy on a host it
	// reports down is not contacted and counts as a failure (ErrHostDown).
	// It receives the outcome of every listing made. Nil skips nothing and
	// records nothing.
	Health HostHealth
}

// HostHealth remembers which hosts have been unreachable. *health.Store
// satisfies it.
type HostHealth interface {
	// Down reports whether remote copies on addr are skipped: it was
	// unreachable in a recent run, or repeatedly earlier in this one.
	Down(addr string) bool
	// Observe records that a listing on addr reached the host or did not.
	Observe(addr string, reachable bool)
}

// Finder runs searches.
//
// Targets that look for the same file on different mirrors form a copy set
// (see buildCopySets). Each copy set is walked in its own goroutine, one copy
// at a time, and stops at the first copy with a match, so a product served by
// several mirrors costs one listing when the first mirror has it. A copy that
// is slow to answer is hedged (see walkCopySet). Every other limit is left to
// the transport: per-host slots bound what reaches each server, however many
// copy sets a query fans out to.
type Finder struct {
	lister  Lister
	planner *plan.Planner
	// hedge is Options.HedgeDelay resolved: never zero, negative for never.
	hedge  time.Duration
	health HostHealth // nil when Options.Health is
}

// New returns a Finder that lists through l.
func New(p *plan.Planner, l Lister, o Options) *Finder {
	hedge := o.HedgeDelay
	if hedge == 0 {
		hedge = DefaultHedgeDelay
	}
	return &Finder{lister: l, planner: p, hedge: hedge, health: o.Health}
}

// Query describes a search.
type Query struct {
	plan.Request
	// Prefer ranks results without excluding any. Applied in order, so the
	// first preference is the primary sort key.
	Prefer []Preference
}

// Search plans the query, walks every copy set, and returns ranked results.
func (f *Finder) Search(ctx context.Context, q Query) (Report, error) {
	targets, err := f.planner.Plan(q.Request)
	if err != nil {
		return Report{}, err
	}

	var down func(addr string) bool
	if f.health != nil {
		down = f.health.Down
	}
	sets := buildCopySets(targets, down)
	if len(sets) == 0 {
		return Report{}, nil
	}

	// Hedged copies that lose are cancelled once every set has its outcome,
	// then waited for, so no listing outlives Search. The memo runs every
	// listing under this ctx, never a per-copy one, so no copy set can cancel
	// a listing another set shares.
	caller := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var copies sync.WaitGroup

	ls := newListings(f.lister, f.health)
	// Each set writes only its own slot, so results come back in set order
	// whatever order the goroutines finish in, and dedupe below is stable.
	outcomes := make([]walkOutcome, len(sets))
	var wg sync.WaitGroup
	for i := range sets {
		wg.Go(func() { outcomes[i] = walkCopySet(ctx, sets[i], down, ls, f.hedge, &copies) })
	}
	wg.Wait()
	// Cancel before waiting: a loser still listing a slow mirror would
	// otherwise hold up the return until it answered.
	cancel()
	copies.Wait()
	// A cancelled or timed-out search is an error, not a report of partial
	// failures: the caller must not read "nothing found" out of "gave up".
	// Our own cancel above does not count.
	if err := caller.Err(); err != nil {
		return Report{}, err
	}

	var (
		results  []Result
		failures []Failure
		seen     = map[string]bool{}
	)
	for _, o := range outcomes {
		results = append(results, o.results...)
		// Copy sets that share a directory saw the same memoised failure; it
		// is one unreachable directory and is reported once. The key is the
		// memo's, the transport address, because centers may spell one
		// server's hostname differently.
		for _, fl := range o.failures {
			if seen[fl.key] {
				continue
			}
			seen[fl.key] = true
			failures = append(failures, fl.Failure)
		}
	}

	results = dedupe(results)
	Rank(results, q.Prefer)
	return Report{Results: results, Failures: failures, Listed: ls.listed()}, nil
}

// walkOutcome is what one copy set contributes to a report.
type walkOutcome struct {
	results  []Result
	failures []listFailure
}

// listFailure is a Failure with the listing memo key it came from.
type listFailure struct {
	key string
	Failure
}

// walkCopySet tries each copy in order and stops at the first with a match.
//
// Any miss moves on at once: "not found", a listing with nothing matching, and
// a failure alike. Mirrors can lag the origin on recent dates, so a miss on one
// copy never ends the search. Failures are kept only when no copy matched, so
// a set that found its file does not report the mirrors it skipped past, and
// Report.Absent still means "every source answered and none had it".
//
// A remote copy whose host down reports is skipped: it is never contacted,
// started or hedged into, and it is not observed by the health store, so
// skipping does not extend the host's down window. Each skip counts as a
// failure wrapping ErrHostDown, reported like any other only when no copy
// matched, so a set left with nothing but skipped copies is unreachable, not
// absent. Workspace copies are never skipped. down may be nil.
//
// A copy that has not answered within hedge is not cancelled: the next copy is
// started alongside it, and the first copy to answer with a match wins, even
// if a copy earlier in the order answers later. A negative hedge waits on each
// copy until it answers. Copies still running when the set ends keep running
// until Search cancels ctx and waits on copies; their outcomes go to a
// buffered channel nobody reads, so they never block.
func walkCopySet(ctx context.Context, s copySet, down func(addr string) bool, ls *listings, hedge time.Duration, copies *sync.WaitGroup) walkOutcome {
	var live []*plan.Target
	var skipped []listFailure
	for _, t := range s.targets {
		addr := targetAddr(t)
		if down != nil && !t.Offering.Local && down(addr) {
			skipped = append(skipped, listFailure{
				key: listingKey(addr, t.Dir),
				Failure: Failure{
					Center: t.Offering.Center, Host: t.Host(), Dir: t.Dir, Err: ErrHostDown,
				},
			})
			continue
		}
		live = append(live, t)
	}

	outcomes := make(chan copyOutcome, len(live))
	next, running := 0, 0
	startNext := func() {
		t := live[next]
		next++
		running++
		copies.Go(func() { outcomes <- tryCopy(ctx, t, ls) })
	}

	var failures []listFailure
	if len(live) > 0 {
		startNext()
	}
	for running > 0 {
		// The hedge timer runs from the most recent start, and only while
		// there is a copy left to start.
		var timer *time.Timer
		var hedged <-chan time.Time
		if hedge >= 0 && next < len(live) {
			timer = time.NewTimer(hedge)
			hedged = timer.C
		}
		var o copyOutcome
		select {
		case o = <-outcomes:
			running--
		case <-hedged:
			startNext()
			continue
		case <-ctx.Done():
		}
		if timer != nil {
			timer.Stop()
		}
		if ctx.Err() != nil {
			return walkOutcome{} // Search reports the cancellation; don't dial the rest
		}
		if len(o.found) > 0 {
			return walkOutcome{results: o.found}
		}
		if o.failure != nil {
			failures = append(failures, *o.failure)
		}
		if next < len(live) {
			startNext()
		}
	}
	return walkOutcome{failures: append(failures, skipped...)}
}

// copyOutcome is what listing one copy found: matches, a failure, or neither.
type copyOutcome struct {
	found   []Result
	failure *listFailure
}

// tryCopy lists one copy and matches its filename against the listing.
func tryCopy(ctx context.Context, t *plan.Target, ls *listings) copyOutcome {
	addr := targetAddr(t)
	entries, err := ls.list(ctx, addr, t.Dir)
	if err != nil {
		// An absent directory is a normal negative result for a date a
		// center has not published; anything else is a real failure.
		if errors.Is(err, transport.ErrNotFound) {
			return copyOutcome{}
		}
		return copyOutcome{failure: &listFailure{
			key: listingKey(addr, t.Dir),
			Failure: Failure{
				Center: t.Offering.Center, Host: t.Host(), Dir: t.Dir, Err: err,
			},
		}}
	}
	return copyOutcome{found: matchTarget(t, entries)}
}

// listings memoises directory listings for one Search, so a host+dir shared by
// several copy sets is listed at most once, whether it succeeds or fails.
//
// The first caller's ctx is used for the listing. Every caller belongs to the
// same Search and so shares its cancellation.
type listings struct {
	lister Lister
	health HostHealth // nil records nothing

	mu   sync.Mutex
	memo map[string]func() ([]transport.Entry, error)
	ok   int // listings that succeeded
}

func newListings(l Lister, h HostHealth) *listings {
	return &listings{lister: l, health: h, memo: map[string]func() ([]transport.Entry, error){}}
}

func (ls *listings) list(ctx context.Context, addr, dir string) ([]transport.Entry, error) {
	key := listingKey(addr, dir)
	ls.mu.Lock()
	fn, found := ls.memo[key]
	if !found {
		fn = sync.OnceValues(func() ([]transport.Entry, error) {
			entries, err := ls.lister.List(ctx, addr, dir)
			ls.observe(ctx, addr, err)
			if err == nil {
				ls.mu.Lock()
				ls.ok++
				ls.mu.Unlock()
			}
			return entries, err
		})
		ls.memo[key] = fn
	}
	ls.mu.Unlock()
	return fn()
}

// observe records one listing outcome with the host health store. It runs in
// the memo's once-body, so each host+dir is observed once per Search. An
// absent directory means the host answered. An open circuit says nothing new
// about the host, and a cancelled ctx (the caller's, or Search cancelling a
// hedged loser) says nothing about it either.
func (ls *listings) observe(ctx context.Context, addr string, err error) {
	if ls.health == nil {
		return
	}
	switch {
	case err == nil || errors.Is(err, transport.ErrNotFound):
		ls.health.Observe(addr, true)
	case errors.Is(err, transport.ErrCircuitOpen) || ctx.Err() != nil:
	default:
		ls.health.Observe(addr, false)
	}
}

// listingKey identifies one directory on one transport address.
func listingKey(addr, dir string) string { return addr + "\x00" + dir }

// listed counts the unique directories successfully listed.
func (ls *listings) listed() int {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls.ok
}

// ignoredSuffixes are the sidecar files the tool writes into product
// directories. Matching them back as products would let a lockfile sidecar be
// mistaken for the product it describes.
var ignoredSuffixes = []string{".lock", "_lock.json"}

// matchTarget pairs every entry in a listing against the target's filename
// matcher.
func matchTarget(t *plan.Target, entries []transport.Entry) []Result {
	var out []Result
	for _, e := range entries {
		if e.IsDir || ignored(e.Name) {
			continue
		}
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
			Center:   t.Offering.Center,
			Host:     t.Host(),
			Protocol: t.Protocol(),
			Dir:      t.Dir,
			Filename: e.Name,
			Size:     e.Size,
			Local:    t.Offering.Local,
			Values:   values,
			Checksum: t.Offering.Checksum,
			target:   t,
		})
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
// the first occurrence. When two copy sets match the same entry, the earlier
// copy set therefore wins.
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
