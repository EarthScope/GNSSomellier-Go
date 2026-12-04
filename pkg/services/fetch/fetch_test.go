package fetch_test

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/network"
	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/provenance"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults/specs"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/fetch"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// rig is a fake center (a temporary directory served as a file server) and a
// local storage directory, with a real network manager and fetcher between
// them. Nothing touches the network.
type rig struct {
	remote, local string
	srv           catalog.Server
	f             *fetch.Fetcher
}

func newRig(t *testing.T) *rig {
	t.Helper()
	var src catalog.Sources
	if err := src.AddTreeFS(specs.FS, "embedded"); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	net := network.New(network.Options{})
	t.Cleanup(func() { net.Close() })
	remote := t.TempDir()
	return &rig{
		remote: remote,
		local:  t.TempDir(),
		srv:    catalog.Server{ID: "fake", Name: "fake center", Protocol: catalog.File, Base: remote, MaxConns: 4},
		f:      fetch.New(net, cat.Layouts(), 0),
	}
}

// put writes a file on the fake center and returns the result a search
// would have found for it.
func (r *rig) put(t *testing.T, product, dir, name string, data []byte, values map[string]string) search.Result {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(r.remote, dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.remote, dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return search.Result{Product: product, Source: "fake", Server: r.srv, Dir: dir, Filename: name, Size: int64(len(data)), Values: values}
}

func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

var day = map[string]string{"YYYY": "2025", "DDD": "015"}

const orbitName = "COD0MGXFIN_20250150000_01D_05M_ORB.SP3"

func TestAGzippedProductIsExpandedAtItsLayoutsPlace(t *testing.T) {
	r := newRig(t)
	payload := []byte("orbit payload\n")
	orbit := r.put(t, "ORBIT", "pub/015", orbitName+".gz", gz(payload), day)
	want := filepath.Join(r.local, "2025/015/products", orbitName)

	out := r.f.One(t.Context(), orbit, r.local)
	if out.Status != fetch.Downloaded || !out.Decompressed || out.Err != nil {
		t.Fatalf("first fetch = %s decompressed=%v err=%v", out.Status, out.Decompressed, out.Err)
	}
	if out.Path != want {
		t.Errorf("Path = %s, want %s", out.Path, want)
	}
	if got, _ := os.ReadFile(want); !bytes.Equal(got, payload) {
		t.Errorf("content = %q", got)
	}
	if !exists(want + provenance.SidecarSuffix) {
		t.Error("no sidecar beside the expanded file")
	}
	if exists(want+".gz") || exists(want+".gz"+provenance.SidecarSuffix) {
		t.Error("the archive or its sidecar was kept")
	}

	again := r.f.One(t.Context(), orbit, r.local)
	if again.Status != fetch.Cached || again.Bytes != 0 || !again.Decompressed {
		t.Errorf("second fetch = %s bytes=%d decompressed=%v, want cached with nothing transferred", again.Status, again.Bytes, again.Decompressed)
	}
}

func TestATamperedCopyIsEvictedAndReplaced(t *testing.T) {
	r := newRig(t)
	payload := []byte("orbit payload\n")
	orbit := r.put(t, "ORBIT", "pub/015", orbitName+".gz", gz(payload), day)
	want := filepath.Join(r.local, "2025/015/products", orbitName)
	r.f.One(t.Context(), orbit, r.local)

	os.WriteFile(want, []byte("tampered\n"), 0o644)
	out := r.f.One(t.Context(), orbit, r.local)
	if out.Status != fetch.Evicted || out.Err != nil {
		t.Errorf("fetch after tampering = %s err=%v, want evicted", out.Status, out.Err)
	}
	if got, _ := os.ReadFile(want); !bytes.Equal(got, payload) {
		t.Errorf("content = %q, want the original", got)
	}
}

func TestACopyWithNoSidecarIsUsed(t *testing.T) {
	r := newRig(t)
	orbit := r.put(t, "ORBIT", "pub/015", orbitName+".gz", gz([]byte("x\n")), day)
	want := filepath.Join(r.local, "2025/015/products", orbitName)
	os.MkdirAll(filepath.Dir(want), 0o755)
	os.WriteFile(want, []byte("predates sidecars\n"), 0o644)

	if out := r.f.One(t.Context(), orbit, r.local); out.Status != fetch.Cached {
		t.Errorf("status = %s, want cached", out.Status)
	}
}

func TestACollectionThatKeepsFilesCompressedStoresTheArchive(t *testing.T) {
	r := newRig(t)
	pos := r.put(t, "JPL_GNSS_POS", "jpl/2025", "2025-01-15.pos.gz", gz([]byte("pos\n")),
		map[string]string{"TTT": "FIN", "YYYY": "2025"})
	want := filepath.Join(r.local, "GIPSYX_GNSS_Products/FIN/2025/2025-01-15.pos.gz")

	out := r.f.One(t.Context(), pos, r.local)
	if out.Status != fetch.Downloaded || out.Decompressed || out.Path != want {
		t.Errorf("fetch = %s decompressed=%v path=%s, want downloaded to %s, still compressed", out.Status, out.Decompressed, out.Path, want)
	}
	if !exists(want + provenance.SidecarSuffix) {
		t.Error("no sidecar beside the archive")
	}
}

func TestADeclaredChecksumThatDoesNotMatchLeavesNothing(t *testing.T) {
	r := newRig(t)
	bad := r.put(t, "ORBIT", "pub/016", "COD0MGXFIN_20250160000_01D_05M_ORB.SP3", []byte("x\n"),
		map[string]string{"YYYY": "2025", "DDD": "016"})
	bad.Checksum = "sha256:0000"

	if out := r.f.One(t.Context(), bad, r.local); out.Status != fetch.Failed {
		t.Errorf("status = %s, want failed", out.Status)
	}
	if exists(filepath.Join(r.local, "2025/016/products", bad.Filename)) {
		t.Error("a file that failed its checksum is in local storage")
	}
}

func TestAnEmptyRemoteFileIsSkipped(t *testing.T) {
	r := newRig(t)
	empty := r.put(t, "ORBIT", "pub/017", "COD0MGXFIN_20250170000_01D_05M_ORB.SP3", nil,
		map[string]string{"YYYY": "2025", "DDD": "017"})

	if out := r.f.One(t.Context(), empty, r.local); out.Status != fetch.Skipped {
		t.Errorf("status = %s, want skipped (a partial upload at the center)", out.Status)
	}
}

func TestAFileAlreadyInLocalStorageIsUsedWhereItIs(t *testing.T) {
	r := newRig(t)
	path := filepath.Join(r.local, "2025/015/products", orbitName)
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("x\n"), 0o644)
	there := search.Result{Product: "ORBIT", Source: "local",
		Server: catalog.Server{ID: "local", Protocol: catalog.File, Base: r.local, MaxConns: 4},
		Dir:    "2025/015/products", Filename: orbitName, Values: day}

	out := r.f.One(t.Context(), there, r.local)
	if out.Status != fetch.Cached || out.Path != path {
		t.Errorf("fetch = %s %s, want cached at %s", out.Status, out.Path, path)
	}
}

func TestAProductNoLayoutStoresFails(t *testing.T) {
	r := newRig(t)
	res := r.put(t, "NOT_STORED", "x", "f", []byte("x"), nil)
	if out := r.f.One(t.Context(), res, r.local); out.Status != fetch.Failed || out.Err == nil {
		t.Errorf("fetch = %s err=%v, want failed", out.Status, out.Err)
	}
}

func TestAllKeepsInputOrderAndTransfersAFileOnce(t *testing.T) {
	r := newRig(t)
	orbit := r.put(t, "ORBIT", "pub/015", orbitName+".gz", gz([]byte("orbit\n")), day)
	outs, err := r.f.All(t.Context(), []search.Result{orbit, orbit, orbit}, r.local)
	if err != nil {
		t.Fatal(err)
	}
	downloaded := 0
	for _, o := range outs {
		if !o.OK() {
			t.Errorf("outcome %s err=%v", o.Status, o.Err)
		}
		if o.Status == fetch.Downloaded {
			downloaded++
		}
	}
	if downloaded != 1 {
		t.Errorf("%d transfers for one file, want 1", downloaded)
	}
}
