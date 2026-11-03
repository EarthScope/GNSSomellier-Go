package discover_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/bundle"
	"github.com/EarthScope/GNSSomellier-Go/internal/catalog"
	"github.com/EarthScope/GNSSomellier-Go/internal/discover"
	"github.com/EarthScope/GNSSomellier-Go/internal/health"
	"github.com/EarthScope/GNSSomellier-Go/internal/plan"
	"github.com/EarthScope/GNSSomellier-Go/internal/transport"
	"github.com/EarthScope/GNSSomellier-Go/specs"
	"go.uber.org/goleak"
)

const (
	alpha = "ftp://alpha.test"
	beta  = "ftp://beta.test"
	// AAFTPS declares ftps over an ftp:// hostname, so transport.Address
	// rewrites the scheme and that is the address the lister sees. Its ID
	// sorts before ALPHA and BETA, so only protocolRank can put it last.
	aaftps  = "ftps://aaftps.test"
	echo    = "ftp://echo.test"
	foxtrot = "ftp://foxtrot.test"

	orbit05M = "COD0OPSFIN_20250150000_01D_05M_ORB.SP3"
	orbit15M = "COD0OPSFIN_20250150000_01D_15M_ORB.SP3"
)

// fakeLister answers each address from a script and records every call, so a
// test can assert which mirrors were contacted and in what order.
type fakeLister struct {
	script map[string]func(ctx context.Context) ([]transport.Entry, error)

	mu    sync.Mutex
	calls []string // addr+dir
}

func (l *fakeLister) List(ctx context.Context, addr, dir string) ([]transport.Entry, error) {
	l.mu.Lock()
	l.calls = append(l.calls, addr+dir)
	l.mu.Unlock()
	if fn, ok := l.script[addr]; ok {
		return fn(ctx)
	}
	return nil, transport.ErrNotFound
}

// addrs returns the address of every call, in call order.
func (l *fakeLister) addrs(t *testing.T) []string {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, c := range l.calls {
		i := strings.Index(c, ".test")
		if i < 0 {
			t.Fatalf("unexpected call %q", c)
		}
		out = append(out, c[:i+len(".test")])
	}
	return out
}

func has(names ...string) func(context.Context) ([]transport.Entry, error) {
	return func(context.Context) ([]transport.Entry, error) {
		var out []transport.Entry
		for _, n := range names {
			out = append(out, transport.Entry{Name: n, Size: 1})
		}
		return out, nil
	}
}

func fails(err error) func(context.Context) ([]transport.Entry, error) {
	return func(context.Context) ([]transport.Entry, error) { return nil, err }
}

// mirrorFinder builds a Finder over the real meta and product specs but only
// the testdata centers, and no workspaces, so every listing goes to l.
func mirrorFinder(t *testing.T, l discover.Lister) *discover.Finder {
	t.Helper()
	return mirrorFinderWith(t, l, discover.Options{})
}

