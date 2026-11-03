package resolve

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/discover"
	"github.com/EarthScope/GNSSomellier-Go/internal/fetch"
	"github.com/EarthScope/GNSSomellier-Go/internal/lease"
	"github.com/EarthScope/GNSSomellier-Go/internal/manifest"
	"github.com/EarthScope/GNSSomellier-Go/internal/spec"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// 2025-01-12 is the Sunday that starts GPS week 2349.
var week2349 = time.Date(2025, time.January, 12, 0, 0, 0, 0, time.UTC)

// ---------------------------------------------------------------------------
// Fakes
// ---------------------------------------------------------------------------

// query is what the fake search recorded about one call.
type query struct {
	product, aaa string
	local        bool
}

// fakeSearch answers searches from a rule. Its results name files after the
// center, product and date so fetches are traceable.
type fakeSearch struct {
	// serve reports which analysis centers have product on date. A center
	// listed in down fails instead.
	serve func(product string, date time.Time) []string
	down  map[string]bool
	// workspace, when set, is a directory whose files count as already stored.
	workspace string

	mu    sync.Mutex
	calls []query
}

func (f *fakeSearch) Search(ctx context.Context, q discover.Query) (discover.Report, error) {
	if ctx.Err() != nil {
		return discover.Report{}, context.Cause(ctx)
	}
	aaa := ""
	if v := q.Where["AAA"]; len(v) == 1 {
		aaa = v[0]
	}
	f.mu.Lock()
	f.calls = append(f.calls, query{q.Product, aaa, q.SkipRemote})
	f.mu.Unlock()

	if q.SkipRemote {
		if f.workspace == "" {
			return discover.Report{}, nil
		}
		name := fileName("ANY", q.Product, q.Date)
		fi, err := os.Stat(filepath.Join(f.workspace, name))
		if err != nil {
			return discover.Report{}, nil
		}
		return discover.Report{Results: []discover.Result{{
			Product: q.Product, Host: f.workspace, Filename: name, Local: true, Size: fi.Size(),
		}}}, nil
	}

	var rep discover.Report
	for _, center := range f.serve(q.Product, q.Date) {
		if aaa != "" && center != aaa {
			continue
		}
		if f.down[center] {
			rep.Failures = append(rep.Failures, discover.Failure{Center: center, Err: errors.New("unreachable")})
			continue
		}
		rep.Results = append(rep.Results, discover.Result{
			Product: q.Product, Center: center, Host: "ftp://" + center, Dir: "d",
			Filename: fileName(center, q.Product, q.Date), Values: map[string]string{"AAA": center},
		})
	}
	return rep, nil
}

func (f *fakeSearch) remoteCalls() []query {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []query
	for _, c := range f.calls {
		if !c.local {
			out = append(out, c)
		}
	}
	return out
}

func fileName(center, product string, d time.Time) string {
	return fmt.Sprintf("%s_%s_%s", center, product, d.Format("2006-002"))
}

// fakeFetch writes the result into dir and counts fetches per file. If gate is
// set, each fetch first waits for it to close or its context to end.
type fakeFetch struct {
	dir  string
	gate chan struct{}
	// delay makes each fetch take this long (on the synctest clock), so that
	// concurrent runners genuinely overlap.
	delay time.Duration

	started chan struct{} // receives once per fetch start, if non-nil
	mu      sync.Mutex
	count   map[string]int
}

func (f *fakeFetch) One(ctx context.Context, r discover.Result, _ string) fetch.Outcome {
	if f.started != nil {
		f.started <- struct{}{}
	}
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return fetch.Outcome{Result: r, Status: fetch.Failed, Err: context.Cause(ctx)}
		}
	}
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	p := filepath.Join(f.dir, r.Filename)
	if err := os.WriteFile(p, []byte(r.Filename), 0o644); err != nil {
		return fetch.Outcome{Result: r, Status: fetch.Failed, Err: err}
	}
	f.mu.Lock()
	if f.count == nil {
		f.count = map[string]int{}
	}
	f.count[r.Filename]++
	f.mu.Unlock()
	return fetch.Outcome{Result: r, Status: fetch.Downloaded, Path: p, Bytes: int64(len(r.Filename))}
}

func (f *fakeFetch) fetches() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]int, len(f.count))
	for k, v := range f.count {
		out[k] = v
	}
	return out
}

