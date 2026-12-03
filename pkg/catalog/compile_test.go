package catalog_test

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	pc "github.com/EarthScope/GNSSomellier-Go/pkg/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/specifications"
	"github.com/EarthScope/GNSSomellier-Go/specs"
)

// sources loads the embedded specs plus the GipsyX test bundle, in the order
// the registry adds them.
func sources(t *testing.T) pc.Sources {
	t.Helper()
	var src pc.Sources
	if err := src.AddTreeFS(specs.FS, "embedded"); err != nil {
		t.Fatal(err)
	}
	if err := src.AddTreeFS(os.DirFS("../../dev/specs/gipsyx"), "gipsyx"); err != nil {
		t.Fatal(err)
	}
	return src
}

func compileTree(t *testing.T) *pc.Catalog {
	t.Helper()
	c, err := pc.Compile(sources(t))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// offeringRow is one offering as the golden data records it.
type offeringRow struct {
	Offering  string              `json:"offering"`
	Product   string              `json:"product"`
	Binding   int                 `json:"binding"`
	Pinned    []string            `json:"pinned"`
	Values    map[string][]string `json:"values"`
	Directory string              `json:"directory"`
	Checksum  string              `json:"checksum"`
	Server    string              `json:"server"`
}

type centerRow struct {
	Center    string        `json:"center"`
	Offerings []offeringRow `json:"offerings"`
}

func offeringRows(c *pc.Catalog) []centerRow {
	var out []centerRow
	for _, ac := range c.LinkedCenters() {
		cr := centerRow{Center: ac.ID(), Offerings: []offeringRow{}}
		for _, o := range ac.Offerings() {
			r := offeringRow{
				Offering: o.ID(), Product: o.Product.ID(), Binding: o.Product.Binding(),
				Pinned: o.Pinned(), Values: map[string][]string{},
				Directory: o.Directory().Raw(), Checksum: o.Checksum(), Server: o.Server().ID,
			}
			if r.Pinned == nil {
				r.Pinned = []string{}
			}
			for _, f := range r.Pinned {
				r.Values[f] = o.Values(f)
			}
			cr.Offerings = append(cr.Offerings, r)
		}
		out = append(out, cr)
	}
	return out
}

func readGolden(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

// The golden data was captured from the linking path this compiler replaced
// (the spec linker over the embedded specs plus the GipsyX bundle):
// every center in declaration order, with its offering sequence.
func TestOfferingsMatchGolden(t *testing.T) {
	var want []centerRow
	readGolden(t, "testdata/golden_offerings.json", &want)
	got := offeringRows(compileTree(t))
	if len(got) != len(want) {
		t.Fatalf("%d centers, want %d", len(got), len(want))
	}
	n := 0
	for i := range want {
		if got[i].Center != want[i].Center {
			t.Fatalf("center %d = %s, want %s", i, got[i].Center, want[i].Center)
		}
		if len(got[i].Offerings) != len(want[i].Offerings) {
			t.Errorf("%s: %d offerings, want %d", want[i].Center, len(got[i].Offerings), len(want[i].Offerings))
			continue
		}
		for j, w := range want[i].Offerings {
			n++
			if !reflect.DeepEqual(got[i].Offerings[j], w) {
				t.Errorf("%s[%d]: got %+v, want %+v", want[i].Center, j, got[i].Offerings[j], w)
			}
		}
	}
	if n == 0 {
		t.Fatal("nothing compared")
	}
}

type variantRow struct {
	Key      string            `json:"key"`
	Filename string            `json:"filename"`
	Pins     map[string]string `json:"pins"`
	Patterns map[string]string `json:"patterns"`
}

type productRow struct {
	Product  string       `json:"product"`
	Variants []variantRow `json:"variants"`
}

// The golden data was captured from the old search index
// (internal/catalog.Build): every product's variants in binding order, with
// the effective pattern of each filename field.
func TestProductsMatchGolden(t *testing.T) {
	var want []productRow
	readGolden(t, "testdata/golden_products.json", &want)
	c := compileTree(t)
	var got []productRow
	for _, id := range c.Products() {
		pr := productRow{Product: id}
		for _, v := range c.Product(id) {
			vr := variantRow{v.Key(), v.Filename().Raw(), v.Pins(), map[string]string{}}
			for _, f := range v.Filename().Fields() {
				vr.Patterns[f] = v.Pattern(f)
			}
			pr.Variants = append(pr.Variants, vr)
		}
		got = append(got, pr)
	}
	if !reflect.DeepEqual(got, want) {
		gb, _ := json.MarshalIndent(got, "", "  ")
		t.Errorf("products differ from golden; got:\n%s", gb)
	}
}

// Compiling the same specs twice gives the same offering sequence: nothing in
// the compile depends on map iteration order.
func TestCompileOrderStable(t *testing.T) {
	first := offeringRows(compileTree(t))
	for range 3 {
		if again := offeringRows(compileTree(t)); !reflect.DeepEqual(again, first) {
			t.Fatal("offering sequence changed between compiles")
		}
	}
}

// gatingSources is a small valid tree: parameter TTT, format FMT, product P,
// center C offering P and layout L storing P.
func gatingSources() pc.Sources {
	return pc.Sources{
		Parameters: []*specifications.ParameterSpec{{Source: "meta.yaml", Parameters: []specifications.Parameter{
			{Name: "TTT", Pattern: "[A-Z]{3}", Pos: at("meta.yaml", 1)},
		}}},
		Formats: []*specifications.FormatSpec{{Source: "format.yaml", Formats: map[string]specifications.Format{
			"FMT": {Versions: map[string]specifications.FormatVersion{"1": {Variants: map[string]specifications.FormatVariant{
				"default": {Parameters: []specifications.FieldRef{{Name: "TTT"}}, Filename: "{TTT}.p", Pos: at("format.yaml", 3)},
			}}}},
		}}},
		Products: []*specifications.ProductSpec{{Source: "product.yaml", Products: map[string]specifications.ProductEntry{
			"P": {Bindings: []specifications.ProductBinding{{Format: "FMT", Pos: at("product.yaml", 4)}}},
		}}},
		Centers: []*specifications.CenterSpec{{Source: "c.yaml", ID: "C", Pos: at("c.yaml", 1),
			Servers: []specifications.Server{{ID: "s", Hostname: "h", Protocol: "ftp", Pos: at("c.yaml", 3)}},
			Products: []specifications.CenterProduct{{ID: "c_p", ProductID: "P", ServerID: "s",
				Directory: specifications.PathPattern{Pattern: "/p"}, Pos: at("c.yaml", 6)}},
		}},
		Layouts: []*specifications.CacheSpec{{Name: "L", Source: "l.yaml", Collections: map[string]specifications.CacheCollection{
			"c": {Directory: "p/{TTT}", Items: specifications.StrList{"P"}, Pos: at("l.yaml", 3)},
		}}},
	}
}

// errFiles lists the files an error names, one per diagnostic line.
func errFiles(err error) []string {
	if err == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(err.Error(), "\n") {
		f, _, _ := strings.Cut(line, ":")
		seen[f] = true
	}
	out := make([]string, 0, len(seen))
	for f := range seen {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

func TestStageGating(t *testing.T) {
	if c, err := pc.Compile(gatingSources()); err != nil || c == nil {
		t.Fatalf("valid tree: %v", err)
	}

	// A format fault: products, centers and layouts all depend on it, so
	// nothing past it is checked, though the center and layout below are
	// faulty too.
	src := gatingSources()
	v := src.Formats[0].Formats["FMT"].Versions["1"].Variants["default"]
	v.Parameters = append(v.Parameters, specifications.FieldRef{Name: "BAD", Pattern: "("})
	src.Formats[0].Formats["FMT"].Versions["1"].Variants["default"] = v
	src.Centers[0].Products[0].ServerID = "nope"
	src.Layouts[0].Collections["c"] = specifications.CacheCollection{Directory: "p", Items: specifications.StrList{"X"}, Pos: at("l.yaml", 3)}
	c, err := pc.Compile(src)
	if c != nil {
		t.Error("catalog returned despite diagnostics")
	}
	if got := errFiles(err); !reflect.DeepEqual(got, []string{"format.yaml"}) {
		t.Errorf("format fault: err names %v, want only format.yaml: %v", got, err)
	}

	// A layout fault: centers do not depend on layouts, so the center fault
	// is still reported.
	src = gatingSources()
	src.Centers[0].Products[0].ServerID = "nope"
	src.Layouts[0].Collections["c"] = specifications.CacheCollection{Directory: "p", Items: specifications.StrList{"X"}, Pos: at("l.yaml", 3)}
	_, err = pc.Compile(src)
	if got := errFiles(err); !reflect.DeepEqual(got, []string{"c.yaml", "l.yaml"}) {
		t.Errorf("layout fault: err names %v, want c.yaml and l.yaml: %v", got, err)
	}

	// A product fault stops centers and layouts.
	src = gatingSources()
	src.Products[0].Products["P"] = specifications.ProductEntry{Bindings: []specifications.ProductBinding{{Format: "NOPE", Pos: at("product.yaml", 4)}}}
	_, err = pc.Compile(src)
	if got := errFiles(err); !reflect.DeepEqual(got, []string{"product.yaml"}) {
		t.Errorf("product fault: err names %v, want only product.yaml: %v", got, err)
	}
}

func TestCompileCatalogAccessors(t *testing.T) {
	c, err := pc.Compile(gatingSources())
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := c.Parameters().Get("TTT"); !ok || p.Pattern() != "[A-Z]{3}" {
		t.Errorf("Parameters().Get(TTT) = %v %v", p, ok)
	}
	if f, ok := c.Formats().Get("FMT/1/default"); !ok || f.Filename().Raw() != "{TTT}.p" || c.Formats().Len() != 1 {
		t.Errorf("Formats() = %v %v", f, ok)
	}
	if h, ok := c.Layouts().Home("P"); !ok || h.Layout != "L" {
		t.Errorf("Layouts().Home(P) = %+v %v", h, ok)
	}
	ls, err := c.CompileLayouts([]*specifications.CacheSpec{{Name: "M", Source: "m.yaml",
		Collections: map[string]specifications.CacheCollection{"k": {Directory: "k", Items: specifications.StrList{"P"}, KeepCompressed: true}}}})
	if err != nil || len(ls) != 1 || ls[0].Name() != "M" {
		t.Fatalf("CompileLayouts = %v, %v", ls, err)
	}
	if h, ok := ls[0].Home("P"); !ok || !h.KeepCompressed {
		t.Errorf("extra layout home = %+v %v", h, ok)
	}
	if c.Layouts().Len() != 1 {
		t.Error("CompileLayouts added to the catalog")
	}
	if _, err := c.CompileLayouts([]*specifications.CacheSpec{{Name: "M", Source: "m.yaml",
		Collections: map[string]specifications.CacheCollection{"k": {Directory: "k", Items: specifications.StrList{"X"}}}}}); err == nil {
		t.Error("CompileLayouts accepted an unknown product")
	}
}

// A Layout's accessors return copies: changing what they return changes
// neither the catalog's layouts nor where they store products.
func TestLayoutAccessorsReturnCopies(t *testing.T) {
	c, err := pc.Compile(gatingSources())
	if err != nil {
		t.Fatal(err)
	}
	l, _ := c.Layouts().Get("L")
	colls := l.Collections()
	cc := colls["c"]
	cc.Items[0] = "MUTATED"
	cc.Directory = "mutated"
	colls["c"] = cc
	colls["extra"] = specifications.CacheCollection{Items: specifications.StrList{"P"}}
	s := l.Spec()
	s.Name, s.Source = "MUTATED", "mutated.yaml"
	s.Collections["c"].Items[0] = "MUTATED"
	delete(s.Collections, "c")

	for name, got := range map[string]pc.Layout{"same": l, "fresh": func() pc.Layout { f, _ := c.Layouts().Get("L"); return f }()} {
		gc := got.Collections()
		if len(gc) != 1 || gc["c"].Directory != "p/{TTT}" || len(gc["c"].Items) != 1 || gc["c"].Items[0] != "P" {
			t.Errorf("%s: Collections = %+v", name, gc)
		}
		if sp := got.Spec(); sp.Name != "L" || sp.Source != "l.yaml" || len(sp.Collections) != 1 || sp.Collections["c"].Items[0] != "P" {
			t.Errorf("%s: Spec = %+v", name, sp)
		}
		if h, ok := got.Home("P"); !ok || h.Collection != "c" || h.Directory.Raw() != "p/{TTT}" {
			t.Errorf("%s: Home(P) = %+v %v", name, h, ok)
		}
		if got.Name() != "L" {
			t.Errorf("%s: Name = %q", name, got.Name())
		}
	}
	if h, ok := c.Layouts().Home("P"); !ok || h.Layout != "L" {
		t.Errorf("Layouts().Home(P) = %+v %v", h, ok)
	}
}

// Compile copies the cache spec it is given: changing the caller's spec
// afterwards changes nothing the layout reports.
func TestLayoutIsolatedFromInputSpec(t *testing.T) {
	src := gatingSources()
	c, err := pc.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	in := src.Layouts[0]
	cc := in.Collections["c"]
	cc.Directory = "mutated"
	in.Collections["c"] = cc
	in.Collections["extra"] = specifications.CacheCollection{Items: specifications.StrList{"P"}}
	delete(in.Collections, "c")
	l, _ := c.Layouts().Get("L")
	if gc := l.Collections(); len(gc) != 1 || gc["c"].Directory != "p/{TTT}" {
		t.Errorf("Collections = %+v", gc)
	}
	if sp := l.Spec(); len(sp.Collections) != 1 || sp.Collections["c"].Directory != "p/{TTT}" {
		t.Errorf("Spec = %+v", sp)
	}
	if h, ok := l.Home("P"); !ok || h.Collection != "c" || h.Directory.Raw() != "p/{TTT}" {
		t.Errorf("Home = %+v %v", h, ok)
	}
}
