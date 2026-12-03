package search_test

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/network"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults/specs"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
	"go.uber.org/goleak"
)

// Every Find must cancel and wait for the copies it started, hedged or
// abandoned, before it returns.
func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// host is how one scripted server behaves.
type host struct {
	delay    time.Duration // before it answers
	files    []string      // what a listing returns
	notFound bool          // the directory does not exist
	fail     error         // it answers with this error
	down     bool          // the Lister marks it down
	answered bool          // it has answered before this search
}

// fake is a scripted search.Lister. Its delays run on the synctest clock.
type fake struct {
	mu    sync.Mutex
	hosts map[string]*host
	calls []string
}

var _ search.Lister = (*fake)(nil)
var _ search.Lister = (*network.Manager)(nil)

func (f *fake) List(ctx context.Context, srv catalog.Server, dir, prefix string) ([]network.Entry, error) {
	f.mu.Lock()
	h := f.hosts[srv.Host]
	f.calls = append(f.calls, srv.Host)
	f.mu.Unlock()
	select {
	case <-time.After(h.delay):
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	f.mu.Lock()
	h.answered = true
	f.mu.Unlock()
	switch {
	case h.fail != nil:
		return nil, h.fail
	case h.notFound:
		return nil, fmt.Errorf("%s/%s: %w", srv.Host, dir, network.ErrNotFound)
	}
	var out []network.Entry
	for _, name := range h.files {
		out = append(out, network.Entry{Name: name, Size: 1})
	}
	return out, nil
}

// Stat answers from the host's files, by name, after the host's delay. It
// records the call as "host:path".
func (f *fake) Stat(ctx context.Context, srv catalog.Server, file string) (network.Entry, error) {
	f.mu.Lock()
	h := f.hosts[srv.Host]
	f.calls = append(f.calls, srv.Host+":"+file)
	f.mu.Unlock()
	select {
	case <-time.After(h.delay):
	case <-ctx.Done():
		return network.Entry{}, context.Cause(ctx)
	}
	f.mu.Lock()
	h.answered = true
	f.mu.Unlock()
	if h.fail != nil {
		return network.Entry{}, h.fail
	}
	name := path.Base(file)
	if slices.Contains(h.files, name) {
		return network.Entry{Name: name, Size: 7}, nil
	}
	return network.Entry{}, fmt.Errorf("%s: %w", file, network.ErrNotFound)
}

func (f *fake) Down(srv catalog.Server) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hosts[srv.Host].down
}

func (f *fake) AnsweredSince(srv catalog.Server, _ time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hosts[srv.Host].answered
}

func (f *fake) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

var orbitOffering = func() catalog.Offering {
	var src catalog.Sources
	if err := src.AddTreeFS(specs.FS, "embedded"); err != nil {
		panic(err)
	}
	cat, err := catalog.Compile(src)
	if err != nil {
		panic(err)
	}
	return cat.Offerings("", "ORBIT")[0]
}()

const orb, clk = `^ORB\.SP3$`, `^CLK\.CLK$`

// target looks for files matching pattern on the server named name. Targets
// with the same pattern are copies of one file.
func target(name, pattern string) query.SearchTarget {
	return query.SearchTarget{
		Offering: orbitOffering,
		Source:   name,
		Server:   catalog.Server{ID: name, Name: name, Protocol: catalog.FTP, Host: name, MaxConns: 4},
		Dir:      "pub",
		File:     regexp.MustCompile(pattern),
	}
}

func found(rs []search.Result) []string {
	out := []string{}
	for _, r := range rs {
		out = append(out, r.Source+":"+r.Filename)
	}
	return out
}

// run is one Find over a fresh fake, on the synctest clock. It returns the
// report, the servers asked in order, and how long the Find took.
type run struct {
	report  search.Report
	calls   []string
	elapsed time.Duration
}

func find(t *testing.T, hosts map[string]*host, hedge time.Duration, greedy bool, targets ...query.SearchTarget) run {
	t.Helper()
	var out run
	synctest.Test(t, func(t *testing.T) {
		f := &fake{hosts: hosts}
		start := time.Now()
		rep, err := search.New(f, search.Options{HedgeDelay: hedge}).Find(t.Context(), targets, nil, greedy)
		if err != nil {
			t.Fatal(err)
		}
		out = run{rep, f.called(), time.Since(start)}
	})
	return out
}

func TestHedgeAsksTheNextMirrorAndTheFirstMatchWins(t *testing.T) {
	r := find(t, map[string]*host{
		"a": {delay: 10 * time.Second, files: []string{"ORB.SP3"}},
		"b": {files: []string{"ORB.SP3"}},
	}, 2*time.Second, false, target("a", orb), target("b", orb))

	if got := found(r.report.Results); !slices.Equal(got, []string{"b:ORB.SP3"}) {
		t.Errorf("results = %v, want the faster mirror's file", got)
	}
	if !slices.Equal(r.calls, []string{"a", "b"}) {
		t.Errorf("asked %v, want a then b", r.calls)
	}
	if r.elapsed != 2*time.Second {
		t.Errorf("took %v, want the hedge delay (2s): the slow mirror is not waited for", r.elapsed)
	}
}

