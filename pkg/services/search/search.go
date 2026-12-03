// Package search takes the targets a query planned and finds them on the
// servers: it lists the planned directories, matches filenames, and returns
// ranked results.
//
// Targets that look for the same file on different servers form a copy set.
// Each set is walked in its own goroutine, one copy at a time, and stops at
// the first copy with a match, so a product served by several mirrors costs
// one listing when the first mirror has it. A copy that is slow to answer is
// hedged: the next is started alongside it.
//
// Listing failures are collected and returned beside the results, so a caller
// can tell "this server is unreachable" from "this server has nothing for
// that day".
//
// The search owns the order servers are asked in and when to stop waiting.
// Connection limits, retries, listing reuse and server health belong behind
// the Lister it is given: network.Manager in use, or a scripted fake that
// checks hedging and abandonment without a network.
//
// Example. Look for planned targets, preferring final solutions:
//
//	finder := search.New(net, search.Options{}) // net is a *network.Manager
//	prefs := []search.Preference{{Field: "TTT", Order: []string{"FIN", "RAP"}}}
//	report, err := finder.Find(ctx, targets, prefs, false) // false: wait for every server
//	if err != nil {
//		return err // ctx ended
//	}
//	for _, r := range report.Results {
//		fmt.Println(r.Source, r.Filename, r.URI())
//	}
//	if report.Absent() {
//		// every server answered and none has it
//	}
package search

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/network"
	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/provenance"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
)

// Result is one file found.
type Result struct {
	// Target is the search target the file matched.
	Target query.SearchTarget

	// Product is the name of the product the file is, such as "ORBIT".
	Product string
	// Source is where the file was found: a center's ID, or
	// query.LocalSource.
	Source string
	// Server is the server, or local directory, the file is on.
	Server catalog.Server
	// Dir is the directory the file is in, relative to the server.
	Dir string
	// Filename is the file's name as the server lists it.
	Filename string
	// Size is the size in bytes, or -1 when the server does not report one.
	Size int64

	// Values holds the field values for this file: those the plan bound, and
	// those recovered from the filename.
	Values map[string]string
	// Checksum is the digest the center declares for the file, when it pins
	// one.
	Checksum string
}

// Local reports whether the file is in a local directory, not on a server.
func (r Result) Local() bool { return r.Server.Protocol == catalog.File }

// URI is the absolute location of the file, without credentials.
func (r Result) URI() string { return r.Server.URL() + "/" + r.Path() }

// Path is the file's path on its server, to pass to network.Manager.Fetch.
func (r Result) Path() string {
	return strings.Trim(r.Dir, "/") + "/" + r.Filename
}

// LocalPath is where a file found in a local directory is on disk, or ""
// for a file on a server.
func (r Result) LocalPath() string {
	if !r.Local() {
		return ""
	}
	return filepath.Join(r.Server.Base, filepath.FromSlash(r.Path()))
}

// AnalysisCenter returns the AAA field, or "" when the product has none.
func (r Result) AnalysisCenter() string { return r.Values["AAA"] }

// Timeliness returns the TTT field ("FIN", "RAP", "ULT"), or "".
func (r Result) Timeliness() string { return r.Values["TTT"] }

// Failure records a directory that could not be listed.
type Failure struct {
	// Source is the center's ID, or query.LocalSource.
	Source string
	// Server is the server that could not be listed.
	Server catalog.Server
	// Dir is the directory on it.
	Dir string
	// Err is why.
	Err error
}

// Error says which directory could not be listed and why, naming the center
// when there is one: "CDDIS (ftps://host/dir): timed out".
func (f Failure) Error() string {
	loc := f.Server.URL()
	if f.Dir != "" {
		loc += "/" + strings.TrimLeft(f.Dir, "/")
	}
	if f.Source != "" {
		return fmt.Sprintf("%s (%s): %v", f.Source, loc, f.Err)
	}
	return fmt.Sprintf("%s: %v", loc, f.Err)
}