// testSet prefers AAA in the given order and needs the given products.
func testSet(order []string, products ...string) *Set {
	s := &spec.DependencySpec{Name: "test"}
	if len(order) > 0 {
		s.Preferences = []spec.Preference{{Parameter: "AAA", Sorting: order}}
	}
	for _, p := range products {
		s.Deps = append(s.Deps, spec.Dependency{Product: spec.Str(p)})
	}
	return &Set{Name: "test", Spec: s, Digest: "sha256:test"}
}

type harness struct {
	search *fakeSearch
	fetch  *fakeFetch
	leases lease.Store
	mans   *manifest.Dir
	root   string
}

func newHarness(t *testing.T, serve func(string, time.Time) []string) *harness {
	t.Helper()
	root := t.TempDir()
	sink := filepath.Join(root, "sink")
	if err := os.MkdirAll(sink, 0o755); err != nil {
		t.Fatal(err)
	}
	ls, err := lease.NewDir(filepath.Join(root, "leases"))
	if err != nil {
		t.Fatal(err)
	}
	return &harness{
		search: &fakeSearch{serve: serve},
		fetch:  &fakeFetch{dir: sink},
		leases: ls,
		mans:   manifest.NewDir(root),
		root:   root,
	}
}

func (h *harness) resolver(t *testing.T, set *Set, mod ...func(*Config)) *Resolver {
	t.Helper()
	cfg := Config{
		Set: set, Sink: "local", Search: h.search, Fetch: h.fetch,
		Leases: h.leases, Manifests: h.mans, Owner: "test-task",
		startBlock: func(int) int { return 0 },
	}
	for _, m := range mod {
		m(&cfg)
	}
	r, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func run(r *Resolver, start, end time.Time) Report {
	ctx := context.Background()
	return r.Run(ctx, ctx, start, end)
}

func everyCenter(centers ...string) func(string, time.Time) []string {
	return func(string, time.Time) []string { return centers }
}

// ---------------------------------------------------------------------------
// The cascade
// ---------------------------------------------------------------------------

func TestCascadeStopsAtFirstPreferredSource(t *testing.T) {
	h := newHarness(t, everyCenter("COD", "WUM", "GFZ"))
	r := h.resolver(t, testSet([]string{"COD", "WUM", "GFZ"}, "ORBIT"))

	rep := run(r, week2349, week2349)
	if s := rep.Dates[0].Status; s != Complete {
		t.Fatalf("status = %s (%v)", s, rep.Dates[0].Err)
	}
	calls := h.search.remoteCalls()
	if len(calls) != 1 || calls[0].aaa != "COD" {
		t.Errorf("remote searches = %+v, want one, restricted to COD", calls)
	}
	if got := rep.Dates[0].Items[0].Values["AAA"]; got != "COD" {
		t.Errorf("chose %s, want the first preference COD", got)
	}
}

func TestCascadeFallsThroughInOrder(t *testing.T) {
	h := newHarness(t, everyCenter("GFZ", "WUM"))
	r := h.resolver(t, testSet([]string{"COD", "WUM", "GFZ"}, "ORBIT"))

	rep := run(r, week2349, week2349)
	calls := h.search.remoteCalls()
	if len(calls) != 2 || calls[0].aaa != "COD" || calls[1].aaa != "WUM" {
		t.Errorf("remote searches = %+v, want COD then WUM", calls)
	}
	if got := rep.Dates[0].Items[0].Values["AAA"]; got != "WUM" {
		t.Errorf("chose %s, want WUM", got)
	}
}

// Preferences rank; they do not exclude. A product from outside the preference
// list is still found, by the final unrestricted search.
func TestCascadeEndsWithUnrestrictedSearch(t *testing.T) {
	h := newHarness(t, everyCenter("ESA"))
	r := h.resolver(t, testSet([]string{"COD", "WUM"}, "ORBIT"))
	rep := run(r, week2349, week2349)
	if rep.Dates[0].Status != Complete {
		t.Fatalf("status = %s", rep.Dates[0].Status)
	}
	if n := len(h.search.remoteCalls()); n != 3 {
		t.Errorf("remote searches = %d, want COD, WUM, then unrestricted", n)
	}
}

// Walking AAA for a product without an AAA field would repeat one search per
// preference value.
func TestCascadeSkippedWhenProductLacksTheField(t *testing.T) {
	h := newHarness(t, everyCenter("COD"))
	r := h.resolver(t, testSet([]string{"COD", "WUM", "GFZ"}, "LEAP_SEC"), func(c *Config) {
		c.References = func(product, field string) bool { return product != "LEAP_SEC" }
	})
	run(r, week2349, week2349)
	if calls := h.search.remoteCalls(); len(calls) != 1 || calls[0].aaa != "" {
		t.Errorf("remote searches = %+v, want one unrestricted", calls)
	}
}

func TestWorkspaceFirstAvoidsRemote(t *testing.T) {
	h := newHarness(t, everyCenter("COD"))
	h.search.workspace = h.fetch.dir
	if err := os.WriteFile(filepath.Join(h.fetch.dir, fileName("ANY", "ORBIT", week2349)), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := h.resolver(t, testSet([]string{"COD"}, "ORBIT"))
	rep := run(r, week2349, week2349)
	if rep.Dates[0].Status != Complete || rep.Dates[0].Items[0].Status != ItemLocal {
		t.Fatalf("got %s / %s", rep.Dates[0].Status, rep.Dates[0].Items[0].Status)
	}
	if n := len(h.search.remoteCalls()); n != 0 {
		t.Errorf("%d remote searches for a product already stored", n)
	}
	if n := len(h.fetch.fetches()); n != 0 {
		t.Errorf("%d fetches for a product already stored", n)
	}
}

func TestUnreachableIsDistinctFromMissing(t *testing.T) {
	h := newHarness(t, everyCenter("COD"))
	h.search.down = map[string]bool{"COD": true}
	r := h.resolver(t, testSet([]string{"COD", "WUM"}, "ORBIT"))
	if s := run(r, week2349, week2349).Dates[0].Status; s != Unreachable {
		t.Errorf("center down: status = %s, want unreachable", s)
	}

	h2 := newHarness(t, everyCenter())
	r2 := h2.resolver(t, testSet([]string{"COD"}, "ORBIT"))
	if s := run(r2, week2349, week2349).Dates[0].Status; s != Missing {
		t.Errorf("nothing published: status = %s, want missing", s)
	}
}

func TestOptionalProductDoesNotBlockCompletion(t *testing.T) {
	h := newHarness(t, func(p string, _ time.Time) []string {
		if p == "ORBIT" {
			return []string{"COD"}
		}
		return nil
	})
	set := testSet([]string{"COD"}, "ORBIT", "IONEX")
	no := false
	set.Spec.Deps[1].Required = &no
	r := h.resolver(t, set)
	if s := run(r, week2349, week2349).Dates[0].Status; s != Complete {
		t.Errorf("status = %s, want complete despite missing optional IONEX", s)
	}
}

// ---------------------------------------------------------------------------
// Manifests
// ---------------------------------------------------------------------------

func TestSecondRunIsANoOp(t *testing.T) {
	h := newHarness(t, everyCenter("COD"))
	set := testSet([]string{"COD"}, "ORBIT", "CLOCK")
	run(h.resolver(t, set), week2349, week2349.AddDate(0, 0, 2))

	h.search.calls = nil
	rep := run(h.resolver(t, set), week2349, week2349.AddDate(0, 0, 2))
	if n := rep.Count(AlreadyComplete); n != 3 {
		t.Errorf("already-complete dates = %d, want 3", n)
	}
	if n := len(h.search.calls); n != 0 {
		t.Errorf("re-run made %d searches, want 0", n)
	}
}

func TestEditedSetReResolves(t *testing.T) {
	h := newHarness(t, everyCenter("COD"))
	set := testSet([]string{"COD"}, "ORBIT")
	run(h.resolver(t, set), week2349, week2349)

	edited := testSet([]string{"COD"}, "ORBIT")
	edited.Digest = "sha256:edited"
	if s := run(h.resolver(t, edited), week2349, week2349).Dates[0].Status; s != Complete {
		t.Errorf("status = %s, want re-resolved", s)
	}
}

func TestDeletedFileInvalidatesManifest(t *testing.T) {
	h := newHarness(t, everyCenter("COD"))
	set := testSet([]string{"COD"}, "ORBIT")
	first := run(h.resolver(t, set), week2349, week2349)
	os.Remove(first.Dates[0].Items[0].Path)
	if s := run(h.resolver(t, set), week2349, week2349).Dates[0].Status; s != Complete {
		t.Errorf("status = %s, want re-resolved after the file vanished", s)
	}
}

// ---------------------------------------------------------------------------
// Blocks and leases
// ---------------------------------------------------------------------------

func TestBlocksAlignToGPSWeek(t *testing.T) {
	dates := days(week2349.AddDate(0, 0, -1), week2349.AddDate(0, 0, 7))
	blocks := blocksOf(dates, 7)
	if len(blocks) != 3 {
		t.Fatalf("got %d blocks, want 3 (Saturday of 2348, all of 2349, Sunday of 2350)", len(blocks))
	}
	for i, want := range []int{2348, 2349, 2350} {
		if blocks[i].id != want {
			t.Errorf("block %d id = %d, want GPS week %d", i, blocks[i].id, want)
		}
	}
	if n := len(blocks[1].dates); n != 7 {
		t.Errorf("week 2349 has %d dates, want 7", n)
	}
}

func TestHeldBlockIsLeftAlone(t *testing.T) {
	h := newHarness(t, everyCenter("COD"))
	set := testSet([]string{"COD"}, "ORBIT")
	r := h.resolver(t, set)
	if _, err := h.leases.Acquire(t.Context(), r.leaseKey(block{id: 2349}), "other-task", time.Hour); err != nil {
		t.Fatal(err)
	}
	rep := run(r, week2349, week2349.AddDate(0, 0, 6))
	if n := rep.Count(Held); n != 7 {
		t.Errorf("held dates = %d, want 7", n)
	}
	if rep.BlocksHeld != 1 || len(h.search.calls) != 0 {
		t.Errorf("blocks held = %d, searches = %d; want 1 and 0", rep.BlocksHeld, len(h.search.calls))
	}
}

// Identical tasks over the same range must divide it, not duplicate it: every
// file fetched exactly once in total.
//
// All runners start on the same block and every fetch takes a minute, so they
// genuinely contend: without exclusive leases they would all work block 0 at
// once and fetch everything four times.
func TestConcurrentRunnersDivideTheRange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, everyCenter("COD"))
		h.fetch.delay = time.Minute
		set := testSet([]string{"COD"}, "ORBIT", "CLOCK")
		start, end := week2349, week2349.AddDate(0, 0, 27) // four GPS weeks

		var wg sync.WaitGroup
		reps := make([]Report, 4)
		for i := range reps {
			wg.Go(func() {
				r := h.resolver(t, set, func(c *Config) {
					c.Owner = fmt.Sprintf("task-%d", i)
					c.startBlock = func(int) int { return 0 }
				})
				reps[i] = run(r, start, end)
			})
		}
		wg.Wait()

		for name, n := range h.fetch.fetches() {
			if n != 1 {
				t.Errorf("%s fetched %d times", name, n)
			}
		}
		if got, want := len(h.fetch.fetches()), 28*2; got != want {
			t.Errorf("%d files fetched, want %d", got, want)
		}
		completed := map[time.Time]int{}
		held := 0
		for _, rep := range reps {
			held += rep.BlocksHeld
			for _, d := range rep.Dates {
				if d.Status == Complete {
					completed[d.Date]++
				}
			}
		}
		for _, d := range days(start, end) {
			if completed[d] != 1 {
				t.Errorf("%s completed by %d tasks, want 1", d.Format(time.DateOnly), completed[d])
			}
		}
		if held == 0 {
			t.Error("no runner ever found a block held; the runners did not contend")
		}
	})
}

