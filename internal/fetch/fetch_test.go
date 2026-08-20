package fetch_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EarthScope/gnssommelier/internal/bundle"
	"github.com/EarthScope/gnssommelier/internal/discover"
	"github.com/EarthScope/gnssommelier/internal/fetch"
	"github.com/EarthScope/gnssommelier/internal/lock"
	"github.com/EarthScope/gnssommelier/internal/plan"
	"github.com/EarthScope/gnssommelier/internal/transport"
	"github.com/EarthScope/gnssommelier/internal/workspace"
)

var day = time.Date(2025, time.January, 15, 0, 0, 0, 0, time.UTC)

const (
	orbitName = "COD0OPSFIN_20250150000_01D_05M_ORB.SP3"
	relDir    = "2025/015/products"
)

var payload = []byte("#cSP3 fake orbit payload for testing\nEOF\n")

// rig wires a source root (standing in for a center, reached through the file
// driver) and a separate sink root to download into. Using the real transport
// and fetch paths against local files keeps the test hermetic while still
// exercising staging, verification, sidecar writing and decompression.
type rig struct {
	finder  *discover.Finder
	fetcher *fetch.Fetcher
	source  string
	sink    string
}

func setup(t testing.TB, files map[string][]byte) rig {
	t.Helper()

	cat, specs, err := bundle.Catalog()
	if err != nil {
		t.Fatalf("build catalog: %v", err)
	}

	base := t.TempDir()
	source := filepath.Join(base, "source")
	sink := filepath.Join(base, "sink")
	for _, d := range []string{source, sink} {
		if err := os.MkdirAll(filepath.Join(d, relDir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(source, relDir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	ws := workspace.New()
	if err := ws.Register("source", source, specs.Local, cat); err != nil {
		t.Fatal(err)
	}
	if err := ws.Register("sink", sink, specs.Local, cat); err != nil {
		t.Fatal(err)
	}

	pool := transport.NewPool(transport.Options{PerHost: 4, Total: 16, CacheTTL: -1})
	t.Cleanup(func() { pool.Close() })

	p := plan.New(cat).WithLocals(ws)
	return rig{
		finder:  discover.New(p, pool),
		fetcher: fetch.New(pool, ws),
		source:  source,
		sink:    sink,
	}
}

// find locates products in the source root only.
func (r rig) find(t testing.TB) []discover.Result {
	t.Helper()
	rep, err := r.finder.Search(context.Background(), discover.Query{
		Request: plan.Request{
			Product: "ORBIT", Date: day,
			SkipRemote: true,
			Locals:     []string{"source"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Failures) != 0 {
		t.Fatalf("search failures: %v", rep.Failures)
	}
	return rep.Results
}

func gzipped(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

func TestDownloadWritesVerifiedFileAndSidecar(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName: payload})
	found := r.find(t)
	if len(found) != 1 {
		t.Fatalf("want 1 result, got %d", len(found))
	}

	out := r.fetcher.One(context.Background(), found[0], "sink")
	if !out.OK() {
		t.Fatalf("fetch failed: status=%s err=%v", out.Status, out.Err)
	}
	if out.Status != fetch.Downloaded {
		t.Errorf("status = %s, want downloaded", out.Status)
	}

	want := filepath.Join(r.sink, relDir, orbitName)
	if out.Path != want {
		t.Errorf("path = %s, want %s", out.Path, want)
	}
	got, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Error("downloaded content does not match source")
	}

	// The sidecar must record a hash that validates.
	rec, err := lock.ReadSidecar(want)
	if err != nil || rec == nil {
		t.Fatalf("no sidecar written: %v", err)
	}
	if rec.Name != "ORBIT" {
		t.Errorf("sidecar name = %q, want ORBIT", rec.Name)
	}
	if rec.Size == nil || *rec.Size != int64(len(payload)) {
		t.Errorf("sidecar size = %v, want %d", rec.Size, len(payload))
	}
	if v, err := lock.Verify(want); err != nil || v != lock.Verified {
		t.Errorf("Verify = %s (%v), want verified", v, err)
	}
}

func TestSecondFetchIsCached(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName: payload})
	found := r.find(t)

	if out := r.fetcher.One(context.Background(), found[0], "sink"); !out.OK() {
		t.Fatalf("first fetch failed: %v", out.Err)
	}
	out := r.fetcher.One(context.Background(), found[0], "sink")
	if out.Status != fetch.Cached {
		t.Errorf("status = %s, want cached", out.Status)
	}
	if out.Bytes != 0 {
		t.Errorf("cached fetch transferred %d bytes", out.Bytes)
	}
}

// A cached file whose bytes no longer match its recorded hash must be replaced,
// not trusted.
func TestCorruptCacheIsEvicted(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName: payload})
	found := r.find(t)

	first := r.fetcher.One(context.Background(), found[0], "sink")
	if !first.OK() {
		t.Fatalf("first fetch failed: %v", first.Err)
	}
	if err := os.WriteFile(first.Path, []byte("corrupted"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := r.fetcher.One(context.Background(), found[0], "sink")
	if out.Status != fetch.Evicted {
		t.Errorf("status = %s, want evicted", out.Status)
	}
	got, err := os.ReadFile(out.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Error("corrupt cache was not replaced with the real payload")
	}
}

func TestGzipIsExpandedAndArchiveDropped(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName + ".gz": gzipped(payload)})
	found := r.find(t)
	if len(found) != 1 {
		t.Fatalf("want 1 result, got %d", len(found))
	}

	out := r.fetcher.One(context.Background(), found[0], "sink")
	if !out.OK() {
		t.Fatalf("fetch failed: %v", out.Err)
	}
	if !out.Decompressed {
		t.Error("gzip source was not expanded")
	}

	plain := filepath.Join(r.sink, relDir, orbitName)
	if out.Path != plain {
		t.Errorf("path = %s, want %s", out.Path, plain)
	}
	got, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Error("expanded content does not match")
	}
	// The archive and its sidecar must not linger.
	if _, err := os.Stat(plain + ".gz"); !os.IsNotExist(err) {
		t.Error("gzip archive was left behind")
	}
	if _, err := os.Stat(lock.SidecarPath(plain + ".gz")); !os.IsNotExist(err) {
		t.Error("archive sidecar was left behind")
	}
	// The expanded file must carry its own valid record.
	if v, err := lock.Verify(plain); err != nil || v != lock.Verified {
		t.Errorf("Verify = %s (%v), want verified", v, err)
	}
}