// mirrorFinderWith is mirrorFinder with the given Options.
func mirrorFinderWith(t *testing.T, l discover.Lister, o discover.Options) *discover.Finder {
	t.Helper()

	fsys := fstest.MapFS{}
	err := fs.WalkDir(specs.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.HasPrefix(p, "meta/") && !strings.HasPrefix(p, "products/") {
			return nil
		}
		data, err := fs.ReadFile(specs.FS, p)
		if err != nil {
			return err
		}
		fsys[p] = &fstest.MapFile{Data: data}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	const centers = "testdata/mirror/centers"
	ents, err := os.ReadDir(centers)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		data, err := os.ReadFile(path.Join(centers, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		fsys["centers/"+e.Name()] = &fstest.MapFile{Data: data}
	}

	s, err := bundle.LoadFS(fsys, "mirror-test")
	if err != nil {
		t.Fatalf("load specs: %v", err)
	}
	cat, err := catalog.Build(s.Options())
	if err != nil {
		t.Fatalf("build catalog: %v", err)
	}
	return discover.New(plan.New(cat), l, o)
}

// orbitQuery is the query every mirror test runs. Centers defaults to the three
// mirrors of the 05M file, so the extra testdata centers stay out of the way.
func orbitQuery(centers ...string) discover.Query {
	if len(centers) == 0 {
		centers = []string{"ALPHA", "BETA", "AAFTPS"}
	}
	return discover.Query{Request: plan.Request{
		Product: "ORBIT",
		Date:    day,
		Where:   map[string][]string{"AAA": {"COD"}, "TTT": {"FIN"}},
		Centers: centers,
	}}
}

func search(t *testing.T, l *fakeLister, q discover.Query) discover.Report {
	t.Helper()
	rep, err := mirrorFinder(t, l).Search(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func wantCalls(t *testing.T, l *fakeLister, want ...string) {
	t.Helper()
	if got := l.addrs(t); !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
}

func wantOneResult(t *testing.T, rep discover.Report, host, name string) {
	t.Helper()
	if len(rep.Results) != 1 {
		t.Fatalf("got %d results, want 1: %+v", len(rep.Results), rep.Results)
	}
	if r := rep.Results[0]; r.Host != host || r.Filename != name {
		t.Errorf("got %s from %s, want %s from %s", r.Filename, r.Host, name, host)
	}
}

func TestFirstMirrorWithMatchEndsCopySet(t *testing.T) {
	l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
		alpha: has(orbit05M),
		beta:  has(orbit05M),
	}}
	rep := search(t, l, orbitQuery())
	wantOneResult(t, rep, alpha, orbit05M)
	wantCalls(t, l, alpha)
}

func TestNotFoundMovesToNextMirror(t *testing.T) {
	l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
		alpha: fails(transport.ErrNotFound),
		beta:  has(orbit05M),
	}}
	rep := search(t, l, orbitQuery())
	wantOneResult(t, rep, beta, orbit05M)
	wantCalls(t, l, alpha, beta)
}

func TestEmptyListingMovesToNextMirror(t *testing.T) {
	l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
		alpha: has("README.txt"),
		beta:  has(orbit05M),
	}}
	rep := search(t, l, orbitQuery())
	wantOneResult(t, rep, beta, orbit05M)
	wantCalls(t, l, alpha, beta)
}

func TestFailureBeforeMatchIsNotReported(t *testing.T) {
	l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
		alpha: fails(errors.New("refused")),
		beta:  has(orbit05M),
	}}
	rep := search(t, l, orbitQuery())
	wantOneResult(t, rep, beta, orbit05M)
	if len(rep.Failures) != 0 {
		t.Errorf("a copy set that found its file reported failures: %v", rep.Failures)
	}
}

func TestExhaustedCopySetReportsEveryFailure(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		refused := errors.New("refused")
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha:  fails(refused),
			beta:   fails(refused),
			aaftps: fails(refused),
		}}
		rep := search(t, l, orbitQuery())
		if len(rep.Results) != 0 {
			t.Errorf("got %d results, want 0", len(rep.Results))
		}
		if len(rep.Failures) != 3 {
			t.Errorf("got %d failures, want 3: %v", len(rep.Failures), rep.Failures)
		}
		if rep.Absent() {
			t.Error("unreachable mirrors must not read as a clean absence")
		}
	})
}

func TestEveryMirrorAnsweredNothing(t *testing.T) {
	l := &fakeLister{}
	rep := search(t, l, orbitQuery())
	if !rep.Absent() {
		t.Errorf("every mirror said not found, want Absent: %+v", rep)
	}
	wantCalls(t, l, alpha, beta, aaftps)
}

func TestProtocolOrdersMirrors(t *testing.T) {
	l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
		aaftps: has(orbit05M),
	}}
	rep := search(t, l, orbitQuery())
	wantOneResult(t, rep, "ftp://aaftps.test", orbit05M)
	wantCalls(t, l, alpha, beta, aaftps)
}

