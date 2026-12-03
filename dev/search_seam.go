//go:build ignore

// search_seam checks how a search walks mirrors, with no network: a scripted
// fake stands behind search.Lister, where network.Manager stands in use. It
// covers hedging a slow mirror, moving on at once after a miss, skipping a
// server marked down, telling "absent" from "unreachable", and a greedy
// search abandoning servers that have never answered. It prints one line per
// check and exits 1 if any fails.
//
//	go run dev/search_seam.go
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sync"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/network"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
)

// host is how one fake server behaves.
type host struct {
	delay    time.Duration // before it answers
	files    []string      // what a listing returns
	notFound bool          // the directory does not exist
	fail     error         // it answers with this error
	down     bool          // the Lister marks it down
	answered bool          // it has answered before this search
}

// fake is a scripted search.Lister.
type fake struct {
	mu    sync.Mutex
	hosts map[string]*host
	calls []string
}

var _ search.Lister = (*fake)(nil)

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
	return append([]string(nil), f.calls...)
}

var offering catalog.Offering

// target looks for files matching pattern on the server named name. Targets
// with the same pattern are copies of one file.
func target(name, pattern string) query.SearchTarget {
	return query.SearchTarget{
		Offering: offering,
		Source:   name,
		Server:   catalog.Server{ID: name, Name: name, Protocol: catalog.FTP, Host: name, MaxConns: 4},
		Dir:      "pub",
		File:     regexp.MustCompile(pattern),
	}
}

func sources(rs []search.Result) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Source+":"+r.Filename)
	}
	return out
}

var failed int

func check(what string, got, want any) {
	g, w := fmt.Sprint(got), fmt.Sprint(want)
	if g == w {
		fmt.Printf("ok    %s: %s\n", what, g)
		return
	}
	failed++
	fmt.Printf("FAIL  %s\n        got  %s\n        want %s\n", what, g, w)
}

// find runs one search over a fresh fake and returns its report, the
// servers it asked, and how long it took.
func find(hosts map[string]*host, hedge time.Duration, greedy bool, targets ...query.SearchTarget) (search.Report, []string, time.Duration) {
	f := &fake{hosts: hosts}
	start := time.Now()
	rep, err := search.New(f, search.Options{HedgeDelay: hedge}).Find(context.Background(), targets, nil, greedy)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return rep, f.called(), time.Since(start)
}

func main() {
	cat, err := defaults.Catalog()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	offering = cat.Offerings("", "ORBIT")[0]
	const orb = `^ORB\.SP3$`

	// A mirror slow to answer is hedged: the next is asked alongside it, and
	// the first match wins.
	rep, calls, took := find(map[string]*host{
		"a": {delay: 400 * time.Millisecond, files: []string{"ORB.SP3"}},
		"b": {files: []string{"ORB.SP3"}},
	}, 50*time.Millisecond, false, target("a", orb), target("b", orb))
	check("hedged: the faster mirror's file", sources(rep.Results), []string{"b:ORB.SP3"})
	check("hedged: both mirrors asked", calls, []string{"a", "b"})
	check("hedged: does not wait for the slow one", took < 300*time.Millisecond, true)

	// With hedging off, the first mirror is waited for.
	rep, calls, took = find(map[string]*host{
		"a": {delay: 200 * time.Millisecond, files: []string{"ORB.SP3"}},
		"b": {files: []string{"ORB.SP3"}},
	}, -1, false, target("a", orb), target("b", orb))
	check("no hedge: the first mirror's file", sources(rep.Results), []string{"a:ORB.SP3"})
	check("no hedge: only the first mirror asked", calls, []string{"a"})
	check("no hedge: waited for it", took >= 200*time.Millisecond, true)

	// A miss moves on to the next mirror at once, without waiting for the
	// hedge delay.
	rep, calls, took = find(map[string]*host{
		"a": {notFound: true},
		"b": {files: []string{"ORB.SP3"}},
	}, time.Second, false, target("a", orb), target("b", orb))
	check("miss: next mirror's file", sources(rep.Results), []string{"b:ORB.SP3"})
	check("miss: moved on at once", took < 300*time.Millisecond, true)

	// A server marked down is never asked.
	rep, calls, _ = find(map[string]*host{
		"a": {down: true, files: []string{"ORB.SP3"}},
		"b": {files: []string{"ORB.SP3"}},
	}, time.Second, false, target("a", orb), target("b", orb))
	check("down: skipped", calls, []string{"b"})
	check("down: file from the other mirror", sources(rep.Results), []string{"b:ORB.SP3"})

	// With only a down server, the file is unreachable, not absent.
	rep, calls, _ = find(map[string]*host{
		"a": {down: true, files: []string{"ORB.SP3"}},
	}, time.Second, false, target("a", orb))
	check("only down: nothing asked", len(calls), 0)
	check("only down: not absent", rep.Absent(), false)
	check("only down: failure is ErrServerDown", len(rep.Failures) == 1 && errors.Is(rep.Failures[0], network.ErrServerDown), true)

	// Every server answered and none had it: absent.
	rep, _, _ = find(map[string]*host{
		"a": {notFound: true},
		"b": {files: []string{"OTHER.SP3"}},
	}, time.Second, false, target("a", orb), target("b", orb))
	check("absent", rep.Absent(), true)

	// A server that fails is reported, so the result reads as unreachable.
	rep, _, _ = find(map[string]*host{
		"a": {fail: errors.New("connection refused")},
	}, time.Second, false, target("a", orb))
	check("failure reported", len(rep.Failures) == 1 && !rep.Absent(), true)

	// Greedy: once a file is found, a server that has never answered is not
	// waited for. Two files: one on a fast server, one on a slow one.
	slowFile := `^CLK\.CLK$`
	scripted := func(answeredBefore bool) map[string]*host {
		return map[string]*host{
			"fast": {files: []string{"ORB.SP3"}},
			"slow": {delay: 500 * time.Millisecond, files: []string{"CLK.CLK"}, answered: answeredBefore},
		}
	}
	rep, _, took = find(scripted(false), -1, true, target("fast", orb), target("slow", slowFile))
	check("greedy: stops waiting on the silent server", took < 300*time.Millisecond, true)
	check("greedy: what it found", sources(rep.Results), []string{"fast:ORB.SP3"})
	check("greedy: the silent server is abandoned", len(rep.Failures) == 1 && errors.Is(rep.Failures[0], search.ErrAbandoned), true)

	rep, _, took = find(scripted(true), -1, true, target("fast", orb), target("slow", slowFile))
	check("greedy: a server that has answered before is waited for", len(rep.Results), 2)

	rep, _, took = find(scripted(false), -1, false, target("fast", orb), target("slow", slowFile))
	check("not greedy: waits for every server", took >= 500*time.Millisecond && len(rep.Results) == 2, true)

	// Sidecars beside products are not matched as products.
	rep, _, _ = find(map[string]*host{
		"a": {files: []string{"ORB.SP3", "ORB.SP3_prov.json"}},
	}, time.Second, false, target("a", `^ORB\.SP3.*$`))
	check("sidecar not a product", sources(rep.Results), []string{"a:ORB.SP3"})

	if failed > 0 {
		fmt.Printf("\n%d checks failed\n", failed)
		os.Exit(1)
	}
	fmt.Println("\nall checks passed")
}