func TestAlreadyExpandedGzipIsCached(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName + ".gz": gzipped(payload)})
	found := r.find(t)

	if out := r.fetcher.One(context.Background(), found[0], "sink"); !out.OK() {
		t.Fatalf("first fetch failed: %v", out.Err)
	}
	out := r.fetcher.One(context.Background(), found[0], "sink")
	if out.Status != fetch.Cached {
		t.Errorf("status = %s, want cached", out.Status)
	}
	if !out.Decompressed {
		t.Error("cached expansion should still report Decompressed")
	}
}

// A truncated transfer must never appear at the destination path.
func TestEmptySourceIsSkippedNotCached(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName: {}})
	found := r.find(t)
	if len(found) != 1 {
		t.Fatalf("want 1 result, got %d", len(found))
	}

	out := r.fetcher.One(context.Background(), found[0], "sink")
	if out.Status != fetch.Skipped {
		t.Errorf("status = %s, want skipped (err=%v)", out.Status, out.Err)
	}
	if _, err := os.Stat(filepath.Join(r.sink, relDir, orbitName)); !os.IsNotExist(err) {
		t.Error("an empty remote file was written to the sink")
	}
}

func TestNoStagingFilesLeftBehind(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName: payload})
	found := r.find(t)
	if out := r.fetcher.One(context.Background(), found[0], "sink"); !out.OK() {
		t.Fatalf("fetch failed: %v", out.Err)
	}
	entries, err := os.ReadDir(filepath.Join(r.sink, relDir))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name()[0] == '.' {
			t.Errorf("staging file left behind: %s", e.Name())
		}
	}
}

func TestUnknownSinkIsAnError(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName: payload})
	found := r.find(t)
	out := r.fetcher.One(context.Background(), found[0], "nowhere")
	if out.Status != fetch.Failed || out.Err == nil {
		t.Errorf("want a failure for an unknown sink, got %s", out.Status)
	}
}

func TestAllPreservesOrder(t *testing.T) {
	names := map[string][]byte{
		"COD0OPSFIN_20250150000_01D_05M_ORB.SP3": payload,
		"WUM0MGXRAP_20250150000_01D_05M_ORB.SP3": payload,
		"GFZ0MGXRAP_20250150000_01D_05M_ORB.SP3": payload,
	}
	r := setup(t, names)
	found := r.find(t)
	if len(found) != 3 {
		t.Fatalf("want 3 results, got %d", len(found))
	}

	outs, err := r.fetcher.All(context.Background(), found, "sink")
	if err != nil {
		t.Fatal(err)
	}
	if len(outs) != len(found) {
		t.Fatalf("want %d outcomes, got %d", len(found), len(outs))
	}
	for i := range outs {
		if !outs[i].OK() {
			t.Errorf("outcome %d failed: %v", i, outs[i].Err)
		}
		if outs[i].Result.Filename != found[i].Filename {
			t.Errorf("outcome %d is for %s, want %s",
				i, outs[i].Result.Filename, found[i].Filename)
		}
	}
}
