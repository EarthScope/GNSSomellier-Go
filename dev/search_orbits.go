//go:build ignore

// search_orbits searches every center in the built-in specifications for
// ORBIT products on one date and prints what it finds. It is read-only and
// keeps no health record between runs.
//
//	go run dev/search_orbits.go                 # 2026-01-01
//	go run dev/search_orbits.go -date 2025-06-15
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/query"
)

func main() {
	date := flag.String("date", "2026-01-01", "UTC date, YYYY-MM-DD")
	timeout := flag.Duration("timeout", 3*time.Minute, "give up after this long")
	flag.Parse()
	day, err := time.ParseInLocation(time.DateOnly, *date, time.UTC)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	// Every default: the built-in specifications, no local cache directory.
	a, err := app.New(app.Options{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	q := a.Query().ForProduct("ORBIT").On(query.Date(day))
	targets, err := q.Targets()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	centers := map[string]bool{}
	for _, t := range targets {
		centers[t.Source] = true
	}
	fmt.Printf("ORBIT on %s: %d search targets across %d centers\n\n", day.Format(time.DateOnly), len(targets), len(centers))

	began := time.Now()
	rep, err := q.Search(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "search:", err)
		os.Exit(1)
	}
	elapsed := time.Since(began).Round(time.Millisecond)

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SOURCE\tCENTER\tQUALITY\tSAMPLING\tSIZE\tURI")
	for _, r := range rep.Results {
		size := "-"
		if r.Size >= 0 {
			size = fmt.Sprintf("%.1f KB", float64(r.Size)/1024)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			r.Source, r.AnalysisCenter(), r.Timeliness(), r.Values["SMP"], size, r.URI())
	}
	w.Flush()

	fmt.Printf("\n%d file(s) found, %d director%s listed, in %s\n",
		len(rep.Results), rep.Listed, map[bool]string{true: "y", false: "ies"}[rep.Listed == 1], elapsed)

	if len(rep.Failures) > 0 {
		fmt.Printf("\n%d director%s could not be searched:\n", len(rep.Failures), map[bool]string{true: "y", false: "ies"}[len(rep.Failures) == 1])
		for _, f := range rep.Failures {
			fmt.Printf("  %v\n", f)
		}
	}

	fmt.Println("\nservers contacted:")
	for _, s := range a.Network().Stats() {
		fmt.Printf("  %-40s listings=%d dials=%d dial_failures=%d down=%v\n", s.Addr, s.Listings, s.Dials, s.DialFailures, s.Down)
	}
}