func TestSharedDirectoryListedOnce(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha: has(orbit05M, orbit15M),
		}}
		rep := search(t, l, orbitQuery("ALPHA", "BETA", "AAFTPS", "DELTA"))
		if len(rep.Results) != 2 {
			t.Errorf("got %d results, want the 05M and 15M files: %+v", len(rep.Results), rep.Results)
		}
		wantCalls(t, l, alpha)
		if rep.Listed != 1 {
			t.Errorf("Listed = %d, want 1", rep.Listed)
		}
	})
}

// AAFTPS and HOTEL write one server two ways (ftp:// declared ftps, and
// ftps://). They share one listing, so its failure is one failure, reported
// once, even though the two centers spell the host differently.
func TestSharedAddressFailureReportedOnce(t *testing.T) {
	l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
		aaftps: fails(errors.New("refused")),
	}}
	rep := search(t, l, orbitQuery("AAFTPS", "HOTEL"))
	wantCalls(t, l, aaftps)
	if len(rep.Failures) != 1 {
		t.Errorf("got %d failures, want 1: %v", len(rep.Failures), rep.Failures)
	}
}

// A cancelled search returns the cancellation, not a partial report, and
// leaves no listing goroutine behind.
func TestCancelledSearchReturnsContextError(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		blocks := func(ctx context.Context) ([]transport.Entry, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha: blocks, beta: blocks, aaftps: blocks,
		}}
		f := mirrorFinder(t, l)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := f.Search(ctx, orbitQuery())
			done <- err
		}()
		synctest.Wait() // Search is now blocked in alpha's listing
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Search returned %v, want context.Canceled", err)
		}
		// The walk stops at the cancellation instead of dialing the rest.
		wantCalls(t, l, alpha)
	})
}

// The known trade-off in the design note: with SMP unbound, ECHO and FOXTROT
// look for the same file pattern, so the first mirror with any match wins even
// though a later one holds the file the preferences rank higher.
func TestFirstMirrorsVariantsWin(t *testing.T) {
	l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
		echo:    has(orbit15M),
		foxtrot: has(orbit05M),
	}}
	q := orbitQuery("ECHO", "FOXTROT")
	q.Prefer = []discover.Preference{{Field: "SMP", Order: []string{"05M"}}}
	rep := search(t, l, q)
	wantOneResult(t, rep, echo, orbit15M)
	wantCalls(t, l, echo)
}

// after answers with then once d has passed, or returns ctx.Err() if the
// search is cancelled first, as the real lister does.
func after(d time.Duration, then func(context.Context) ([]transport.Entry, error)) func(context.Context) ([]transport.Entry, error) {
	return func(ctx context.Context) ([]transport.Entry, error) {
		select {
		case <-time.After(d):
			return then(ctx)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// timedSearch runs q under synctest's fake clock and reports how long it took.
func timedSearch(t *testing.T, f *discover.Finder, q discover.Query) (discover.Report, time.Duration) {
	t.Helper()
	start := time.Now()
	rep, err := f.Search(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	return rep, time.Since(start)
}

func TestSlowMirrorIsHedged(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha: after(10*time.Second, has(orbit05M)),
			beta:  has(orbit05M),
		}}
		rep, took := timedSearch(t, mirrorFinder(t, l), orbitQuery())
		wantOneResult(t, rep, beta, orbit05M)
		if took != 2*time.Second {
			t.Errorf("Search took %v, want 2s", took)
		}
		wantCalls(t, l, alpha, beta)
	})
}

// Hedging starts the next copy without cancelling the first, so a slow first
// copy that answers before the hedge still wins.
func TestHedgeKeepsFirstCopyRunning(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha: after(3*time.Second, has(orbit05M)),
			beta:  after(10*time.Second, has(orbit05M)),
		}}
		rep, took := timedSearch(t, mirrorFinder(t, l), orbitQuery())
		wantOneResult(t, rep, alpha, orbit05M)
		if took != 3*time.Second {
			t.Errorf("Search took %v, want 3s: it must not wait for beta", took)
		}
		wantCalls(t, l, alpha, beta)
	})
}