// Unwrap returns the underlying error, so errors.Is finds causes such as
// network.ErrServerDown in a Failure.
func (f Failure) Unwrap() error { return f.Err }

// Report is the outcome of a search.
type Report struct {
	// Results are the files found, ranked.
	Results []Result
	// Failures lists directories that could not be listed. A non-empty
	// Failures with empty Results means "could not tell", not "nothing
	// there".
	Failures []Failure
	// Listed counts the unique directories successfully listed.
	Listed int
}

// Absent reports whether the search completed everywhere and found nothing,
// as opposed to failing to reach some servers.
func (r Report) Absent() bool { return len(r.Results) == 0 && len(r.Failures) == 0 }

// ErrAbandoned is the error of a copy that was not waited for: a result had
// already been found, and this copy's server had not yet answered.
var ErrAbandoned = errors.New("not waited for: another server had already returned results, and this one had not answered")

// DefaultHedgeDelay is how long a copy may go unanswered before the next copy
// in its set is started alongside it.
const DefaultHedgeDelay = 2 * time.Second

// Options tunes a Finder. The zero value is ready to use.
type Options struct {
	// HedgeDelay is how long to wait on a copy before also starting the next
	// one. Zero means DefaultHedgeDelay; a negative value never hedges, so
	// each copy is waited for until it answers.
	HedgeDelay time.Duration
}

// Lister is what a Finder needs from the network. network.Manager is one; a
// fake that answers from a script is the other.
type Lister interface {
	// List returns the entries of dir on srv whose names start with prefix
	// (an empty prefix lists everything). A directory that does not exist is
	// an error wrapping network.ErrNotFound.
	List(ctx context.Context, srv catalog.Server, dir, prefix string) ([]network.Entry, error)
	// Stat returns one file's entry, for a server that cannot list its
	// directories (catalog.Server.Unlisted). A file that does not exist is an
	// error wrapping network.ErrNotFound.
	Stat(ctx context.Context, srv catalog.Server, file string) (network.Entry, error)
	// Down reports whether srv is not worth asking: a copy on it is skipped,
	// with a failure wrapping network.ErrServerDown.
	Down(srv catalog.Server) bool
	// AnsweredSince reports whether srv has answered since t. A greedy Find
	// stops waiting on servers that have never answered (zero t) once it has
	// a result.
	AnsweredSince(srv catalog.Server, t time.Time) bool
}

// Finder runs searches. It is safe for concurrent use.
type Finder struct {
	net   Lister
	hedge time.Duration
}

// New returns a Finder that lists through net.
func New(net Lister, o Options) *Finder {
	hedge := o.HedgeDelay
	if hedge == 0 {
		hedge = DefaultHedgeDelay
	}
	return &Finder{net: net, hedge: hedge}
}

