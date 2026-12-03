//go:build ignore

// gipsyx_dependency resolves a built-in GipsyX dependency for one day into a
// local cache, then asks the cache where the products are.
//
// Step 1 resolves the dependency: every product it lists is looked for in the
// cache first, and what is missing is downloaded from JPL.
//
// Step 2 asks the cache where each product is: the same dependency resolved
// with LocalOnly, then each path read by product name. No server is asked.
//
//	go run dev/gipsyx_dependency.go
//	go run dev/gipsyx_dependency.go -date 2025-06-01 -dependency gipsyx-rapid
//	go run dev/gipsyx_dependency.go -cache /some/other/dir
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
)

func main() {
	cache := flag.String("cache", "/Volumes/DunbarSSD/Project/SeafloorGeodesy/GNSSOM", "local cache root")
	date := flag.String("date", "2025-01-15", "UTC date, YYYY-MM-DD")
	name := flag.String("dependency", "gipsyx-final", "built-in dependency: gipsyx-final or gipsyx-rapid")
	timeout := flag.Duration("timeout", 10*time.Minute, "give up after this long")
	flag.Parse()

	day, err := time.ParseInLocation(time.DateOnly, *date, time.UTC)
	must(err)
	// A missing cache root is more likely an unmounted volume than a
	// directory to create.
	if _, err := os.Stat(*cache); err != nil {
		must(fmt.Errorf("cache root: %w", err))
	}

	// defaults.App has the GipsyX products in its catalog and the GipsyX
	// dependencies already added.
	a, err := defaults.App(app.Options{BaseDir: *cache})
	must(err)
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	fmt.Printf("cache root  %s\ndependency  %s\ndate        %s\n", a.BaseDir(), *name, day.Format(time.DateOnly))

	// ---- Step 1: resolve the dependency, downloading what is missing.
	fmt.Println("\nstep 1: resolve and download")
	began := time.Now()
	res, err := a.Dependency(*name).On(day).Resolve(ctx, resolve.Options{})
	elapsed := time.Since(began).Round(time.Millisecond)
	fmt.Printf("  elapsed time: %s\n", elapsed)
	printResolveResult(&res)

	if err != nil {
		fmt.Fprintf(os.Stderr, "\nnot complete:\n%v\n", err)
		os.Exit(1)
	}

	// ---- Step 2: ask the cache where each product is. Each file type is a
	// product of its own, so a path is asked for by product name. LocalOnly
	// looks in the cache alone and asks no server.
	fmt.Println("\nstep 2: query the cache for the product paths")

	began = time.Now()
	local, err := a.Dependency(*name).On(day).Resolve(ctx, resolve.Options{LocalOnly: true})
	elapsed = time.Since(began).Round(time.Millisecond)

	printResults(&local)

	if err != nil {
		fmt.Fprintf(os.Stderr, "\nnot complete:\n%v\n", err)
		os.Exit(1)
	}
}

// listingsSent counts the directory listings sent to servers so far, leaving
// out local directories.
func listingsSent(a *app.App) (n int64) {
	for _, s := range a.Network().Stats() {
		if !strings.HasPrefix(s.Addr, "file://") {
			n += s.Listings
		}
	}
	return n
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func printResults(local *resolve.Result) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "  PRODUCT\tQUALITY\tPATH")
	found := 0
	for _, it := range local.Items {
		product := string(it.Requirement.Product)
		path, ok := local.Path(product)
		if !ok {
			path = "(not in the cache)"
		} else {
			found++
		}
		fmt.Fprintf(w, "  %s\t%s\t%s\n", product, it.Values()["TTT"], path)
	}
	w.Flush()
	fmt.Printf("  %d of %d product(s) found in the cache\n", found, len(local.Items))
}

func printResolveResult(res *resolve.Result) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "  STATUS\tPRODUCT\tBYTES\tFROM")
	var bytes int64
	for _, it := range res.Items {
		from := it.URI()
		if it.Err != nil {
			from = it.Err.Error()
		}
		status := string(it.Status)
		if it.Fetch != nil {
			// What the download did: cached, downloaded or evicted, and
			// whether the file was expanded.
			status += " (" + string(it.Fetch.Status)
			if it.Fetch.Decompressed {
				status += ", expanded"
			}
			status += ")"
		}
		bytes += it.Bytes()
		fmt.Fprintf(w, "  %s\t%s\t%d\t%s\n", status, it.Requirement.Product, it.Bytes(), from)
	}
	w.Flush()
	fmt.Printf("  %d requirements, %.1f MB downloaded\n", len(res.Items), float64(bytes)/(1<<20))
}
