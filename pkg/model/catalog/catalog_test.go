package catalog_test

import (
	"io/fs"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults/specs"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

type embedded struct {
	params   []*specifications.ParameterSpec
	formats  []*specifications.FormatSpec
	products []*specifications.ProductSpec
	centers  []*specifications.CenterSpec
}

func loadEmbedded(t *testing.T) embedded {
	t.Helper()
	var e embedded
	glob := func(pattern string) []string {
		names, err := fs.Glob(specs.FS, pattern)
		if err != nil {
			t.Fatal(err)
		}
		sort.Strings(names)
		return names
	}
	for _, n := range glob("meta/*.yaml") {
		s, err := specifications.LoadParameters(specs.FS, n)
		if err != nil {
			t.Fatal(err)
		}
		e.params = append(e.params, s)
	}
	for _, n := range glob("formats/*.yaml") {
		f, err := specifications.LoadFormats(specs.FS, n)
		if err != nil {
			t.Fatal(err)
		}
		e.formats = append(e.formats, f)
	}
	for _, n := range glob("products/*.yaml") {
		p, err := specifications.LoadProducts(specs.FS, n)
		if err != nil {
			t.Fatal(err)
		}
		e.products = append(e.products, p)
	}
	for _, n := range glob("centers/*.yaml") {
		s, err := specifications.LoadCenter(specs.FS, n)
		if err != nil {
			t.Fatal(err)
		}
		e.centers = append(e.centers, s)
	}
	return e
}

func build(t *testing.T) *catalog.Catalog {
	t.Helper()
	e := loadEmbedded(t)
	c, err := catalog.Compile(catalog.Sources{Parameters: e.params, Formats: e.formats, Products: e.products, Centers: e.centers})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Each center offers exactly the available entries its YAML declares, read
// here independently of the code under test.
func TestDeclaredOfferingsMatchYAML(t *testing.T) {
	c := build(t)
	// excluded lists offering IDs a real spec declares but whose every
	// variant a pin conflict rules out. Keep it empty unless a spec needs it.
	excluded := map[string]bool{}

	names, _ := fs.Glob(specs.FS, "centers/*.yaml")
	for _, name := range names {
		var raw struct {
			ID       string `yaml:"id"`
			Extends  string `yaml:"extends"`
			Products []struct {
				ID        string `yaml:"id"`
				Available *bool  `yaml:"available"`
			} `yaml:"products"`
		}
		b, err := fs.ReadFile(specs.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(b, &raw); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		center := raw.ID
		if center == "" {
			center = raw.Extends
		}
		want := map[string]bool{}
		for _, p := range raw.Products {
			if (p.Available == nil || *p.Available) && !excluded[p.ID] {
				want[p.ID] = true
			}
		}
		got := map[string]bool{}
		for _, o := range c.Offerings(center, "") {
			if o.Pos().File == name {
				got[o.ID()] = true
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s: offerings %v, want %v", path.Base(name), sortedKeys(got), sortedKeys(want))
		}
	}
}

func TestOfferingsFilters(t *testing.T) {
	c := build(t)

	total := 0
	for _, ac := range c.Centers() {
		total += len(ac.Offerings())
	}
	if all := c.Offerings("", ""); len(all) != total || total == 0 {
		t.Errorf("Offerings(\"\", \"\") = %d, want %d (non-zero)", len(all), total)
	}

	cddis := c.Offerings("CDDIS", "")
	if len(cddis) == 0 {
		t.Fatal("no CDDIS offerings")
	}
	for _, o := range cddis {
		if o.Center() != "CDDIS" {
			t.Errorf("Offerings(CDDIS) returned center %s", o.Center())
		}
	}
	for _, o := range c.Offerings("", "ORBIT") {
		if o.Product.ID() != "ORBIT" {
			t.Errorf("Offerings(ORBIT) returned product %s", o.Product.ID())
		}
	}
	both := c.Offerings("CDDIS", "ORBIT")
	if len(both) == 0 {
		t.Fatal("no CDDIS ORBIT offerings")
	}
	for _, o := range both {
		if o.Center() != "CDDIS" || o.Product.ID() != "ORBIT" {
			t.Errorf("Offerings(CDDIS, ORBIT) returned %s %s", o.Center(), o.Product.ID())
		}
	}
	if n := len(c.Offerings("NOPE", "")); n != 0 {
		t.Errorf("unknown center gave %d offerings", n)
	}
	if n := len(c.Offerings("", "NOPE")); n != 0 {
		t.Errorf("unknown product gave %d offerings", n)
	}
	if _, ok := c.Center("NOPE"); ok {
		t.Error("Center(NOPE) found")
	}
	if ids := c.Products(); !slices.IsSorted(ids) || !slices.Contains(ids, "ORBIT") {
		t.Errorf("Products() = %v, want sorted and containing ORBIT", ids)
	}
	if len(c.Product("ORBIT")) == 0 || len(c.Product("NOPE")) != 0 {
		t.Error("Product lookup wrong")
	}
	ids := make([]string, 0)
	for _, ac := range c.Centers() {
		ids = append(ids, ac.ID())
	}
	if !slices.IsSorted(ids) {
		t.Errorf("Centers() not sorted: %v", ids)
	}
	var linked []string
	for _, ac := range c.LinkedCenters() {
		linked = append(linked, ac.ID())
	}
	if len(linked) != len(ids) || !slices.Equal(slices.Sorted(slices.Values(linked)), ids) {
		t.Errorf("LinkedCenters() = %v, want the same centers as %v", linked, ids)
	}
	if ac, ok := c.Center("CDDIS"); !ok || ac.ID() != "CDDIS" {
		t.Errorf("Center(CDDIS) = %v %v", ac.ID(), ok)
	}
}

// CDDIS serves its orbit at two samplings (centers/cddis_config.yaml); the
// offering expands into both, in declared order.
func TestCDDISOrbitCombinations(t *testing.T) {
	c := build(t)
	for _, o := range c.Offerings("CDDIS", "ORBIT") {
		if !slices.Equal(o.Values("SMP"), []string{"05M", "15M"}) {
			continue
		}
		var got []string
		for _, m := range o.Combinations() {
			if !slices.Contains(got, m["SMP"]) {
				got = append(got, m["SMP"])
			}
		}
		if !slices.Equal(got, []string{"05M", "15M"}) {
			t.Errorf("SMP combinations = %v, want [05M 15M]", got)
		}
		return
	}
	t.Fatal("no CDDIS ORBIT offering with SMP 05M, 15M")
}

func TestReturnedSlicesAreCopies(t *testing.T) {
	c := build(t)
	first := c.Offerings("", "")
	want := first[0].ID()
	first[0] = catalog.Offering{}
	_ = append(first, first[1])
	if got := c.Offerings("", "")[0]; got.ID() != want {
		t.Errorf("catalog changed through Offerings(): %q", got.ID())
	}
	cs := c.Centers()
	id := cs[0].ID()
	cs[0] = catalog.Center{}
	if c.Centers()[0].ID() != id {
		t.Error("catalog changed through Centers()")
	}
	lc := c.LinkedCenters()
	lid := lc[0].ID()
	lc[0] = catalog.Center{}
	if c.LinkedCenters()[0].ID() != lid {
		t.Error("catalog changed through LinkedCenters()")
	}
	p := c.Product("ORBIT")
	key := p[0].Key()
	p[0] = p[len(p)-1]
	p[0] = catalog.Product{}
	if c.Product("ORBIT")[0].Key() != key {
		t.Error("catalog changed through Product()")
	}
	ids := c.Products()
	ids[0] = "MUTATED"
	if c.Products()[0] == "MUTATED" {
		t.Error("catalog changed through Products()")
	}
}

func TestCompileFailsOnProductError(t *testing.T) {
	params := []*specifications.ParameterSpec{{Parameters: []specifications.Parameter{{Name: "A", Pattern: "a"}}}}
	products := []*specifications.ProductSpec{{Source: "bad_products.yaml", Products: map[string]specifications.ProductEntry{
		"X": {Bindings: []specifications.ProductBinding{{Format: "NOPE", Pos: specifications.Pos{File: "bad_products.yaml", Line: 3}}}},
	}}}
	c, err := catalog.Compile(catalog.Sources{Parameters: params, Products: products})
	if c != nil || err == nil || !strings.Contains(err.Error(), "bad_products.yaml:3") {
		t.Fatalf("Compile = %v, %v; want nil and an error naming bad_products.yaml:3", c, err)
	}
}

func sortedKeys(m map[string]bool) []string {
	return slices.Sorted(maps.Keys(m))
}