// Find looks for every target and returns what it found, ranked by prefs.
//
// With greedy false it waits for every server, so the report is everything
// the targets can find: the right choice for "what is available?". Each copy
// set still stops at the first of its copies that has the file.
//
// With greedy true it wants an answer, not every answer: once any result has
// been found on a server it stops waiting on servers that have never
// answered, and starts no copy on such a server. Those copies fail with
// ErrAbandoned. Listings on servers that have answered, in this Find or an
// earlier one, are waited for as usual. A fast server can therefore hide
// what slower ones hold.
//
// A cancelled or timed-out ctx is an error, not a report of partial failures:
// the caller must not read "nothing found" out of "gave up".
func (f *Finder) Find(ctx context.Context, targets []query.SearchTarget, prefs []Preference, greedy bool) (Report, error) {
	sets := buildCopySets(targets, f.net.Down)
	if len(sets) == 0 {
		return Report{}, nil
	}

	// Hedged copies that lose are cancelled once every set has its outcome,
	// then waited for, so no listing outlives Find.
	caller := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var copies sync.WaitGroup

	ls := &listings{
		net:    f.net,
		greedy: greedy,
		// A server counts as answering if it has answered at any time, not
		// only during this Find: a directory listed earlier is served from
		// the Manager's kept listings without contacting the server again, and
		// a server that stops answering is marked down by the Manager.
		answered:   func(srv catalog.Server) bool { return f.net.AnsweredSince(srv, time.Time{}) },
		listedDirs: map[string]bool{},
		running:    map[*runningListing]struct{}{},
	}
	// Each set writes only its own slot, so results come back in set order
	// whatever order the goroutines finish in, and dedupe below is stable.
	outcomes := make([]walkOutcome, len(sets))
	var wg sync.WaitGroup
	for i := range sets {
		wg.Go(func() { outcomes[i] = f.walkCopySet(ctx, sets[i], ls, &copies) })
	}
	wg.Wait()
	// Cancel before waiting: a loser still listing a slow mirror would
	// otherwise hold up the return until it answered.
	cancel()
	copies.Wait()
	if err := caller.Err(); err != nil {
		return Report{}, context.Cause(caller)
	}

	var (
		results  []Result
		failures []Failure
		seen     = map[string]bool{}
	)
	for _, o := range outcomes {
		results = append(results, o.results...)
		// Copy sets that share a directory saw the same failure; it is one
		// unreachable directory and is reported once.
		for _, fl := range o.failures {
			key := listingKey(fl.Server, fl.Dir)
			if seen[key] {
				continue
			}
			seen[key] = true
			failures = append(failures, fl)
		}
	}

	results = dedupe(results)
	Rank(results, prefs)
	return Report{Results: results, Failures: failures, Listed: ls.listed()}, nil
}

// copySet holds the targets that look for one file, in the order to try them.
type copySet struct {
	targets []*query.SearchTarget
}

// buildCopySets groups targets by SearchTarget.Key and orders each set:
// servers that are not down first, then by protocol rank (a local directory
// before any server), then by source and server address so the order is total. Down copies stay in the set,
// last; walkCopySet skips them and reports each as network.ErrServerDown.
//
// Sets keep the order in which their first target appears in targets.
func buildCopySets(targets []query.SearchTarget, down func(catalog.Server) bool) []copySet {
	index := map[string]int{}
	var sets []copySet
	for i := range targets {
		t := &targets[i]
		if t.Dir == "" {
			continue
		}
		key := t.Key()
		j, ok := index[key]
		if !ok {
			j = len(sets)
			index[key] = j
			sets = append(sets, copySet{})
		}
		sets[j].targets = append(sets[j].targets, t)
	}

	for _, s := range sets {
		sort.SliceStable(s.targets, func(i, j int) bool {
			a, b := s.targets[i], s.targets[j]
			if x, y := down(a.Server), down(b.Server); x != y {
				return !x
			}
			if x, y := protocolRank(a.Server.Protocol), protocolRank(b.Server.Protocol); x != y {
				return x < y
			}
			if a.Source != b.Source {
				return a.Source < b.Source
			}
			return a.Server.URL() < b.Server.URL()
		})
	}
	return sets
}

// walkOutcome is what one copy set contributes to a report.
type walkOutcome struct {
	results  []Result
	failures []Failure
}

