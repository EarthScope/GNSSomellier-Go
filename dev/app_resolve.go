//go:build ignore

// app_resolve exercises dependency resolution through pkg/app against JPL's
// HTTPS server, into a temporary directory. It downloads two files of about a
// kilobyte each.
//
//	go run dev/app_resolve.go    (from the repository root)
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/resolve"
	"github.com/EarthScope/GNSSomellier-Go/pkg/specifications"
)

// A small set: two of the JPL products, one of them twice over with a
// preference, and one optional product that no center serves.
const smallSet = `
name: dev-small
description: Two small JPL GipsyX products.
package: DEV
task: DEV
preferences:
  - parameter: TTT
    sorting: [FIN, RAP]
dependencies:
  - spec: JPL_GNSS
    constraints: {GNSSEXT: eo}
  - spec: JPL_GNSS
    constraints: {TTT: FIN, GNSSEXT: meta}
  - spec: JPL_GNSS
    required: false
    constraints: {TTT: ULT, GNSSEXT: eo}
`

func main() {
	base, err := os.MkdirTemp("", "gnssommelier-dev-")
	must(err)
	defer os.RemoveAll(base)
	specDir, err := os.MkdirTemp("", "gnssommelier-dev-specs-")
	must(err)
	defer os.RemoveAll(specDir)
	specPath := filepath.Join(specDir, "dev-small.yaml")
	must(os.WriteFile(specPath, []byte(smallSet), 0o644))

	// The built-in specs plus the GipsyX product tree. The dependency is not
	// part of the catalog: it is read from its YAML file and added to the App.
	src, err := app.DefaultSources()
	must(err)
	must(src.AddTreeFS(os.DirFS("dev/specs/gipsyx"), "gipsyx"))
	cat, err := catalog.Compile(src)
	must(err)

	a, err := app.NewFromCatalog(cat, app.Options{BaseDir: filepath.Join(base, "store")})
	must(err)
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	failed := false
	check := func(ok bool, format string, args ...any) {
		mark := "ok  "
		if !ok {
			mark, failed = "FAIL", true
		}
		fmt.Printf("  %s %s\n", mark, fmt.Sprintf(format, args...))
	}
	remoteListings := func() (n int64) {
		for _, s := range a.Network().Stats() {
			if !strings.HasPrefix(s.Addr, "file://") {
				n += s.Listings
			}
		}
		return n
	}
	show := func(res resolve.Result) {
		for _, it := range res.Items {
			where := it.URI
			if it.Err != nil {
				where = it.Err.Error()
			}
			fmt.Printf("       %-11s %-36s %s\n", it.Status, describe(it), where)
		}
	}

	small, err := specifications.LoadDependency(specPath)
	must(err)
	must(a.AddDependency(small))
	check(a.AddDependency(small) != nil, "adding the same dependency twice is an error")

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
	deps := a.Dependency("dev-small").On(query.Date(day))

	res, err := deps.Resolve(ctx, resolve.Options{LocalOnly: true})
	check(errors.Is(err, resolve.ErrNotLocal) && !res.Complete() && remoteListings() == 0,
		"LocalOnly on an empty directory: not complete, no server asked")

	res, err = deps.Resolve(ctx, resolve.Options{DryRun: true})
	check(err == nil && res.Complete() && len(res.Paths()) == 0, "DryRun: complete, nothing downloaded (err %v)", err)
	show(res)

	res, err = deps.Resolve(ctx, resolve.Options{})
	check(err == nil && res.Complete() && len(res.Paths()) == 2, "Resolve: complete with %d files (err %v)", len(res.Paths()), err)
	show(res)
	check(res.Items[0].Status == resolve.Fetched && res.Items[0].Values["TTT"] == "FIN",
		"the dependency with no TTT constraint took the preferred FIN: %s", res.Items[0].Values["TTT"])
	check(res.Items[2].Status == resolve.Missing && errors.Is(res.Items[2].Err, resolve.ErrMissing),
		"the optional product that does not exist is missing, and does not fail the set")
	for _, p := range res.Paths() {
		fi, err := os.Stat(p)
		check(err == nil && fi.Size() > 0 && strings.HasPrefix(p, base), "on disk: <base>%s", strings.TrimPrefix(p, base))
	}

	// Resolving again is the "is it already done?" check: nothing remote.
	before := remoteListings()
	again, err := deps.Resolve(ctx, resolve.Options{})
	check(err == nil && again.Items[0].Status == resolve.Local && again.Items[1].Status == resolve.Local &&
		again.Items[0].Path == res.Items[0].Path, "Resolve again: both found locally at the same paths (err %v)", err)
	check(remoteListings() == before, "no server was asked: %d new remote listings", remoteListings()-before)

	before = remoteListings()
	local, err := deps.Resolve(ctx, resolve.Options{LocalOnly: true})
	check(err == nil && local.Complete() && remoteListings() == before, "LocalOnly now: complete, no server asked (err %v)", err)
	if p, ok := local.Path("JPL_GNSS"); ok {
		fmt.Printf("       Path(\"JPL_GNSS\") = <base>%s\n", strings.TrimPrefix(p, base))
	}

	// A range, dry: one result per date.
	rng, err := a.Dependency("dev-small").OnRange(day, day.AddDate(0, 0, 2)).ResolveRange(ctx, resolve.Options{DryRun: true})
	check(err == nil && len(rng) == 3, "three-day range, dry run: %d results (err %v)", len(rng), err)

	_, err = a.Dependency("nope").On(query.Date(day)).Resolve(ctx, resolve.Options{})
	check(err != nil, "unknown dependency: %v", err)

	// A spec is not compiled, so a mistake in it is reported against the
	// dependency that makes it.
	bad := filepath.Join(specDir, "bad.yaml")
	must(os.WriteFile(bad, []byte("name: bad\ndependencies:\n  - spec: NO_SUCH_PRODUCT\n  - spec: JPL_GNSS\n    constraints: {TTX: FIN}\n"), 0o644))
	badDep, err := specifications.LoadDependency(bad)
	must(err)
	must(a.AddDependency(badDep))
	res, err = a.Dependency("bad").On(query.Date(day)).Resolve(ctx, resolve.Options{LocalOnly: true})
	check(err != nil && res.Items[0].Status == resolve.Failed && res.Items[1].Status == resolve.Failed, "unknown product and undeclared field each fail their requirement")
	show(res)
	_, err = a.Dependency("dev-small").Resolve(ctx, resolve.Options{})
	check(err != nil, "no date: %v", err)

	if failed {
		os.Exit(1)
	}
}

func describe(it resolve.Item) string {
	s := string(it.Requirement.Product)
	for _, k := range []string{"TTT", "GNSSEXT"} {
		if v := it.Requirement.Constraints[k]; v != "" {
			s += " " + k + "=" + string(v)
		}
	}
	return s
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
