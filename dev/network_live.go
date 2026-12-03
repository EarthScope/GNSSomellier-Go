//go:build ignore

// network_live exercises pkg/network against real servers, using the servers
// the built-in center specs declare. It is read-only.
//
//	go run dev/network_live.go            # every section
//	go run dev/network_live.go -only s3   # one of: centers, flood, dead, s3
//
// It lists a directory on an FTPS, an FTP and an HTTPS server, fetches the
// smallest file from each, floods one server with concurrent listings to show
// the declared connection limit holds, shows a dead server being marked down,
// and reads a public S3 bucket.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	pkgcatalog "github.com/EarthScope/GNSSomellier-Go/pkg/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/network"
)

// GPS week 2349 (2025-01-12 to 2025-01-18) is old enough to be final.
var cases = []struct {
	center, protocol, dir string
}{
	{"CDDIS", "ftps", "gnss/products/2349/"},
	{"IGS", "ftp", "pub/igs/products/2349/"},
	{"JPL", "https", "pub/JPL_GNSS_Products/Final/2025/"},
}

func main() {
	only := flag.String("only", "", "run one section: centers, flood, dead or s3")
	flag.Parse()
	run := func(section string) bool { return *only == "" || *only == section }

	cl, err := app.New(app.Options{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer cl.Close()
	net := cl.Network()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	failed := false
	check := func(ok bool, format string, args ...any) {
		mark := "ok  "
		if !ok {
			mark, failed = "FAIL", true
		}
		fmt.Printf("  %s %s\n", mark, fmt.Sprintf(format, args...))
	}

	for _, tc := range cases {
		if !run("centers") {
			break
		}
		srv, ok := server(cl, tc.center, tc.protocol)
		if !ok {
			fmt.Printf("%s: no %s server declared\n", tc.center, tc.protocol)
			failed = true
			continue
		}
		fmt.Printf("%s  %s  (max_connections %d)\n", tc.center, srv.URL(), srv.MaxConns)

		start := time.Now()
		entries, err := net.List(ctx, srv, tc.dir, "")
		check(err == nil && len(entries) > 0, "list %s: %d entries in %s (err %v)", tc.dir, len(entries), since(start), err)
		if err != nil || len(entries) == 0 {
			continue
		}

		start = time.Now()
		again, err := net.List(ctx, srv, tc.dir, "")
		check(err == nil && len(again) == len(entries) && time.Since(start) < 5*time.Millisecond,
			"same listing again is reused: %s", since(start))

		prefix := entries[len(entries)/2].Name[:3]
		matched, err := net.List(ctx, srv, tc.dir, prefix)
		check(err == nil && len(matched) > 0 && len(matched) <= len(entries),
			"prefix %q: %d of %d entries", prefix, len(matched), len(entries))

		f := smallest(entries)
		if f.Name == "" {
			// An HTTP index carries no sizes; take any file.
			for _, e := range entries {
				if !e.IsDir {
					f = e
					break
				}
			}
		}
		info, err := net.Stat(ctx, srv, tc.dir+f.Name)
		check(err == nil, "stat %s: %d bytes (err %v)", f.Name, info.Size, err)

		var buf bytes.Buffer
		start = time.Now()
		n, err := net.Fetch(ctx, srv, tc.dir+f.Name, &buf)
		check(err == nil && n > 0 && (info.Size < 0 || n == info.Size),
			"fetch %s: %d bytes in %s (err %v)", f.Name, n, since(start), err)

		_, err = net.List(ctx, srv, tc.dir+"no-such-directory/", "")
		check(errors.Is(err, network.ErrNotFound) || err == nil, "missing directory: %v", err)
	}

	// Flood one FTP server with distinct listings. Every call must succeed.
	// Connections are reused, so the number ever dialed shows the most that
	// were open at once: it must not exceed what the server declares.
	if srv, ok := server(cl, "CDDIS", "ftps"); ok && run("flood") {
		fmt.Printf("flood %s with 24 concurrent listings\n", srv.URL())
		var wg sync.WaitGroup
		var mu sync.Mutex
		errs := 0
		start := time.Now()
		for i := range 24 {
			wg.Go(func() {
				dir := fmt.Sprintf("gnss/products/%d/", 2325+i)
				if _, err := net.List(ctx, srv, dir, ""); err != nil {
					mu.Lock()
					errs++
					fmt.Printf("       %s: %v\n", dir, err)
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		check(errs == 0, "24 listings in %s, %d failed", since(start), errs)
		for _, s := range net.Stats() {
			if s.Addr == srv.URL() {
				check(s.Dials <= int64(srv.MaxConns), "dials %d <= max_connections %d (waited %s in all)",
					s.Dials, srv.MaxConns, s.Wait.Round(time.Millisecond))
			}
		}
	}

	// A port nothing listens on: two failures mark it down, and the third
	// call is refused without dialing.
	dead := pkgcatalog.Server{Protocol: pkgcatalog.FTP, Host: "127.0.0.1:1", MaxConns: 2}
	fmt.Printf("dead server %s\n", dead.URL())
	for i := 1; i <= 3 && run("dead"); i++ {
		_, err := net.List(ctx, dead, fmt.Sprintf("dir%d/", i), "")
		want := i <= 2 != errors.Is(err, network.ErrServerDown)
		check(err != nil && want, "listing %d: down=%v err=%v", i, net.Down(dead), err)
	}

	// NOAA's CORS archive is a public bucket. No center spec declares a bucket
	// yet, so this server is written out by hand.
	if run("s3") {
		s3 := pkgcatalog.Server{Protocol: pkgcatalog.S3, Host: "noaa-cors-pds", Query: "region=us-east-1", MaxConns: 4}
		dir := "rinex/2025/001/"
		fmt.Printf("bucket %s\n", s3.URL())
		start := time.Now()
		stations, err := net.List(ctx, s3, dir, "")
		check(err == nil && len(stations) > 0, "list %s: %d entries in %s (err %v)", dir, len(stations), since(start), err)
		if len(stations) > 0 {
			prefix := stations[0].Name[:2]
			start = time.Now()
			matched, err := net.List(ctx, s3, dir, prefix)
			check(err == nil && len(matched) > 0 && len(matched) < len(stations),
				"prefix %q filtered by the bucket: %d of %d entries in %s (err %v)", prefix, len(matched), len(stations), since(start), err)

			station := stations[0]
			for _, e := range stations {
				if e.IsDir {
					station = e
					break
				}
			}
			sub := dir + station.Name + "/"
			files, err := net.List(ctx, s3, sub, "")
			check(err == nil && len(files) > 0, "list %s: %d entries (err %v)", sub, len(files), err)
			if f := smallest(files); f.Name != "" {
				info, err := net.Stat(ctx, s3, sub+f.Name)
				check(err == nil && info.Size == f.Size, "stat %s: %d bytes (err %v)", f.Name, info.Size, err)
				var buf bytes.Buffer
				n, err := net.Fetch(ctx, s3, sub+f.Name, &buf)
				check(err == nil && n == f.Size, "fetch %s: %d bytes (err %v)", f.Name, n, err)
			}
			_, err = net.Stat(ctx, s3, sub+"no-such-file")
			check(errors.Is(err, network.ErrNotFound), "missing file: %v", err)
		}
	}

	fmt.Println("stats")
	for _, s := range net.Stats() {
		fmt.Printf("  %-40s dials=%d dial_failures=%d listings=%d retries=%d stalls=%d aborts=%d bytes=%d wait=%s down=%v\n",
			s.Addr, s.Dials, s.DialFailures, s.Listings, s.Retries, s.Stalls, s.Aborts, s.Bytes,
			s.Wait.Round(time.Millisecond), s.Down)
	}
	if failed {
		os.Exit(1)
	}
}

// server returns the center's first server with the given protocol.
func server(cl *app.App, center, protocol string) (pkgcatalog.Server, bool) {
	c, ok := cl.Catalog().Center(center)
	if !ok {
		return pkgcatalog.Server{}, false
	}
	for _, s := range c.Servers() {
		if s.Protocol.String() == protocol {
			return s, true
		}
	}
	return pkgcatalog.Server{}, false
}

// smallest returns the smallest non-empty file in a listing, or a zero Entry.
func smallest(entries []network.Entry) network.Entry {
	var files []network.Entry
	for _, e := range entries {
		if !e.IsDir && e.Size > 0 {
			files = append(files, e)
		}
	}
	if len(files) == 0 {
		return network.Entry{}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Size < files[j].Size })
	return files[0]
}

func since(t time.Time) time.Duration { return time.Since(t).Round(time.Millisecond) }
