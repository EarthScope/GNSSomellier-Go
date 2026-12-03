//go:build ignore

// app_search runs the fluent query in pkg/app against live servers. It is
// read-only.
//
//	go run dev/app_search.go
//
// Plain FTP is unreachable from some networks, so the queries name centers
// served over FTPS and HTTPS.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/resolve"
)

func main() {
	a, err := app.New(app.Options{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
	failed := false
	check := func(ok bool, format string, args ...any) {
		mark := "ok  "
		if !ok {
			mark, failed = "FAIL", true
		}
		fmt.Printf("  %s %s\n", mark, fmt.Sprintf(format, args...))
	}

	// One day, final orbits, two centers, best first.
	orbits := a.Query().ForProduct("ORBIT").Sources("CDDIS", "BKG").Prefer("TTT", "FIN", "RAP", "ULT").Prefer("AAA", "COD", "IGS")
	q := orbits.On(query.Date(day)).Where("TTT", "FIN")
	targets, err := q.Targets()
	check(err == nil && len(targets) > 0, "planned %d targets (err %v)", len(targets), err)

	start := time.Now()
	rep, err := q.Search(ctx)
	check(err == nil && len(rep.Results) > 0, "found %d files in %s, %d directories listed, %d failures (err %v)",
		len(rep.Results), time.Since(start).Round(time.Millisecond), rep.Listed, len(rep.Failures), err)
	for i, r := range rep.Results {
		if i < 5 {
			fmt.Printf("       %-6s %s  %s\n", r.Source, r.Timeliness(), r.URI())
		}
	}
	for _, f := range rep.Failures {
		fmt.Printf("       failure: %v\n", f)
	}
	if len(rep.Results) > 0 {
		check(rep.Results[0].AnalysisCenter() == "COD", "first result is the preferred analysis center: %s", rep.Results[0].AnalysisCenter())
	}

	// A partly built query is reused for a range; nothing is listed twice.
	before := listings(a)
	week, err := orbits.Where("TTT", "FIN").Where("AAA", "COD").OnRange(day, day.AddDate(0, 0, 2)).Search(ctx)
	check(err == nil && len(week.Results) >= 3, "three-day range for COD finals: %d files, %d new listings sent (err %v)",
		len(week.Results), listings(a)-before, err)
	for _, r := range week.Results {
		fmt.Printf("       %-6s %s\n", r.Source, r.Filename)
	}

	// On takes named arguments only; Quality is TTT under a readable name.
	byName, err1 := a.Query().ForProduct("ORBIT").Sources("CDDIS").On(query.Date(day)).On(query.Quality("final")).Targets()
	byCode, err2 := a.Query().ForProduct("ORBIT").Sources("CDDIS").On(query.Date(day), query.Quality("FIN")).Targets()
	byWhere, err3 := a.Query().ForProduct("ORBIT").Sources("CDDIS").On(query.Date(day)).Where("TTT", "FIN").Targets()
	allFinal := len(byName) > 0
	for _, t := range byName {
		allFinal = allFinal && t.Values.Get("TTT") == "FIN"
	}
	check(err1 == nil && err2 == nil && err3 == nil && allFinal && len(byName) == len(byCode) && len(byName) == len(byWhere),
		"Quality(\"final\"), Quality(\"FIN\") and Where(\"TTT\", \"FIN\") plan the same %d targets, all FIN", len(byName))
	_, err = a.Query().ForProduct("ORBIT").On(query.Date(day), query.Quality("best")).Search(ctx)
	check(err != nil, "unknown quality: %v", err)
	_, err = a.Dependency("x").On(query.Date(day), query.Quality("FINAL")).Resolve(ctx, resolve.Options{})
	check(err != nil, "quality or unknown name on a dependency: %v", err)

	// Mistakes are errors, not empty results.
	_, err = a.Query().On(query.Date(day)).Search(ctx)
	check(err != nil, "no product: %v", err)
	_, err = a.Query().ForProduct("ORBIT").Search(ctx)
	check(err != nil, "no date: %v", err)
	_, err = a.Query().ForProduct("ORBIT").On(query.Date(day)).Sources("NOPE").Search(ctx)
	check(err != nil, "unknown center: %v", err)
	_, err = a.Query().ForProduct("ORBIT").OnRange(day, day.AddDate(0, 0, -1)).Search(ctx)
	check(err != nil, "backwards range: %v", err)

	if failed {
		os.Exit(1)
	}
}

// listings is how many directory listings the app has sent to servers.
func listings(a *app.App) int64 {
	var n int64
	for _, s := range a.Network().Stats() {
		n += s.Listings
	}
	return n
}