// stealable is a lease store whose leases are lost at the first renewal.
type stealable struct{ renewals atomic.Int32 }

type stolenLease struct {
	s       *stealable
	expires time.Time
}

func (s *stealable) Acquire(_ context.Context, _, _ string, ttl time.Duration) (lease.Lease, error) {
	return &stolenLease{s: s, expires: time.Now().Add(ttl)}, nil
}
func (l *stolenLease) Renew(context.Context) error {
	l.s.renewals.Add(1)
	return fmt.Errorf("%w: taken over", lease.ErrLost)
}
func (l *stolenLease) Release(context.Context) error { return nil }
func (l *stolenLease) Expires() time.Time            { return l.expires }

func TestLostLeaseCancelsBlockAndWritesNoManifest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, everyCenter("COD"))
		h.fetch.gate = make(chan struct{}) // never opens: fetches run until cancelled
		store := &stealable{}
		r := h.resolver(t, testSet([]string{"COD"}, "ORBIT"), func(c *Config) {
			c.Leases = store
			c.LeaseTTL = 30 * time.Second
		})

		start := time.Now()
		rep := run(r, week2349, week2349.AddDate(0, 0, 2))
		if d := time.Since(start); d != 10*time.Second {
			t.Errorf("block cancelled after %v, want at the first renewal (TTL/3 = 10s)", d)
		}
		for _, d := range rep.Dates {
			if d.Status != Cancelled || !errors.Is(d.Err, ErrLeaseLost) {
				t.Errorf("%s: %s %v, want cancelled by ErrLeaseLost", d.Date.Format(time.DateOnly), d.Status, d.Err)
			}
			if m, _ := h.mans.Load("test", d.Date); m != nil {
				t.Errorf("%s: manifest written for a date this task no longer owns", d.Date.Format(time.DateOnly))
			}
		}
	})
}