// alpha would answer with the file one tick after beta does. The walk returns
// on beta's answer at once, in the same instant, so alpha's match never
// reaches it: Search cancels alpha instead.
func TestEarlierCopyAnsweringLateDoesNotReplaceWinner(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha: after(2*time.Second+time.Nanosecond, has(orbit05M)),
			beta:  has(orbit05M),
		}}
		rep, took := timedSearch(t, mirrorFinder(t, l), orbitQuery())
		wantOneResult(t, rep, beta, orbit05M)
		if took != 2*time.Second {
			t.Errorf("Search took %v, want 2s", took)
		}
		wantCalls(t, l, alpha, beta)
	})
}

func TestNegativeHedgeDelayWaits(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha: after(10*time.Second, has(orbit05M)),
			beta:  has(orbit05M),
		}}
		f := mirrorFinderWith(t, l, discover.Options{HedgeDelay: -1})
		rep, took := timedSearch(t, f, orbitQuery())
		wantOneResult(t, rep, alpha, orbit05M)
		if took != 10*time.Second {
			t.Errorf("Search took %v, want 10s", took)
		}
		wantCalls(t, l, alpha)
	})
}

// Cancelling while a hedge is in flight returns the cancellation from Search
// at once and leaves no listing goroutine behind.
func TestCancelDuringHedge(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		blocks := func(ctx context.Context) ([]transport.Entry, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha: blocks, beta: blocks,
		}}
		f := mirrorFinder(t, l)

		ctx, cancel := context.WithCancel(t.Context())
		start := time.Now()
		done := make(chan error, 1)
		go func() {
			_, err := f.Search(ctx, orbitQuery())
			done <- err
		}()
		time.Sleep(3 * time.Second) // alpha at 0s, beta hedged at 2s
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Search returned %v, want context.Canceled", err)
		}
		if took := time.Since(start); took != 3*time.Second {
			t.Errorf("Search returned after %v, want 3s", took)
		}
		wantCalls(t, l, alpha, beta)
	})
}

// A copy that lost a hedge is cancelled and waited for before Search returns.
func TestLosingCopyIsCancelledBeforeSearchReturns(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		var cancelled atomic.Bool
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha: func(ctx context.Context) ([]transport.Entry, error) {
				<-ctx.Done()
				cancelled.Store(true)
				return nil, ctx.Err()
			},
			beta: has(orbit05M),
		}}
		rep, took := timedSearch(t, mirrorFinder(t, l), orbitQuery())
		wantOneResult(t, rep, beta, orbit05M)
		if took != 2*time.Second {
			t.Errorf("Search took %v, want 2s", took)
		}
		if !cancelled.Load() {
			t.Error("Search returned before the losing copy saw cancellation")
		}
	})
}

// alpha fails at 3s, after beta was hedged in at 2s and before beta finds the
// file at 4s. The set found its file, so alpha's failure is not reported.
func TestHedgedSetWithMatchReportsNoFailures(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha: after(3*time.Second, fails(errors.New("refused"))),
			beta:  after(2*time.Second, has(orbit05M)),
		}}
		rep, took := timedSearch(t, mirrorFinder(t, l), orbitQuery())
		wantOneResult(t, rep, beta, orbit05M)
		if took != 4*time.Second {
			t.Errorf("Search took %v, want 4s", took)
		}
		if len(rep.Failures) != 0 {
			t.Errorf("a copy set that found its file reported failures: %v", rep.Failures)
		}
		// alpha's failure at 3s started AAFTPS, which said not found.
		wantCalls(t, l, alpha, beta, aaftps)
	})
}

