package catalog_test

import (
	"testing"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/bundle"
	"github.com/EarthScope/GNSSomellier-Go/internal/catalog"
)

// build resolves the real bundled specs. These tests run against the shipped
// gpm-specs data rather than fixtures, so a spec change that breaks resolution
// fails here too.
func build(t testing.TB) *catalog.Catalog {
	t.Helper()
	c, _, err := bundle.Catalog()
	if err != nil {
		t.Fatalf("build catalog: %v", err)
	}
	return c
}

func TestBuildResolvesBundledSpecs(t *testing.T) {
	c := build(t)
	s := c.Stats()
	t.Logf("fields=%d products=%d variants=%d centers=%d servers=%d offerings=%d combinations=%d",
		s.Fields, s.Products, s.Variants, s.Centers, s.Servers, s.Offerings, s.Combinations)

	// Counts the Python implementation reports for the same spec set.
	if s.Centers != 16 {
		t.Errorf("centers = %d, want 16", s.Centers)
	}
	if s.Products != 20 {
		t.Errorf("products = %d, want 20", s.Products)
	}
	// Python expands every combination up front; we keep them folded. The
	// fully expanded count must still agree, or resolution lost entries.
	if s.Combinations != 981 {
		t.Errorf("combinations = %d, want 981 (Python SearchTarget count)", s.Combinations)
	}
	// The whole point of folding: far fewer objects held.
	if s.Offerings >= s.Combinations {
		t.Errorf("offerings %d not folded below combinations %d", s.Offerings, s.Combinations)
	}
}

func TestCoreProductsAreServed(t *testing.T) {
	c := build(t)
	for _, id := range []string{"ORBIT", "CLOCK", "BIA", "ERP", "IONEX"} {
		if len(c.Variants(id)) == 0 {
			t.Errorf("product %s has no resolved variants", id)
		}
		if len(c.Offerings(id)) == 0 {
			t.Errorf("product %s is not offered by any center", id)
		}
	}
}

func TestClassifyRealFilenames(t *testing.T) {
	c := build(t)
	cases := []struct {
		name    string
		product string
		values  map[string]string
	}{
		{
			"WUM0MGXRAP_20250150000_01D_05M_ORB.SP3",
			"ORBIT",
			map[string]string{"AAA": "WUM", "TTT": "RAP", "YYYY": "2025", "DDD": "015"},
		},
		{
			"COD0OPSFIN_20250150000_01D_30S_CLK.CLK",
			"CLOCK",
			map[string]string{"AAA": "COD", "TTT": "FIN", "SMP": "30S"},
		},
	}
	for _, tc := range cases {
		m, ok := c.Classify(tc.name, nil)
		if !ok {
			t.Errorf("Classify(%q) found no match", tc.name)
			continue
		}
		if m.Product.ID != tc.product {
			t.Errorf("Classify(%q) product = %s, want %s", tc.name, m.Product.ID, tc.product)
		}
		for k, want := range tc.values {
			if m.Values[k] != want {
				t.Errorf("Classify(%q) %s = %q, want %q", tc.name, k, m.Values[k], want)
			}
		}
	}
}

func TestClassifyRejectsGarbage(t *testing.T) {
	c := build(t)
	if m, ok := c.Classify("definitely-not-a-gnss-product", nil); ok {
		t.Errorf("matched garbage as %s", m.Product.ID)
	}
}

func TestClassifyHonoursConstraints(t *testing.T) {
	c := build(t)
	const name = "WUM0MGXRAP_20250150000_01D_05M_ORB.SP3"
	if _, ok := c.Classify(name, map[string]string{"AAA": "COD"}); ok {
		t.Error("constraint AAA=COD should reject a WUM filename")
	}
	if _, ok := c.Classify(name, map[string]string{"AAA": "WUM"}); !ok {
		t.Error("constraint AAA=WUM should accept a WUM filename")
	}
}

func TestComputedFields(t *testing.T) {
	c := build(t)
	// Expected values are taken from the Python implementation for the same
	// date, so the two ports stay interchangeable.
	v := c.Fields.Bind(time.Date(2025, time.January, 15, 0, 0, 0, 0, time.UTC))
	for k, want := range map[string]string{
		"YYYY": "2025", "DDD": "015", "YY": "25",
		"MONTH": "01", "DAY": "15", "HH": "00", "MM": "00",
		"GPSWEEK": "2349", "REFFRAME": "igs20",
	} {
		if v[k] != want {
			t.Errorf("%s = %q, want %q", k, v[k], want)
		}
	}
}

func TestReferenceFrameEpochs(t *testing.T) {
	c := build(t)
	for _, tc := range []struct {
		date time.Time
		want string
	}{
		{time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC), "igs20"},
		{time.Date(2022, 11, 27, 0, 0, 0, 0, time.UTC), "igs20"},
		{time.Date(2022, 11, 26, 0, 0, 0, 0, time.UTC), "igs14"},
		{time.Date(2018, 6, 1, 0, 0, 0, 0, time.UTC), "igs14"},
		{time.Date(2012, 6, 1, 0, 0, 0, 0, time.UTC), "igs08"},
		{time.Date(2008, 6, 1, 0, 0, 0, 0, time.UTC), "igs05"},
		{time.Date(2000, 6, 1, 0, 0, 0, 0, time.UTC), ""},
	} {
		if got := c.Fields.Bind(tc.date)["REFFRAME"]; got != tc.want {
			t.Errorf("REFFRAME(%s) = %q, want %q", tc.date.Format("2006-01-02"), got, tc.want)
		}
	}
}

func BenchmarkBuild(b *testing.B) {
	s, err := bundle.Load()
	if err != nil {
		b.Fatal(err)
	}
	opts := s.Options()
	for b.Loop() {
		if _, err := catalog.Build(opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLoadAndBuild(b *testing.B) {
	for b.Loop() {
		if _, _, err := bundle.Catalog(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkClassify(b *testing.B) {
	c := build(b)
	for b.Loop() {
		c.Classify("WUM0MGXRAP_20250150000_01D_05M_ORB.SP3", nil)
	}
}