// ---------------------------------------------------------------------------
// Two-phase shutdown
// ---------------------------------------------------------------------------

var errShutdown = errors.New("shutdown")

func TestShutdownFinishesInFlightBlockAndClaimsNoMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, everyCenter("COD"))
		h.fetch.gate = make(chan struct{})
		h.fetch.started = make(chan struct{}, 64)
		r := h.resolver(t, testSet([]string{"COD"}, "ORBIT"), func(c *Config) { c.DatesInFlight = 7 })

		claim, stopClaiming := context.WithCancelCause(context.Background())
		work := context.Background()
		done := make(chan Report, 1)
		go func() { done <- r.Run(claim, work, week2349, week2349.AddDate(0, 0, 13)) }()

		<-h.fetch.started // the first block is under way
		stopClaiming(errShutdown)
		close(h.fetch.gate) // in-flight work is allowed to finish
		rep := <-done

		for _, d := range rep.Dates[:7] {
			if d.Status != Complete {
				t.Errorf("in-flight %s: %s, want complete", d.Date.Format(time.DateOnly), d.Status)
			}
		}
		for _, d := range rep.Dates[7:] {
			if d.Status != NotStarted {
				t.Errorf("unclaimed %s: %s, want not-started", d.Date.Format(time.DateOnly), d.Status)
			}
		}
		if !errors.Is(rep.Stopped, errShutdown) {
			t.Errorf("Stopped = %v, want the shutdown cause", rep.Stopped)
		}
	})
}