func TestNoHedgeWaitsForTheFirstMirror(t *testing.T) {
	r := find(t, map[string]*host{
		"a": {delay: 10 * time.Second, files: []string{"ORB.SP3"}},
		"b": {files: []string{"ORB.SP3"}},
	}, -1, false, target("a", orb), target("b", orb))

	if got := found(r.report.Results); !slices.Equal(got, []string{"a:ORB.SP3"}) {
		t.Errorf("results = %v, want the first mirror's file", got)
	}
	if !slices.Equal(r.calls, []string{"a"}) {
		t.Errorf("asked %v, want only a", r.calls)
	}
	if r.elapsed != 10*time.Second {
		t.Errorf("took %v, want 10s", r.elapsed)
	}
}

func TestAMissMovesOnAtOnce(t *testing.T) {
	r := find(t, map[string]*host{
		"a": {notFound: true},
		"b": {files: []string{"ORB.SP3"}},
	}, time.Minute, false, target("a", orb), target("b", orb))

	if got := found(r.report.Results); !slices.Equal(got, []string{"b:ORB.SP3"}) {
		t.Errorf("results = %v, want the second mirror's file", got)
	}
	if r.elapsed != 0 {
		t.Errorf("took %v, want no wait for the hedge delay", r.elapsed)
	}
	if len(r.report.Failures) != 0 {
		t.Errorf("failures = %v, want none: a set that found its file reports no misses", r.report.Failures)
	}
}

func TestADownServerIsNeverAsked(t *testing.T) {
	r := find(t, map[string]*host{
		"a": {down: true, files: []string{"ORB.SP3"}},
		"b": {files: []string{"ORB.SP3"}},
	}, time.Minute, false, target("a", orb), target("b", orb))

	if !slices.Equal(r.calls, []string{"b"}) {
		t.Errorf("asked %v, want only b", r.calls)
	}
	if got := found(r.report.Results); !slices.Equal(got, []string{"b:ORB.SP3"}) {
		t.Errorf("results = %v", got)
	}
}

func TestOnlyADownServerIsUnreachableNotAbsent(t *testing.T) {
	r := find(t, map[string]*host{
		"a": {down: true, files: []string{"ORB.SP3"}},
	}, time.Minute, false, target("a", orb))

	if len(r.calls) != 0 {
		t.Errorf("asked %v, want nothing", r.calls)
	}
	if r.report.Absent() {
		t.Error("Absent() = true for a server that was never asked")
	}
	if len(r.report.Failures) != 1 || !errors.Is(r.report.Failures[0], network.ErrServerDown) {
		t.Errorf("failures = %v, want one wrapping ErrServerDown", r.report.Failures)
	}
}

func TestAbsentWhenEveryServerAnsweredWithoutIt(t *testing.T) {
	r := find(t, map[string]*host{
		"a": {notFound: true},
		"b": {files: []string{"OTHER.SP3"}},
	}, time.Minute, false, target("a", orb), target("b", orb))

	if !r.report.Absent() {
		t.Errorf("Absent() = false; report = %+v", r.report)
	}
}

func TestAFailureIsReported(t *testing.T) {
	r := find(t, map[string]*host{
		"a": {fail: errors.New("connection refused")},
	}, time.Minute, false, target("a", orb))

	if r.report.Absent() || len(r.report.Failures) != 1 {
		t.Errorf("report = %+v, want one failure and not absent", r.report)
	}
}

// greedy is one fast server holding one file and one slow server holding
// another.
func greedy(slowAnsweredBefore bool) map[string]*host {
	return map[string]*host{
		"fast": {files: []string{"ORB.SP3"}},
		"slow": {delay: 30 * time.Second, files: []string{"CLK.CLK"}, answered: slowAnsweredBefore},
	}
}

func TestGreedyAbandonsAServerThatHasNeverAnswered(t *testing.T) {
	r := find(t, greedy(false), -1, true, target("fast", orb), target("slow", clk))

	if r.elapsed != 0 {
		t.Errorf("took %v, want no wait on the silent server", r.elapsed)
	}
	if got := found(r.report.Results); !slices.Equal(got, []string{"fast:ORB.SP3"}) {
		t.Errorf("results = %v", got)
	}
	if len(r.report.Failures) != 1 || !errors.Is(r.report.Failures[0], search.ErrAbandoned) {
		t.Errorf("failures = %v, want one wrapping ErrAbandoned", r.report.Failures)
	}
}

