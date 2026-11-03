package discover_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/bundle"
	"github.com/EarthScope/GNSSomellier-Go/internal/discover"
	"github.com/EarthScope/GNSSomellier-Go/internal/plan"
	"github.com/EarthScope/GNSSomellier-Go/internal/transport"
	"github.com/EarthScope/GNSSomellier-Go/internal/workspace"
)

var day = time.Date(2025, time.January, 15, 0, 0, 0, 0, time.UTC)

// realFiles are genuine IGS long-filename products for 2025-015, laid out the
// way the bundled local_config spec says they should be. Exercising the whole
// stack against the local driver keeps these tests hermetic — no center is
// contacted — while still proving that spec resolution, planning, listing and
// matching agree end to end.
var realFiles = map[string][]string{
	"2025/015/products": {
		"COD0OPSFIN_20250150000_01D_05M_ORB.SP3",
		"COD0OPSFIN_20250150000_01D_30S_CLK.CLK",
		"WUM0MGXRAP_20250150000_01D_05M_ORB.SP3",
		"WUM0MGXRAP_20250150000_01D_30S_CLK.CLK",
		"GFZ0MGXRAP_20250150000_01D_05M_ORB.SP3",
		// Sidecars the downloader writes must never come back as products.
		"COD0OPSFIN_20250150000_01D_05M_ORB.SP3_lock.json",
		"WUM0MGXRAP_20250150000_01D_05M_ORB.SP3.lock",
		// An unrelated file must not match any product template.
		"README.txt",
	},
	"2025/015/common": {
		"COD0OPSFIN_20250150000_01D_01H_GIM.INX",
	},
}

// fixture builds a temporary workspace populated with realFiles and returns a
// Finder wired to it.
func fixture(t testing.TB) (*discover.Finder, string) {
	t.Helper()
	return fixtureWith(t, discover.Options{})
}