func TestWorkCancellationReleasesLeaseImmediately(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, everyCenter("COD"))
		h.fetch.gate = make(chan struct{})
		h.fetch.started = make(chan struct{}, 64)
		r := h.resolver(t, testSet([]string{"COD"}, "ORBIT"), func(c *Config) { c.LeaseTTL = time.Hour })

		work, stopWork := context.WithCancelCause(context.Background())
		done := make(chan Report, 1)
		go func() { done <- r.Run(work, work, week2349, week2349) }()
		<-h.fetch.started
		stopWork(errShutdown)
		rep := <-done

		if d := rep.Dates[0]; d.Status != Cancelled || !errors.Is(d.Err, errShutdown) {
			t.Errorf("got %s %v, want cancelled by shutdown", d.Status, d.Err)
		}
		// Released on a context that outlives the cancellation, so another
		// task need not wait out the hour-long TTL.
		if _, err := h.leases.Acquire(t.Context(), r.leaseKey(block{id: 2349}), "next-task", time.Hour); err != nil {
			t.Errorf("lease not released after cancellation: %v", err)
		}
	})
}

func TestDryRunFindsButFetchesAndRecordsNothing(t *testing.T) {
	h := newHarness(t, everyCenter("COD"))
	set := testSet([]string{"COD"}, "ORBIT", "CLOCK")
	rep := run(h.resolver(t, set, func(c *Config) { c.DryRun = true }), week2349, week2349.AddDate(0, 0, 2))

	if n := rep.Count(Resolved); n != 3 {
		t.Errorf("resolved dates = %d, want 3", n)
	}
	for _, d := range rep.Dates {
		for _, it := range d.Items {
			if it.Status != ItemRemote || it.URI == "" {
				t.Errorf("%s %s: %s %q, want remote with a source", d.Date.Format(time.DateOnly), it.Product, it.Status, it.URI)
			}
		}
		if m, _ := h.mans.Load("test", d.Date); m != nil {
			t.Errorf("%s: dry run wrote a manifest", d.Date.Format(time.DateOnly))
		}
	}
	if n := len(h.fetch.fetches()); n != 0 {
		t.Errorf("dry run fetched %d files", n)
	}
	// A real run afterwards still does the work.
	if n := run(h.resolver(t, set), week2349, week2349).Count(Complete); n != 1 {
		t.Errorf("real run after dry run completed %d dates, want 1", n)
	}
}
