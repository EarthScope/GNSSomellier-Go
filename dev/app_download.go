//go:build ignore

// app_download exercises the fluent query's Download and local-first search
// against a live server, into a temporary directory. It downloads one small
// file.
//
//	go run dev/app_download.go
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/fetch"
	"github.com/EarthScope/GNSSomellier-Go/pkg/provenance"
	"github.com/EarthScope/GNSSomellier-Go/pkg/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/search"
)

func main() {
	base, err := os.MkdirTemp("", "gnssommelier-dev-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer os.RemoveAll(base)

	a, err := app.New(app.Options{BaseDir: base})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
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

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
	// The earth-rotation file is the smallest of a center's daily products.
	q := a.Query().ForProduct("ERP").On(query.Date(day)).Sources("CDDIS").Where("AAA", "WUM").Where("TTT", "FIN")

	rep, err := q.Search(ctx, app.LocalOnly)
	check(err == nil && len(rep.Results) == 0 && remoteListings() == 0, "empty directory: nothing local, no server asked (err %v)", err)

	outs, rep, err := q.Limit(1).Download(ctx)
	check(err == nil && len(outs) == 1, "download: %d outcome(s) from %d result(s) (err %v)", len(outs), len(rep.Results), err)
	if len(outs) != 1 {
		os.Exit(1)
	}
	o := outs[0]
	check(o.Status == fetch.Downloaded && o.Err == nil, "status %s, %d bytes, decompressed=%v (err %v)", o.Status, o.Bytes, o.Decompressed, o.Err)
	rel := strings.TrimPrefix(o.Path, base)
	fi, statErr := os.Stat(o.Path)
	check(statErr == nil && fi.Size() > 0 && !strings.HasSuffix(o.Path, ".gz"), "stored at <base>%s (%d bytes)", rel, size(fi))
	v, verr := provenance.Verify(o.Path)
	check(verr == nil && v.Usable(), "provenance sidecar verifies (err %v)", verr)
	side, _ := provenance.ReadSidecar(o.Path)
	if side != nil {
		fmt.Printf("       source %s\n", side.URL)
	}

	// Now it is on disk: the same query finds it there and asks no server.
	before := remoteListings()
	rep, err = q.Search(ctx)
	check(err == nil && len(rep.Results) == 1 && rep.Results[0].Local() && firstSource(rep) == "local",
		"search again: %d result(s), found in %q (err %v)", len(rep.Results), firstSource(rep), err)
	check(remoteListings() == before, "no server was asked: %d new remote listings", remoteListings()-before)

	outs, _, err = q.Download(ctx)
	check(err == nil && len(outs) == 1 && outs[0].Status == fetch.Cached && outs[0].Path == o.Path,
		"download again: %s, same path (err %v)", status(outs), err)

	rep, err = q.Search(ctx, app.RemoteOnly)
	check(err == nil && len(rep.Results) >= 1 && !rep.Results[0].Local(), "RemoteOnly ignores the local copy: %d result(s) (err %v)", len(rep.Results), err)

	// An App without a directory cannot download.
	b, _ := app.New(app.Options{})
	defer b.Close()
	_, _, err = b.Query().ForProduct("ERP").On(query.Date(day)).Download(ctx)
	check(err != nil, "no BaseDir: %v", err)

	if failed {
		os.Exit(1)
	}
}

func size(fi os.FileInfo) int64 {
	if fi == nil {
		return 0
	}
	return fi.Size()
}

func firstSource(rep search.Report) string {
	if len(rep.Results) == 0 {
		return ""
	}
	return rep.Results[0].Source
}

func status(outs []fetch.Outcome) string {
	if len(outs) == 0 {
		return "none"
	}
	return string(outs[0].Status)
}