func TestGreedyWaitsForAServerThatHasAnsweredBefore(t *testing.T) {
	r := find(t, greedy(true), -1, true, target("fast", orb), target("slow", clk))

	if len(r.report.Results) != 2 {
		t.Errorf("results = %v, want both files", found(r.report.Results))
	}
}

func TestNotGreedyWaitsForEveryServer(t *testing.T) {
	r := find(t, greedy(false), -1, false, target("fast", orb), target("slow", clk))

	if len(r.report.Results) != 2 || r.elapsed != 30*time.Second {
		t.Errorf("results = %v after %v, want both files after 30s", found(r.report.Results), r.elapsed)
	}
}

func TestSidecarsAreNotProducts(t *testing.T) {
	r := find(t, map[string]*host{
		"a": {files: []string{"ORB.SP3", "ORB.SP3_prov.json", "ORB.SP3_lock.json"}},
	}, time.Minute, false, target("a", `^ORB\.SP3.*$`))

	if got := found(r.report.Results); !slices.Equal(got, []string{"a:ORB.SP3"}) {
		t.Errorf("results = %v, want only the product", got)
	}
}

func TestACancelledFindIsAnErrorNotAnEmptyReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{hosts: map[string]*host{"a": {delay: time.Hour, files: []string{"ORB.SP3"}}}}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := search.New(f, search.Options{}).Find(ctx, []query.SearchTarget{target("a", orb)}, nil, false)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the deadline", err)
		}
	})
}

// unlisted is a target on a server that cannot list, for the file name (the
// template's name, before any compression suffix), or with name "" for a
// filename the query leaves open.
func unlisted(server, name string) query.SearchTarget {
	t := target(server, `^ORB\.SP3(?:\.gz|\.Z|\.bz2|\.zip)?$`)
	t.Server.Unlisted = true
	t.Name = name
	return t
}

func TestUnlistedServerIsAskedByName(t *testing.T) {
	r := find(t, map[string]*host{
		"api": {files: []string{"ORB.SP3.gz"}},
	}, -1, false, unlisted("api", "ORB.SP3"))

	if got := found(r.report.Results); !slices.Equal(got, []string{"api:ORB.SP3.gz"}) {
		t.Fatalf("results = %v, want the compressed file", got)
	}
	if size := r.report.Results[0].Size; size != 7 {
		t.Errorf("size = %d, want the size Stat reported", size)
	}
	want := []string{"api:pub/ORB.SP3", "api:pub/ORB.SP3.gz"}
	if !slices.Equal(r.calls, want) {
		t.Errorf("asked %v, want the bare name and then .gz, and no listing", r.calls)
	}
}

func TestUnlistedServerWithoutTheFileIsAbsent(t *testing.T) {
	r := find(t, map[string]*host{"api": {}}, -1, false, unlisted("api", "ORB.SP3"))

	if !r.report.Absent() {
		t.Errorf("report = %+v, want absent: the server answered every name", r.report)
	}
	if n := len(r.calls); n != 5 {
		t.Errorf("asked %d names, want 5 (bare and four suffixes)", n)
	}
}

func TestUnlistedServerFailureIsReported(t *testing.T) {
	boom := errors.New("boom")
	r := find(t, map[string]*host{"api": {fail: boom}}, -1, false, unlisted("api", "ORB.SP3"))

	if len(r.report.Failures) != 1 || !errors.Is(r.report.Failures[0], boom) {
		t.Errorf("failures = %v, want the server's error", r.report.Failures)
	}
	if n := len(r.calls); n != 1 {
		t.Errorf("asked %d names, want 1: a failure is not a miss", n)
	}
}

func TestUnlistedServerNeedsAWholeName(t *testing.T) {
	r := find(t, map[string]*host{
		"api":    {files: []string{"ORB.SP3"}},
		"mirror": {files: []string{"ORB.SP3"}},
	}, -1, false, unlisted("api", ""))

	if len(r.report.Failures) != 1 || !errors.Is(r.report.Failures[0], search.ErrUnlistable) {
		t.Errorf("failures = %v, want ErrUnlistable", r.report.Failures)
	}
	if len(r.calls) != 0 {
		t.Errorf("asked %v, want nothing", r.calls)
	}

	// A mirror that can list still finds the file, and the unlisted copy's
	// failure is not reported beside it.
	m := target("mirror", `^ORB\.SP3(?:\.gz|\.Z|\.bz2|\.zip)?$`)
	r = find(t, map[string]*host{
		"api":    {files: []string{"ORB.SP3"}},
		"mirror": {files: []string{"ORB.SP3"}},
	}, -1, false, unlisted("api", ""), m)
	if got := found(r.report.Results); !slices.Equal(got, []string{"mirror:ORB.SP3"}) || len(r.report.Failures) != 0 {
		t.Errorf("results = %v, failures = %v; want the mirror's file alone", got, r.report.Failures)
	}
}