func TestExhaustedHedgedSetReportsEveryFailure(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		refused := errors.New("refused")
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha:  after(5*time.Second, fails(refused)),
			beta:   fails(refused),
			aaftps: fails(refused),
		}}
		rep, took := timedSearch(t, mirrorFinder(t, l), orbitQuery())
		if len(rep.Results) != 0 {
			t.Errorf("got %d results, want 0", len(rep.Results))
		}
		if len(rep.Failures) != 3 {
			t.Errorf("got %d failures, want 3: %v", len(rep.Failures), rep.Failures)
		}
		if rep.Absent() {
			t.Error("unreachable mirrors must not read as a clean absence")
		}
		if took != 5*time.Second {
			t.Errorf("Search took %v, want 5s", took)
		}
	})
}

// beta, hedged in at 2s, misses at once while alpha is still running; the
// miss starts AAFTPS in the same instant rather than at the next hedge.
func TestMissDuringHedgeStartsNextCopyAtOnce(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha:  after(10*time.Second, has(orbit05M)),
			beta:   fails(transport.ErrNotFound),
			aaftps: has(orbit05M),
		}}
		rep, took := timedSearch(t, mirrorFinder(t, l), orbitQuery())
		wantOneResult(t, rep, "ftp://aaftps.test", orbit05M)
		if took != 2*time.Second {
			t.Errorf("Search took %v, want 2s", took)
		}
		wantCalls(t, l, alpha, beta, aaftps)
	})
}

// fakeHealth is a HostHealth that serves a fixed down set and records every
// observation.
type fakeHealth struct {
	down map[string]bool

	mu       sync.Mutex
	observed map[string][]bool
}

func (h *fakeHealth) Down(addr string) bool { return h.down[addr] }

func (h *fakeHealth) Observe(addr string, reachable bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.observed == nil {
		h.observed = map[string][]bool{}
	}
	h.observed[addr] = append(h.observed[addr], reachable)
}

func (h *fakeHealth) wantObserved(t *testing.T, want map[string][]bool) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.observed) != len(want) {
		t.Errorf("observed %v, want %v", h.observed, want)
		return
	}
	for addr, w := range want {
		if !slices.Equal(h.observed[addr], w) {
			t.Errorf("observed %v, want %v", h.observed, want)
			return
		}
	}
}

func TestDownCopyIsSkippedWhenHealthyCopyMatches(t *testing.T) {
	l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
		alpha: has(orbit05M),
		beta:  has(orbit05M),
	}}
	h := &fakeHealth{down: map[string]bool{alpha: true}}
	rep, err := mirrorFinderWith(t, l, discover.Options{Health: h}).Search(context.Background(), orbitQuery())
	if err != nil {
		t.Fatal(err)
	}
	wantOneResult(t, rep, beta, orbit05M)
	wantCalls(t, l, beta)
}

// A healthy copy slower than the hedge delay must not hedge into a down host:
// the down host is skipped, not started alongside.
func TestSlowHealthyCopyDoesNotHedgeIntoDownHost(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha:  has(orbit05M),
			beta:   after(5*time.Second, has(orbit05M)),
			aaftps: has(orbit05M),
		}}
		h := &fakeHealth{down: map[string]bool{alpha: true, aaftps: true}}
		rep, err := mirrorFinderWith(t, l, discover.Options{Health: h}).Search(context.Background(), orbitQuery())
		if err != nil {
			t.Fatal(err)
		}
		wantOneResult(t, rep, beta, orbit05M)
		wantCalls(t, l, beta)
	})
}

func TestDownCopyIsSkippedWhenHealthyCopiesMiss(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha: has(orbit05M),
		}}
		h := &fakeHealth{down: map[string]bool{alpha: true}}
		rep, err := mirrorFinderWith(t, l, discover.Options{Health: h}).Search(context.Background(), orbitQuery())
		if err != nil {
			t.Fatal(err)
		}
		wantCalls(t, l, beta, aaftps)
		if len(rep.Results) != 0 {
			t.Errorf("got %d results, want 0", len(rep.Results))
		}
		if len(rep.Failures) != 1 || !errors.Is(rep.Failures[0].Err, discover.ErrHostDown) {
			t.Fatalf("failures = %v, want one ErrHostDown", rep.Failures)
		}
		if f := rep.Failures[0]; f.Host != alpha {
			t.Errorf("skip failure names %s, want %s", f.Host, alpha)
		}
		if rep.Absent() {
			t.Error("a skipped down copy must not read as a clean absence")
		}
	})
}