// fixtureWith is fixture with the given Options.
func fixtureWith(t testing.TB, o discover.Options) (*discover.Finder, string) {
	t.Helper()

	cat, specs, err := bundle.Catalog()
	if err != nil {
		t.Fatalf("build catalog: %v", err)
	}

	root := t.TempDir()
	for dir, names := range realFiles {
		full := filepath.Join(root, dir)
		if err := os.MkdirAll(full, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			// Non-empty so a zero-length file is never mistaken for a valid one.
			if err := os.WriteFile(filepath.Join(full, n), []byte("payload\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	ws := workspace.New()
	if err := ws.Register("local", root, specs.Local, cat); err != nil {
		t.Fatalf("register workspace: %v", err)
	}

	pool := transport.NewPool(transport.Options{MaxConns: 4})
	t.Cleanup(func() { pool.Close() })

	return discover.New(plan.New(cat).WithLocals(ws), discover.PoolLister(pool), o), root
}

func TestFindsLocalProducts(t *testing.T) {
	f, _ := fixture(t)

	rep, err := f.Search(context.Background(), discover.Query{
		Request: plan.Request{Product: "ORBIT", Date: day, SkipRemote: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Failures) != 0 {
		t.Fatalf("unexpected failures: %v", rep.Failures)
	}

	got := map[string]bool{}
	for _, r := range rep.Results {
		got[r.Filename] = true
		if !r.Local {
			t.Errorf("%s should be marked local", r.Filename)
		}
		if r.Product != "ORBIT" {
			t.Errorf("%s classified as %s", r.Filename, r.Product)
		}
	}
	for _, want := range []string{
		"COD0OPSFIN_20250150000_01D_05M_ORB.SP3",
		"WUM0MGXRAP_20250150000_01D_05M_ORB.SP3",
		"GFZ0MGXRAP_20250150000_01D_05M_ORB.SP3",
	} {
		if !got[want] {
			t.Errorf("did not find %s (found %d results)", want, len(rep.Results))
		}
	}
	// Clock files live in the same directory and must not be returned for an
	// orbit query.
	for name := range got {
		if filepath.Ext(name) == ".CLK" {
			t.Errorf("orbit search returned a clock file: %s", name)
		}
	}
}

// everythingDown is a HostHealth that reports every address down.
type everythingDown struct{}

func (everythingDown) Down(string) bool     { return true }
func (everythingDown) Observe(string, bool) {}

func TestWorkspaceCopyIsNeverSkipped(t *testing.T) {
	f, _ := fixtureWith(t, discover.Options{Health: everythingDown{}})
	rep, err := f.Search(context.Background(), discover.Query{
		Request: plan.Request{Product: "ORBIT", Date: day, SkipRemote: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Failures) != 0 {
		t.Errorf("workspace copies reported failures: %v", rep.Failures)
	}
	if len(rep.Results) == 0 {
		t.Error("workspace copies were skipped as down")
	}
}

func TestSidecarsAndUnrelatedFilesAreIgnored(t *testing.T) {
	f, _ := fixture(t)
	rep, err := f.Search(context.Background(), discover.Query{
		Request: plan.Request{Product: "ORBIT", Date: day, SkipRemote: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep.Results {
		switch r.Filename {
		case "COD0OPSFIN_20250150000_01D_05M_ORB.SP3_lock.json",
			"WUM0MGXRAP_20250150000_01D_05M_ORB.SP3.lock",
			"README.txt":
			t.Errorf("returned a non-product file: %s", r.Filename)
		}
	}
}

func TestFieldsRecoveredFromFilename(t *testing.T) {
	f, _ := fixture(t)
	rep, err := f.Search(context.Background(), discover.Query{
		Request: plan.Request{Product: "ORBIT", Date: day, SkipRemote: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep.Results {
		if r.Filename != "WUM0MGXRAP_20250150000_01D_05M_ORB.SP3" {
			continue
		}
		// AAA and TTT were not constrained by the query, so they can only come
		// from the matcher's capture groups.
		if r.AnalysisCenter() != "WUM" {
			t.Errorf("AAA = %q, want WUM", r.AnalysisCenter())
		}
		if r.Timeliness() != "RAP" {
			t.Errorf("TTT = %q, want RAP", r.Timeliness())
		}
		if r.Values["SMP"] != "05M" {
			t.Errorf("SMP = %q, want 05M", r.Values["SMP"])
		}
		return
	}
	t.Fatal("WUM orbit not found")
}

func TestConstraintFiltersResults(t *testing.T) {
	f, _ := fixture(t)
	rep, err := f.Search(context.Background(), discover.Query{
		Request: plan.Request{
			Product: "ORBIT", Date: day, SkipRemote: true,
			Where: map[string][]string{"AAA": {"WUM"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Results) == 0 {
		t.Fatal("no results for AAA=WUM")
	}
	for _, r := range rep.Results {
		if r.AnalysisCenter() != "WUM" {
			t.Errorf("AAA=WUM returned %s (%s)", r.Filename, r.AnalysisCenter())
		}
	}
}

func TestPreferenceOrdersResults(t *testing.T) {
	f, _ := fixture(t)
	rep, err := f.Search(context.Background(), discover.Query{
		Request: plan.Request{Product: "ORBIT", Date: day, SkipRemote: true},
		Prefer:  []discover.Preference{{Field: "AAA", Order: []string{"GFZ", "WUM", "COD"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Results) < 3 {
		t.Fatalf("want at least 3 results, got %d", len(rep.Results))
	}
	want := []string{"GFZ", "WUM", "COD"}
	for i, w := range want {
		if got := rep.Results[i].AnalysisCenter(); got != w {
			t.Errorf("result %d center = %q, want %q", i, got, w)
		}
	}
}

func TestAbsentIsDistinctFromFailure(t *testing.T) {
	f, _ := fixture(t)
	// A date with no files on disk: the directory does not exist, which is an
	// absence, not a transport failure.
	rep, err := f.Search(context.Background(), discover.Query{
		Request: plan.Request{
			Product:    "ORBIT",
			Date:       time.Date(1999, time.June, 1, 0, 0, 0, 0, time.UTC),
			SkipRemote: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Absent() {
		t.Errorf("want a clean absence, got %d results and %d failures",
			len(rep.Results), len(rep.Failures))
	}
}

func TestUnreachableHostIsReportedNotSilent(t *testing.T) {
	cat, specs, err := bundle.Catalog()
	if err != nil {
		t.Fatalf("build catalog: %v", err)
	}
	ws := workspace.New()
	// A path that cannot be listed as a directory: point the root at a file.
	bad := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(bad, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ws.Register("local", bad, specs.Local, cat); err != nil {
		t.Fatalf("register workspace: %v", err)
	}
	pool := transport.NewPool(transport.Options{MaxConns: 2, MetaAttempts: 1})
	defer pool.Close()

	f := discover.New(plan.New(cat).WithLocals(ws), discover.PoolLister(pool), discover.Options{})
	rep, err := f.Search(context.Background(), discover.Query{
		Request: plan.Request{Product: "ORBIT", Date: day, SkipRemote: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Failures) == 0 {
		t.Error("a root that cannot be listed should produce a reported failure")
	}
	if rep.Absent() {
		t.Error("a failed search must not report a clean absence")
	}
}

func TestSearchRespectsContextCancellation(t *testing.T) {
	f, _ := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := f.Search(ctx, discover.Query{
		Request: plan.Request{Product: "ORBIT", Date: day, SkipRemote: true},
	})
	if err == nil {
		t.Error("a cancelled context should abort the search")
	}
}

func BenchmarkSearchLocal(b *testing.B) {
	f, _ := fixture(b)
	ctx := context.Background()
	q := discover.Query{
		Request: plan.Request{Product: "ORBIT", Date: day, SkipRemote: true},
	}
	for b.Loop() {
		if _, err := f.Search(ctx, q); err != nil {
			b.Fatal(err)
		}
	}
}
