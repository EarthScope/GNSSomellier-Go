package catalog_test

import (
	"sort"
	"strings"
	"testing"

	pc "github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

// mergeFixture returns one valid parameter, format, product and center spec,
// each from its own source file.
func mergeFixture() pc.Sources {
	return pc.Sources{
		Parameters: []*specifications.ParameterSpec{{
			Source:     "base/meta.yaml",
			Parameters: []specifications.Parameter{{Name: "AAA", Pattern: "[A-Z]{3}", Pos: at("base/meta.yaml", 1)}},
		}},
		Formats: []*specifications.FormatSpec{formatSpec("base/format.yaml", "FMT")},
		Products: []*specifications.ProductSpec{{
			Source:   "base/product.yaml",
			Products: map[string]specifications.ProductEntry{"ORB": productEntry("base/product.yaml", "FMT")},
		}},
		Centers: []*specifications.CenterSpec{{
			Source:   "base/jpl.yaml",
			ID:       "JPL",
			Pos:      at("base/jpl.yaml", 1),
			Servers:  []specifications.Server{{ID: "jpl_sideshow", Hostname: "sideshow.jpl.nasa.gov", Protocol: "https", Pos: at("base/jpl.yaml", 3)}},
			Products: []specifications.CenterProduct{offering("base/jpl.yaml", "jpl_orb", "ORB", "jpl_sideshow")},
		}},
	}
}

func formatSpec(source, name string) *specifications.FormatSpec {
	return &specifications.FormatSpec{
		Source: source,
		Formats: map[string]specifications.Format{name: {
			Versions: map[string]specifications.FormatVersion{"1": {
				Variants: map[string]specifications.FormatVariant{"default": {Filename: "{AAA}.orb", Pos: at(source, 5)}},
			}},
		}},
	}
}

func productEntry(source, format string) specifications.ProductEntry {
	return specifications.ProductEntry{Bindings: []specifications.ProductBinding{
		{Format: specifications.Str(format), Pos: at(source, 4)},
	}}
}

func offering(source, id, product, server string) specifications.CenterProduct {
	return specifications.CenterProduct{
		ID: id, ProductID: specifications.Str(product), ServerID: server,
		Directory: specifications.PathPattern{Pattern: "/orbits"}, Pos: at(source, 8),
	}
}

func TestCompileRejectsDuplicates(t *testing.T) {
	cases := []struct {
		name   string
		source string
		dup    string
		add    func(o *pc.Sources)
	}{
		{"parameter", "extra/meta.yaml", "AAA", func(o *pc.Sources) {
			o.Parameters = append(o.Parameters, &specifications.ParameterSpec{
				Source:     "extra/meta.yaml",
				Parameters: []specifications.Parameter{{Name: "AAA", Pattern: "[A-Z]{4}", Pos: at("extra/meta.yaml", 1)}},
			})
		}},
		{"format variant", "extra/format.yaml", "FMT/1/default", func(o *pc.Sources) {
			o.Formats = append(o.Formats, formatSpec("extra/format.yaml", "FMT"))
		}},
		{"product", "extra/product.yaml", "ORB", func(o *pc.Sources) {
			o.Products = append(o.Products, &specifications.ProductSpec{
				Source:   "extra/product.yaml",
				Products: map[string]specifications.ProductEntry{"ORB": productEntry("extra/product.yaml", "FMT")},
			})
		}},
		{"center", "extra/jpl.yaml", "JPL", func(o *pc.Sources) {
			o.Centers = append(o.Centers, &specifications.CenterSpec{Source: "extra/jpl.yaml", ID: "JPL", Pos: at("extra/jpl.yaml", 1)})
		}},
		{"server", "extra/jpl.yaml", "jpl_sideshow", func(o *pc.Sources) {
			o.Centers = append(o.Centers, &specifications.CenterSpec{
				Source: "extra/jpl.yaml", Extends: "JPL", Pos: at("extra/jpl.yaml", 1),
				Servers: []specifications.Server{{ID: "jpl_sideshow", Hostname: "other.example", Pos: at("extra/jpl.yaml", 3)}},
			})
		}},
		{"offering", "extra/jpl.yaml", "jpl_orb", func(o *pc.Sources) {
			o.Centers = append(o.Centers, &specifications.CenterSpec{
				Source: "extra/jpl.yaml", Extends: "JPL", Pos: at("extra/jpl.yaml", 1),
				Products: []specifications.CenterProduct{offering("extra/jpl.yaml", "jpl_orb", "ORB", "jpl_sideshow")},
			})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := mergeFixture()
			tc.add(&o)
			c, err := pc.Compile(o)
			if err == nil || c != nil {
				t.Fatalf("Compile accepted a duplicate %s", tc.name)
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.source) {
				t.Errorf("error %q does not name source %s", msg, tc.source)
			}
			if !strings.Contains(msg, tc.dup) {
				t.Errorf("error %q does not name duplicate %s", msg, tc.dup)
			}
		})
	}
}

// Every fault in stages that can run is reported in one error: here a center
// fault and a layout fault, which do not depend on each other.
func TestCompileJoinsErrors(t *testing.T) {
	o := mergeFixture()
	o.Centers = append(o.Centers, &specifications.CenterSpec{
		Source: "extra/jpl.yaml", Extends: "JPL", Pos: at("extra/jpl.yaml", 1),
		Products: []specifications.CenterProduct{offering("extra/jpl.yaml", "jpl_more", "ORB", "nope")},
	})
	o.Layouts = []*specifications.CacheSpec{{Name: "L", Source: "extra/layout.yaml",
		Collections: map[string]specifications.CacheCollection{"c": {Directory: "d", Items: specifications.StrList{"CLK"}, Pos: at("extra/layout.yaml", 3)}}}}
	_, err := pc.Compile(o)
	if err == nil {
		t.Fatal("Compile accepted an unknown server and an unknown layout product")
	}
	for _, src := range []string{"extra/jpl.yaml:8", "extra/layout.yaml:3"} {
		if !strings.Contains(err.Error(), src) {
			t.Errorf("error %q does not name %s", err, src)
		}
	}
}

func TestCenterExtension(t *testing.T) {
	o := mergeFixture()
	base := o.Centers[0]
	base.Products = nil
	ext := &specifications.CenterSpec{
		Source: "extra/jpl_more.yaml", Extends: "JPL", Pos: at("extra/jpl_more.yaml", 1),
		Products: []specifications.CenterProduct{offering("extra/jpl_more.yaml", "jpl_orb", "ORB", "jpl_sideshow")},
	}
	// The extension precedes its base: order must not matter.
	o.Centers = []*specifications.CenterSpec{ext, base}

	cat, err := pc.Compile(o)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	offs := cat.Offerings("", "ORB")
	if len(offs) != 1 {
		t.Fatalf("offerings = %d, want 1", len(offs))
	}
	if offs[0].Server().ID != "jpl_sideshow" || offs[0].Center() != "JPL" {
		t.Errorf("offering served by %s/%s, want JPL/jpl_sideshow", offs[0].Center(), offs[0].Server().ID)
	}
	if cs := cat.Centers(); len(cs) != 1 || cs[0].ID() != "JPL" {
		t.Errorf("centers = %v, want only JPL", cs)
	}
}

func TestCenterExtensionUnknownBase(t *testing.T) {
	o := mergeFixture()
	o.Centers = append(o.Centers, &specifications.CenterSpec{Source: "extra/nope.yaml", Extends: "NOPE", Pos: at("extra/nope.yaml", 1)})
	_, err := pc.Compile(o)
	if err == nil {
		t.Fatal("Compile accepted an extension of an unknown center")
	}
	if !strings.Contains(err.Error(), `"NOPE"`) {
		t.Errorf("error %q does not name NOPE", err)
	}
}

// A product may bind one format variant twice, told apart only by its
// constraints. Each binding's offerings must keep their own product variant.
func TestSameVariantBoundTwiceKeepsBothProducts(t *testing.T) {
	o := pc.Sources{
		Parameters: []*specifications.ParameterSpec{{Source: "meta.yaml", Parameters: []specifications.Parameter{
			{Name: "TTT", Pattern: "[A-Z]{3}", Pos: at("meta.yaml", 1)},
		}}},
		Formats: []*specifications.FormatSpec{{Source: "format.yaml", Formats: map[string]specifications.Format{
			"FMT": {Versions: map[string]specifications.FormatVersion{"1": {
				Variants: map[string]specifications.FormatVariant{"default": {Filename: "{TTT}.orb"}},
			}}},
		}}},
		Products: []*specifications.ProductSpec{{Source: "product.yaml", Products: map[string]specifications.ProductEntry{
			"ORB": {Bindings: []specifications.ProductBinding{
				{Format: "FMT", Constraints: map[string]specifications.Str{"TTT": "FIN"}},
				{Format: "FMT", Constraints: map[string]specifications.Str{"TTT": "RAP"}},
			}},
		}}},
		Centers: []*specifications.CenterSpec{{Source: "center.yaml", ID: "C",
			Servers:  []specifications.Server{{ID: "s", Hostname: "h", Protocol: "ftp"}},
			Products: []specifications.CenterProduct{{ID: "o", ProductID: "ORB", ServerID: "s", Directory: specifications.PathPattern{Pattern: "d"}}},
		}},
	}
	cat, err := pc.Compile(o)
	if err != nil {
		t.Fatal(err)
	}
	var pins []string
	for _, off := range cat.Offerings("", "ORB") {
		pins = append(pins, off.Product.Pins()["TTT"])
	}
	sort.Strings(pins)
	if len(pins) != 2 || pins[0] != "FIN" || pins[1] != "RAP" {
		t.Errorf("offering product pins = %v, want [FIN RAP]", pins)
	}
}