func TestAllCopiesDownContactsNothing(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			aaftps: has(orbit05M),
		}}
		h := &fakeHealth{down: map[string]bool{alpha: true, beta: true, aaftps: true}}
		rep, err := mirrorFinderWith(t, l, discover.Options{Health: h}).Search(context.Background(), orbitQuery())
		if err != nil {
			t.Fatal(err)
		}
		wantCalls(t, l)
		if len(rep.Results) != 0 {
			t.Errorf("got %d results, want 0", len(rep.Results))
		}
		if len(rep.Failures) != 3 {
			t.Fatalf("got %d failures, want 3: %v", len(rep.Failures), rep.Failures)
		}
		for _, f := range rep.Failures {
			if !errors.Is(f.Err, discover.ErrHostDown) {
				t.Errorf("failure %v does not wrap ErrHostDown", f)
			}
		}
		if rep.Absent() {
			t.Error("every copy skipped must not read as a clean absence")
		}
	})
}

func TestSkippedCopyIsNotObserved(t *testing.T) {
	l := &fakeLister{}
	h := &fakeHealth{down: map[string]bool{alpha: true}}
	_, err := mirrorFinderWith(t, l, discover.Options{Health: h}).Search(context.Background(), orbitQuery())
	if err != nil {
		t.Fatal(err)
	}
	h.wantObserved(t, map[string][]bool{beta: {true}, aaftps: {true}})
}

func TestOutcomesAreObserved(t *testing.T) {
	l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
		alpha:  fails(errors.New("refused")),
		beta:   fails(transport.ErrNotFound),
		aaftps: has(orbit05M),
	}}
	h := &fakeHealth{}
	_, err := mirrorFinderWith(t, l, discover.Options{Health: h}).Search(context.Background(), orbitQuery())
	if err != nil {
		t.Fatal(err)
	}
	h.wantObserved(t, map[string][]bool{alpha: {false}, beta: {true}, aaftps: {true}})
}

func TestCircuitOpenAndCancelNotObserved(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha: fails(transport.ErrCircuitOpen),
			// beta is still listing when aaftps wins, so Search cancels it.
			beta: func(ctx context.Context) ([]transport.Entry, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
			aaftps: has(orbit05M),
		}}
		h := &fakeHealth{}
		rep, err := mirrorFinderWith(t, l, discover.Options{Health: h}).Search(context.Background(), orbitQuery())
		if err != nil {
			t.Fatal(err)
		}
		wantOneResult(t, rep, "ftp://aaftps.test", orbit05M)
		h.wantObserved(t, map[string][]bool{aaftps: {true}})
	})
}

// With the real store, one transient failure must not demote the primary
// mirror for the rest of a multi-date run: the next Search still tries it
// first. Only a second failure in the run skips it.
func TestOneFailureDoesNotSkipHostForLaterSearches(t *testing.T) {
	defer goleak.VerifyNone(t)
	synctest.Test(t, func(t *testing.T) {
		l := &fakeLister{script: map[string]func(context.Context) ([]transport.Entry, error){
			alpha: fails(errors.New("data channel timeout")),
			beta:  has(orbit05M),
		}}
		store := health.Open(filepath.Join(t.TempDir(), "hosts.json"))
		f := mirrorFinderWith(t, l, discover.Options{Health: store})

		for range 3 {
			rep, err := f.Search(t.Context(), orbitQuery())
			if err != nil {
				t.Fatal(err)
			}
			wantOneResult(t, rep, beta, orbit05M)
		}
		wantCalls(t, l, alpha, beta, alpha, beta, beta)
	})
}
