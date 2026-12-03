//go:build ignore

// pride_dependency resolves a built-in PRIDE-PPPAR dependency for one day and
// prints where each product comes from. Nothing is downloaded.
//
//	go run dev/pride_dependency.go                                  # real-time, today
//	go run dev/pride_dependency.go -date 2026-01-01 -name pride-pppar-final
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
)

func main() {
	date := flag.String("date", time.Now().UTC().Format(time.DateOnly), "UTC date, YYYY-MM-DD")
	name := flag.String("name", "pride-pppar-realtime", "pride-pppar-final, pride-pppar or pride-pppar-realtime")
	flag.Parse()

	day, err := time.ParseInLocation(time.DateOnly, *date, time.UTC)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	a, err := defaults.App(app.Options{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer a.Close()

	res, err := a.Dependency(*name).On(day).Resolve(context.Background(), resolve.Options{DryRun: true})

	fmt.Printf("%s on %s\n", *name, *date)
	for _, it := range res.Items {
		where := it.URI()
		if it.Err != nil {
			where = it.Err.Error()
		}
		fmt.Printf("  %-11s %-10s %s\n", it.Status, it.Requirement.Product, where)
	}
	for _, b := range res.Bundles {
		switch {
		case !b.Family.IsZero():
			fmt.Printf("  bundle %s: family %s (%s)\n", b.Name, b.Family, strings.Join(b.Family.Fields, "/"))
		case !b.Closest.IsZero():
			fmt.Printf("  bundle %s: no whole family; closest %s lacks %s\n", b.Name, b.Closest, strings.Join(b.Lacks, ", "))
		default:
			fmt.Printf("  bundle %s: no family\n", b.Name)
		}
	}
	if err != nil {
		fmt.Println("not complete")
		os.Exit(1)
	}
	fmt.Println("complete")
}