// walkCopySet tries each copy in order and stops at the first with a match.
//
// Any miss moves on at once: "not found", a listing with nothing matching, and
// a failure alike. Mirrors can lag the origin on recent dates, so a miss on one
// copy never ends the search. Failures are kept only when no copy matched, so
// a set that found its file does not report the mirrors it skipped past, and
// Report.Absent still means "every server answered and none had it".
//
// A copy on a server that is down is skipped: it is never contacted, started
// or hedged into. Each skip counts as a failure wrapping network.ErrServerDown,
// reported like any other only when no copy matched, so a set left with nothing
// but skipped copies is unreachable, not absent.
//
// A copy that has not answered within the hedge delay is not cancelled: the
// next copy is started alongside it, and the first copy to answer with a match
// wins, even if a copy earlier in the order answers later. Copies still running
// when the set ends keep running until Find cancels ctx and waits on copies;
// their outcomes go to a buffered channel nobody reads, so they never block.
func (f *Finder) walkCopySet(ctx context.Context, s copySet, ls *listings, copies *sync.WaitGroup) walkOutcome {
	var live []*query.SearchTarget
	var skipped []Failure
	for _, t := range s.targets {
		if f.net.Down(t.Server) {
			skipped = append(skipped, failure(t, network.ErrServerDown))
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

	var failures []Failure
	if len(live) > 0 {
		startNext()
	}
	for running > 0 {
		// The hedge timer runs from the most recent start, and only while
		// there is a copy left to start.
		var timer *time.Timer
		var hedged <-chan time.Time
		if f.hedge >= 0 && next < len(live) {
			timer = time.NewTimer(f.hedge)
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
			return walkOutcome{} // Find reports the cancellation; don't start the rest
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

func failure(t *query.SearchTarget, err error) Failure {
	return Failure{Source: t.Source, Server: t.Server, Dir: t.Dir, Err: err}
}

// copyOutcome is what listing one copy found: matches, a failure, or neither.
type copyOutcome struct {
	found   []Result
	failure *Failure
}

// ErrUnlistable is the failure of a copy on a server that cannot list its
// directories, for a file whose name the query leaves open: there is no exact
// name to ask the server for. Binding the open fields (see
// query.SearchTarget.Name) lets the copy be looked for.
var ErrUnlistable = errors.New("server cannot list directories, and the filename is not fully determined")

// tryCopy lists one copy's directory and matches its pattern against it. On a
// server that cannot list, it asks for the file by name instead.
func tryCopy(ctx context.Context, t *query.SearchTarget, ls *listings) copyOutcome {
	var entries []network.Entry
	var err error
	if t.Server.Unlisted {
		if t.Name == "" {
			fl := failure(t, ErrUnlistable)
			return copyOutcome{failure: &fl}
		}
		entries, err = ls.probe(ctx, t)
	} else {
		entries, err = ls.list(ctx, t)
	}
	if err != nil {
		// An absent directory is a normal negative result for a date a
		// center has not published; anything else is a real failure.
		if errors.Is(err, network.ErrNotFound) {
			return copyOutcome{}
		}
		fl := failure(t, err)
		return copyOutcome{failure: &fl}
	}
	found := match(t, entries)
	// Only a file found on a server makes the search greedy. A file found in
	// a local directory says nothing about which servers are worth waiting
	// for, and abandoning them would leave the files that are not yet local
	// unlooked for.
	if len(found) > 0 && t.Server.Protocol != catalog.File {
		ls.resultFound()
	}
	return copyOutcome{found: found}
}

// listings runs the directory listings of one Find and tracks them.
//
// A directory shared by several copy sets is asked for once by each. The
// network manager shares identical requests and keeps their answers, so only
// one reaches the server.
type listings struct {
	net Lister
	// greedy is whether finding a result stops the wait on servers that have
	// never answered.
	greedy bool
	// answered reports whether a server has ever answered.
	answered func(catalog.Server) bool

	mu sync.Mutex
	// listedDirs holds the directories listed successfully.
	listedDirs map[string]bool
	// running holds the listings in flight, so that once something is found
	// those on servers that have not answered can be abandoned.
	running map[*runningListing]struct{}
	// found is set once any copy has matched.
	found bool
}

// runningListing is one listing in flight.
type runningListing struct {
	srv    catalog.Server
	cancel context.CancelCauseFunc
}

// resultFound records that some copy matched. The first call abandons every
// listing in flight on a server that has never answered; from then on list
// refuses to start one on such a server.
func (ls *listings) resultFound() {
	if !ls.greedy {
		return
	}
	ls.mu.Lock()
	if ls.found {
		ls.mu.Unlock()
		return
	}
	ls.found = true
	var drop []*runningListing
	for r := range ls.running {
		if !ls.answered(r.srv) {
			drop = append(drop, r)
		}
	}
	ls.mu.Unlock()
	for _, r := range drop {
		r.cancel(ErrAbandoned)
	}
}

func (ls *listings) list(ctx context.Context, t *query.SearchTarget) ([]network.Entry, error) {
	var entries []network.Entry
	err := ls.run(ctx, t, func(ctx context.Context) error {
		var err error
		entries, err = ls.net.List(ctx, t.Server, t.Dir, t.Prefix)
		return err
	})
	if err == nil {
		ls.mu.Lock()
		ls.listedDirs[listingKey(t.Server, t.Dir)] = true
		ls.mu.Unlock()
	}
	return entries, err
}

// probe asks a server that cannot list for the file t names, as the template
// gives it and then with each compression suffix, and returns the first that
// exists as a one-entry listing. A file under none of those names is
// ErrNotFound, the same negative result an empty listing would give.
func (ls *listings) probe(ctx context.Context, t *query.SearchTarget) ([]network.Entry, error) {
	var entries []network.Entry
	err := ls.run(ctx, t, func(ctx context.Context) error {
		dir := strings.Trim(t.Dir, "/")
		for _, suffix := range append([]string{""}, template.CompressionSuffixes...) {
			name := t.Name + suffix
			e, err := ls.net.Stat(ctx, t.Server, dir+"/"+name)
			switch {
			case err == nil:
				e.Name = name
				entries = []network.Entry{e}
				return nil
			case !errors.Is(err, network.ErrNotFound):
				return err
			}
		}
		return fmt.Errorf("%s/%s: %w", dir, t.Name, network.ErrNotFound)
	})
	return entries, err
}

// run runs one request to t's server, so that it can be abandoned: refused
// outright once something is found if the server has never answered, and
// cancelled if something is found while it runs.
func (ls *listings) run(ctx context.Context, t *query.SearchTarget, op func(context.Context) error) error {
	ls.mu.Lock()
	if ls.found && !ls.answered(t.Server) {
		// Something is already found: don't start waiting on a server that
		// has not answered.
		ls.mu.Unlock()
		return ErrAbandoned
	}
	// Each request gets its own ctx, so it can be abandoned alone. It still
	// ends with the Find's ctx.
	lctx, cancel := context.WithCancelCause(ctx)
	r := &runningListing{srv: t.Server, cancel: cancel}
	ls.running[r] = struct{}{}
	ls.mu.Unlock()

	err := op(lctx)
	if errors.Is(context.Cause(lctx), ErrAbandoned) {
		err = ErrAbandoned
	}
	cancel(nil)

	ls.mu.Lock()
	delete(ls.running, r)
	ls.mu.Unlock()
	return err
}

// listed counts the unique directories successfully listed.
func (ls *listings) listed() int {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return len(ls.listedDirs)
}

// listingKey identifies one directory on one server.
func listingKey(srv catalog.Server, dir string) string { return srv.URL() + "\x00" + dir }

// match pairs every entry in a listing against the target's filename pattern.
func match(t *query.SearchTarget, entries []network.Entry) []Result {
	var out []Result
	for _, e := range entries {
		// A provenance record beside a product is not a product.
		if e.IsDir || provenance.IsSidecar(e.Name) {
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
			Target:   *t,
			Product:  t.Offering.Product.ID(),
			Source:   t.Source,
			Server:   t.Server,
			Dir:      t.Dir,
			Filename: e.Name,
			Size:     e.Size,
			Values:   values,
			Checksum: t.Offering.Checksum(),
		})
	}
	return out
}

// dedupe collapses results that name the same file on the same server, keeping
// the first occurrence. When two copy sets match the same entry, the earlier
// copy set therefore wins.
func dedupe(in []Result) []Result {
	seen := make(map[string]bool, len(in))
	out := in[:0]
	for _, r := range in {
		key := listingKey(r.Server, r.Dir) + "\x00" + r.Filename
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}
