package fetch_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/bundle"
	"github.com/EarthScope/GNSSomellier-Go/internal/discover"
	"github.com/EarthScope/GNSSomellier-Go/internal/fetch"
	"github.com/EarthScope/GNSSomellier-Go/internal/lockfile"
	"github.com/EarthScope/GNSSomellier-Go/internal/plan"
	"github.com/EarthScope/GNSSomellier-Go/internal/transport"
	"github.com/EarthScope/GNSSomellier-Go/internal/workspace"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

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
	pool    *transport.Pool
	ws      *workspace.Workspace
}

// nextRun returns a Fetcher with no memory of this one's fetches, as a later
// run would have. Within one run a Fetcher deliberately trusts what it has
// already fetched; the on-disk cache checks are what carry across runs.
func (r rig) nextRun() *fetch.Fetcher { return fetch.New(r.pool, r.ws, 0) }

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

	pool := transport.NewPool(transport.Options{MaxConns: 4, NoListingCache: true})
	t.Cleanup(func() { pool.Close() })

	p := plan.New(cat).WithLocals(ws)
	return rig{
		finder:  discover.New(p, discover.PoolLister(pool), discover.Options{}),
		fetcher: fetch.New(pool, ws, 0),
		source:  source,
		sink:    sink,
		pool:    pool,
		ws:      ws,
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
	rec, err := lockfile.ReadSidecar(want)
	if err != nil || rec == nil {
		t.Fatalf("no sidecar written: %v", err)
	}
	if rec.Name != "ORBIT" {
		t.Errorf("sidecar name = %q, want ORBIT", rec.Name)
	}
	if rec.Size == nil || *rec.Size != int64(len(payload)) {
		t.Errorf("sidecar size = %v, want %d", rec.Size, len(payload))
	}
	if v, err := lockfile.Verify(want); err != nil || v != lockfile.Verified {
		t.Errorf("Verify = %s (%v), want verified", v, err)
	}
}

func TestSecondFetchIsCached(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName: payload})
	found := r.find(t)

	if out := r.fetcher.One(context.Background(), found[0], "sink"); !out.OK() {
		t.Fatalf("first fetch failed: %v", out.Err)
	}
	out := r.nextRun().One(context.Background(), found[0], "sink")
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

	out := r.nextRun().One(context.Background(), found[0], "sink")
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
	if _, err := os.Stat(lockfile.SidecarPath(plain + ".gz")); !os.IsNotExist(err) {
		t.Error("archive sidecar was left behind")
	}
	// The expanded file must carry its own valid record.
	if v, err := lockfile.Verify(plain); err != nil || v != lockfile.Verified {
		t.Errorf("Verify = %s (%v), want verified", v, err)
	}
}

func TestAlreadyExpandedGzipIsCached(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName + ".gz": gzipped(payload)})
	found := r.find(t)

	if out := r.fetcher.One(context.Background(), found[0], "sink"); !out.OK() {
		t.Fatalf("first fetch failed: %v", out.Err)
	}
	out := r.nextRun().One(context.Background(), found[0], "sink")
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

// sourceBytes reports how many bytes the source host has served.
func (r rig) sourceBytes(t *testing.T) int64 {
	t.Helper()
	h, err := r.pool.Host(r.source)
	if err != nil {
		t.Fatal(err)
	}
	return h.Stats().Bytes
}

// Two dates in a backfill that need the same file (an ANTEX table, say) must
// transfer it once, and only one of them may report the transfer.
func TestConcurrentRequestsForOneFileShareATransfer(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName: payload})
	found := r.find(t)

	const n = 8
	outs := make([]fetch.Outcome, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { outs[i] = r.fetcher.One(context.Background(), found[0], "sink") })
	}
	wg.Wait()

	var downloaded int
	var bytes int64
	for _, o := range outs {
		if !o.OK() {
			t.Fatalf("outcome failed: %v", o.Err)
		}
		if o.Status == fetch.Downloaded {
			downloaded++
		}
		bytes += o.Bytes
	}
	if downloaded != 1 {
		t.Errorf("%d outcomes report the download, want exactly 1", downloaded)
	}
	if bytes != int64(len(payload)) {
		t.Errorf("outcomes sum to %d bytes, want %d (no double counting)", bytes, len(payload))
	}
	if got := r.sourceBytes(t); got != int64(len(payload)) {
		t.Errorf("source served %d bytes, want one transfer of %d", got, len(payload))
	}
}

func TestLaterRequestInARunDoesNotTouchTheSource(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName: payload})
	found := r.find(t)
	if o := r.fetcher.One(context.Background(), found[0], "sink"); o.Status != fetch.Downloaded {
		t.Fatalf("first: %s %v", o.Status, o.Err)
	}
	before := r.sourceBytes(t)
	for range 3 {
		if o := r.fetcher.One(context.Background(), found[0], "sink"); o.Status != fetch.Cached || o.Bytes != 0 {
			t.Errorf("repeat: status %s, %d bytes", o.Status, o.Bytes)
		}
	}
	if got := r.sourceBytes(t); got != before {
		t.Errorf("repeats transferred %d more bytes", got-before)
	}
}

// A failed fetch must not be remembered, or one transient error would make the
// file unobtainable for the rest of the run.
func TestFailureIsNotMemoized(t *testing.T) {
	r := setup(t, map[string][]byte{orbitName: payload})
	found := r.find(t)
	src := filepath.Join(r.source, relDir, orbitName)
	if err := os.Rename(src, src+".away"); err != nil {
		t.Fatal(err)
	}
	if o := r.fetcher.One(context.Background(), found[0], "sink"); o.OK() {
		t.Fatalf("fetch of a missing source succeeded: %s", o.Status)
	}
	if err := os.Rename(src+".away", src); err != nil {
		t.Fatal(err)
	}
	if o := r.fetcher.One(context.Background(), found[0], "sink"); o.Status != fetch.Downloaded {
		t.Errorf("after the source returned: %s %v", o.Status, o.Err)
	}
}

func TestStagingBudgetIsReleased(t *testing.T) {
	// A budget smaller than one file still admits it (weights are capped at
	// the budget), and must be released afterwards or the next fetch blocks.
	r := setup(t, map[string][]byte{
		"COD0OPSFIN_20250150000_01D_05M_ORB.SP3": payload,
		"WUM0MGXRAP_20250150000_01D_05M_ORB.SP3": payload,
		"GFZ0MGXRAP_20250150000_01D_05M_ORB.SP3": payload,
	})
	found := r.find(t)
	f := fetch.New(r.pool, r.ws, 4)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, res := range found {
		if o := f.One(ctx, res, "sink"); !o.OK() {
			t.Fatalf("%s: %s %v", res.Filename, o.Status, o.Err)
		}
	}
}
