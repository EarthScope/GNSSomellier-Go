//go:build ignore

// local_storage checks how files get into local storage, with no network: a
// temporary directory served as a file server stands in for a center, and
// the real network.Manager and fetch.Fetcher download from it into another
// temporary directory. It covers where the layouts put a file
// (catalog.Home.Dir and Stored), and what provenance does: staging,
// verification, expansion, sidecars and eviction. It prints one line per
// check and exits 1 if any fails.
//
//	go run dev/local_storage.go
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/network"
	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/provenance"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/fetch"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
)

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

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

func main() {
	cat, err := defaults.Catalog()
	must(err)
	remote, err := os.MkdirTemp("", "gnssom-remote-")
	must(err)
	local, err := os.MkdirTemp("", "gnssom-local-")
	must(err)
	defer os.RemoveAll(remote)
	defer os.RemoveAll(local)

	net := network.New(network.Options{})
	defer net.Close()
	f := fetch.New(net, cat.Layouts(), 0)
	ctx := context.Background()
	srv := catalog.Server{ID: "fake", Name: "fake center", Protocol: catalog.File, Base: remote, MaxConns: 4}

	// put writes a file on the fake center and returns a result for it.
	put := func(product, dir, name string, data []byte, values map[string]string) search.Result {
		must(os.MkdirAll(filepath.Join(remote, dir), 0o755))
		must(os.WriteFile(filepath.Join(remote, dir, name), data, 0o644))
		return search.Result{Product: product, Source: "fake", Server: srv, Dir: dir, Filename: name, Size: int64(len(data)), Values: values}
	}

	// Where the layouts put files.
	orbitHome, ok := cat.Layouts().Home("ORBIT")
	check("ORBIT has a home", ok, true)
	day := map[string]string{"YYYY": "2025", "DDD": "015"}
	check("Home.Dir renders the collection directory", orbitHome.Dir(template.Values(day)), "2025/015/products")
	check("Home.Stored drops .gz when files are expanded", orbitHome.Stored("X.SP3.gz"), "X.SP3")
	posHome, _ := cat.Layouts().Home("JPL_GNSS_POS")
	check("Home.Stored keeps .gz when the collection keeps files compressed", posHome.Stored("X.pos.gz"), "X.pos.gz")

	// A gzipped product is downloaded, verified, expanded and recorded.
	payload := []byte("orbit payload\n")
	orbit := put("ORBIT", "pub/015", "COD0MGXFIN_20250150000_01D_05M_ORB.SP3.gz", gz(payload), day)
	want := filepath.Join(local, "2025/015/products/COD0MGXFIN_20250150000_01D_05M_ORB.SP3")
	out := f.One(ctx, orbit, local)
	check("first fetch", fmt.Sprint(out.Status, " ", out.Decompressed, " ", out.Err), "downloaded true <nil>")
	check("stored expanded at the layout's place", out.Path, want)
	got, _ := os.ReadFile(want)
	check("expanded content", string(got), string(payload))
	check("sidecar beside the expanded file", exists(want+provenance.SidecarSuffix), true)
	check("archive removed", exists(want+".gz"), false)
	check("archive's sidecar removed", exists(want+".gz"+provenance.SidecarSuffix), false)

	// Fetching again uses the file already there.
	out = f.One(ctx, orbit, local)
	check("second fetch", fmt.Sprint(out.Status, " ", out.Bytes, " ", out.Decompressed), "cached 0 true")

	// A copy that no longer matches its sidecar is evicted and fetched again.
	must(os.WriteFile(want, []byte("tampered\n"), 0o644))
	out = f.One(ctx, orbit, local)
	check("tampered copy", fmt.Sprint(out.Status, " ", out.Err), "evicted <nil>")
	got, _ = os.ReadFile(want)
	check("tampered copy replaced", string(got), string(payload))

	// A file with no sidecar is used: nothing contradicts it.
	must(os.Remove(want + provenance.SidecarSuffix))
	out = f.One(ctx, orbit, local)
	check("copy with no sidecar", out.Status, "cached")

	// A collection that keeps files compressed stores the archive itself.
	jpl := map[string]string{"TTT": "FIN", "YYYY": "2025"}
	pos := put("JPL_GNSS_POS", "jpl/2025", "2025-01-15.pos.gz", gz([]byte("pos\n")), jpl)
	out = f.One(ctx, pos, local)
	keptAt := filepath.Join(local, "GIPSYX_GNSS_Products/FIN/2025/2025-01-15.pos.gz")
	check("kept compressed", fmt.Sprint(out.Status, " ", out.Decompressed, " ", out.Path), "downloaded false "+keptAt)
	check("sidecar beside the archive", exists(keptAt+provenance.SidecarSuffix), true)

	// A declared checksum the file does not match leaves nothing behind.
	bad := put("ORBIT", "pub/016", "COD0MGXFIN_20250160000_01D_05M_ORB.SP3", []byte("x\n"), map[string]string{"YYYY": "2025", "DDD": "016"})
	bad.Checksum = "sha256:0000"
	out = f.One(ctx, bad, local)
	check("checksum mismatch fails", out.Status, "failed")
	check("nothing at the destination", exists(filepath.Join(local, "2025/016/products", bad.Filename)), false)

	// An empty file at the center is a partial upload and is not taken.
	empty := put("ORBIT", "pub/017", "COD0MGXFIN_20250170000_01D_05M_ORB.SP3", nil, map[string]string{"YYYY": "2025", "DDD": "017"})
	out = f.One(ctx, empty, local)
	check("empty remote file", out.Status, "skipped")

	// A file found in local storage itself is already where it belongs.
	there := search.Result{Product: "ORBIT", Source: "local",
		Server: catalog.Server{ID: "local", Protocol: catalog.File, Base: local, MaxConns: 4},
		Dir:    "2025/015/products", Filename: filepath.Base(want), Values: day}
	check("LocalPath", there.LocalPath(), want)
	out = f.One(ctx, there, local)
	check("local hit", fmt.Sprint(out.Status, " ", out.Path), "cached "+want)
	onServer := search.Result{Server: catalog.Server{Protocol: catalog.HTTPS, Host: "example.org"}, Dir: "a", Filename: "b"}
	check("a server's result has no LocalPath", onServer.LocalPath(), "")

	// Records beside products are not products.
	check("sidecars recognised", fmt.Sprint(provenance.IsSidecar("X.SP3_prov.json"), provenance.IsSidecar("X_lock.json"), provenance.IsSidecar("X.SP3")), "true true false")

	// Stage and Commit on their own: nothing is visible until Commit.
	dest := filepath.Join(local, "staged/file.txt")
	st, err := provenance.Stage(dest)
	must(err)
	st.Write([]byte("abc"))
	check("not visible before Commit", exists(dest), false)
	_, err = st.Commit(4, "", provenance.Record{Product: "X"})
	check("size mismatch refused", err != nil, true)
	st.Discard()
	check("still not visible", exists(dest), false)
	entries, _ := os.ReadDir(filepath.Dir(dest))
	check("no staging file left behind", len(entries), 0)

	if failed > 0 {
		fmt.Printf("\n%d checks failed\n", failed)
		os.Exit(1)
	}
	fmt.Println("\nall checks passed")
}
