package catalog_test

import (
	"reflect"
	"strings"
	"testing"

	pc "github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

type centerFixtureOut struct {
	params   pc.ParameterRegistry
	products pc.Products
}

func centerFixture(t *testing.T) centerFixtureOut {
	t.Helper()
	ps := []*specifications.ParameterSpec{{Parameters: []sp{
		{Name: "AAA", Pattern: "[A-Z]{3}", Description: "center"},
		{Name: "TTT", Pattern: "[A-Z]{3}", Description: "timeliness"},
		{Name: "SMP", Pattern: `\d{2}[SMH]`, Description: "sampling"},
	}}}
	fs := []*specifications.FormatSpec{{Formats: map[string]specifications.Format{"PRODUCT": {Versions: map[string]specifications.FormatVersion{
		"1": {Variants: map[string]specifications.FormatVariant{"default": {
			Parameters: []fr{{Name: "AAA"}, {Name: "TTT"}},
			Filename:   "{AAA}{TTT}_{SMP}.SP3",
		}}},
	}}}}}
	prs := []*specifications.ProductSpec{{Source: "p.yaml", Products: map[string]specifications.ProductEntry{
		"ORBIT": {Bindings: []specifications.ProductBinding{{Format: "PRODUCT"}}},
		"ORBIT_FIN": {Bindings: []specifications.ProductBinding{{Format: "PRODUCT",
			Constraints: map[string]specifications.Str{"TTT": "FIN"}}}},
	}}}
	params, diags := pc.CompileParameters(ps, nil)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	products, diags := compileAll(t, ps, fs, prs)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	return centerFixtureOut{params, products}
}

func at(file string, line int) specifications.Pos { return specifications.Pos{File: file, Line: line} }

func TestCompileCentersInheritsProducts(t *testing.T) {
	fx := centerFixture(t)
	yes, no := true, false
	specs := []*specifications.CenterSpec{
		{Source: "ext.yaml", Extends: "XYZ", Pos: at("ext.yaml", 1), Products: []specifications.CenterProduct{{
			ID: "rap", ProductID: "ORBIT_FIN", ServerID: "ftp", Directory: specifications.PathPattern{Pattern: "{YYYY}"},
			Pins: []specifications.Pin{{Name: "TTT", Value: "RAP"}}, Pos: at("ext.yaml", 5),
		}, {
			ID: "ext-orb", ProductID: "ORBIT", ServerID: "ftp", Directory: specifications.PathPattern{Pattern: "{YYYY}"},
			Pos: at("ext.yaml", 9),
		}}},
		{Source: "base.yaml", ID: "XYZ", Name: "Xyz", Pos: at("base.yaml", 1),
			Servers: []specifications.Server{{ID: "ftp", Hostname: "ftp.xyz", Protocol: "ftp"}},
			Products: []specifications.CenterProduct{
				{ID: "orb", ProductID: "ORBIT", ServerID: "ftp", Available: &yes,
					Directory: specifications.PathPattern{Pattern: "{GPSWEEK}"}, Pos: at("base.yaml", 9),
					Pins: []specifications.Pin{
						{Name: "SMP", Value: "15M"},
						{Name: "AAA", Value: "XYZ"},
						{Name: "SMP", Value: "05M"},
						{Name: "SMP", Value: "15M"},
						{Name: "TTT", Pattern: "FIN|RAP"},
					}},
				{ID: "off", ProductID: "ORBIT", ServerID: "ftp", Available: &no,
					Directory: specifications.PathPattern{Pattern: "x"}, Pos: at("base.yaml", 20)},
			}},
	}
	reg, diags := pc.CompileCenters(specs, fx.products, fx.params)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	if reg.Len() != 1 {
		t.Fatalf("centers = %v", reg.Names())
	}
	c, _ := reg.Get("XYZ")
	if c.ID() != "XYZ" || c.Name() != "Xyz" || len(c.Servers()) != 1 {
		t.Fatalf("center = %+v", c)
	}
	offs := c.Offerings()
	if len(offs) != 2 || offs[0].ID() != "orb" || offs[1].ID() != "ext-orb" {
		t.Fatalf("offerings = %d, want [orb ext-orb] (base first, then extension)", len(offs))
	}
	o := offs[0]
	if o.Product.ID() != "ORBIT" || o.Name() != "PRODUCT" || o.Product.Filename().Raw() != "{AAA}{TTT}_{SMP}.SP3" {
		t.Errorf("inherited = %s %s %s", o.Product.ID(), o.Name(), o.Product.Filename().Raw())
	}
	if o.ID() != "orb" || o.Center() != "XYZ" || o.Server().Host != "ftp.xyz" ||
		o.Directory().Raw() != "{GPSWEEK}" || o.Pos() != at("base.yaml", 9) {
		t.Errorf("offering = %q %q %q %q %v", o.ID(), o.Center(), o.Server().Host, o.Directory().Raw(), o.Pos())
	}
	if !reflect.DeepEqual(o.Pinned(), []string{"SMP", "AAA"}) {
		t.Errorf("Pinned = %v", o.Pinned())
	}
	if !reflect.DeepEqual(o.Values("SMP"), []string{"15M", "05M"}) || !reflect.DeepEqual(o.Values("AAA"), []string{"XYZ"}) {
		t.Errorf("values SMP=%v AAA=%v", o.Values("SMP"), o.Values("AAA"))
	}
	if len(o.Values("TTT")) != 0 {
		t.Errorf("TTT values = %v, want none", o.Values("TTT"))
	}
	if o.Pattern("TTT") != "FIN|RAP" || o.Product.Pattern("TTT") != "[A-Z]{3}" || o.Pattern("SMP") != `\d{2}[SMH]` {
		t.Errorf("patterns TTT=%q prod=%q SMP=%q", o.Pattern("TTT"), o.Product.Pattern("TTT"), o.Pattern("SMP"))
	}
	want := []map[string]string{
		{"SMP": "15M", "AAA": "XYZ"},
		{"SMP": "05M", "AAA": "XYZ"},
	}
	if got := o.Combinations(); !reflect.DeepEqual(got, want) {
		t.Errorf("Combinations = %v, want %v", got, want)
	}
}

func TestCompileCentersDiagnostics(t *testing.T) {
	fx := centerFixture(t)
	dir := specifications.PathPattern{Pattern: "d"}
	srv := []specifications.Server{{ID: "ftp", Hostname: "ftp.xyz", Protocol: "ftp", Pos: at("c.yaml", 3)}, {ID: "ftp", Hostname: "ftp.xyz", Protocol: "ftp", Pos: at("c.yaml", 4)}}
	cases := map[string]struct {
		specs []*specifications.CenterSpec
		want  string
	}{
		"dup center": {[]*specifications.CenterSpec{
			{Source: "a.yaml", ID: "X", Pos: at("a.yaml", 1)}, {Source: "b.yaml", ID: "X", Pos: at("b.yaml", 1)}},
			`b.yaml:1: duplicate center id "X" (first defined at a.yaml:1)`},
		"unknown extends": {[]*specifications.CenterSpec{{Source: "a.yaml", Extends: "Q", Pos: at("a.yaml", 1)}},
			`a.yaml:1: extends unknown center "Q"`},
		"dup server": {[]*specifications.CenterSpec{{Source: "c.yaml", ID: "X", Servers: srv, Pos: at("c.yaml", 1)}},
			`c.yaml:4: duplicate server id "ftp" in center "X" (first defined at c.yaml:3)`},
		"dup offering": {[]*specifications.CenterSpec{{Source: "c.yaml", ID: "X", Servers: srv[:1], Pos: at("c.yaml", 1),
			Products: []specifications.CenterProduct{
				{ID: "o", ProductID: "ORBIT", ServerID: "ftp", Directory: dir, Pos: at("c.yaml", 8)},
				{ID: "o", ProductID: "ORBIT", ServerID: "ftp", Directory: dir, Pos: at("c.yaml", 9)}}}},
			`c.yaml:9: duplicate offering id "o" in center "X" (first defined at c.yaml:8)`},
		"unknown server": {[]*specifications.CenterSpec{{Source: "c.yaml", ID: "X", Pos: at("c.yaml", 1),
			Products: []specifications.CenterProduct{{ID: "o", ProductID: "ORBIT", ServerID: "zz", Directory: dir, Pos: at("c.yaml", 8)}}}},
			`c.yaml:8: offering "o" references unknown server "zz"`},
		"unknown product": {[]*specifications.CenterSpec{{Source: "c.yaml", ID: "X", Servers: srv[:1], Pos: at("c.yaml", 1),
			Products: []specifications.CenterProduct{{ID: "o", ProductID: "NOPE", ServerID: "ftp", Directory: dir, Pos: at("c.yaml", 8)}}}},
			`c.yaml:8: offering "o" references unknown product "NOPE"`},
		"no directory": {[]*specifications.CenterSpec{{Source: "c.yaml", ID: "X", Servers: srv[:1], Pos: at("c.yaml", 1),
			Products: []specifications.CenterProduct{{ID: "o", ProductID: "ORBIT", ServerID: "ftp", Pos: at("c.yaml", 8)}}}},
			`c.yaml:8: offering "o" has no directory pattern`},
	}
	// A duplicate is reported and left out: servers and offerings kept.
	kept := map[string][2]int{"dup server": {1, 0}, "dup offering": {1, 1}}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			reg, diags := pc.CompileCenters(tc.specs, fx.products, fx.params)
			if err := diags.Err(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
			if n, ok := kept[name]; ok {
				c, _ := reg.Get("X")
				if len(c.Servers()) != n[0] || len(c.Offerings()) != n[1] {
					t.Errorf("servers=%d offerings=%d, want %d and %d", len(c.Servers()), len(c.Offerings()), n[0], n[1])
				}
			}
		})
	}
}

func TestCompileCentersVersionFilter(t *testing.T) {
	fx := centerFixture(t)
	mk := func(vs ...string) []*specifications.CenterSpec {
		return []*specifications.CenterSpec{{Source: "c.yaml", ID: "X", Pos: at("c.yaml", 1),
			Servers: []specifications.Server{{ID: "ftp", Hostname: "ftp.xyz", Protocol: "ftp"}},
			Products: []specifications.CenterProduct{{ID: "o", ProductID: "ORBIT", ServerID: "ftp",
				Directory: specifications.PathPattern{Pattern: "d"}, Versions: vs}}}}
	}
	for vs, n := range map[string]int{"1": 1, "9": 0} {
		reg, diags := pc.CompileCenters(mk(vs), fx.products, fx.params)
		if err := diags.Err(); err != nil {
			t.Fatal(err)
		}
		c, _ := reg.Get("X")
		if len(c.Offerings()) != n {
			t.Errorf("versions %s: %d offerings, want %d", vs, len(c.Offerings()), n)
		}
	}
}

func TestOfferingAccessorsReturnCopies(t *testing.T) {
	fx := centerFixture(t)
	reg, diags := pc.CompileCenters([]*specifications.CenterSpec{{Source: "c.yaml", ID: "X", Pos: at("c.yaml", 1),
		Servers: []specifications.Server{{ID: "ftp", Hostname: "ftp.xyz", Protocol: "ftp"}},
		Products: []specifications.CenterProduct{{ID: "o", ProductID: "ORBIT_FIN", ServerID: "ftp",
			Directory: specifications.PathPattern{Pattern: "d"},
			Pins:      []specifications.Pin{{Name: "SMP", Value: "15M"}}}}}}, fx.products, fx.params)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	c, _ := reg.Get("X")
	o := c.Offerings()[0]
	o.Pinned()[0] = "ZZZ"
	o.Values("SMP")[0] = "ZZZ"
	o.Product.Pins()["TTT"] = "ZZZ"
	c.Offerings()[0] = pc.Offering{}
	c.Servers()[0].ID = "ZZZ"
	o.Combinations()[0]["SMP"] = "ZZZ"
	again := c.Offerings()[0]
	if !reflect.DeepEqual(again.Pinned(), []string{"SMP"}) || again.Values("SMP")[0] != "15M" ||
		again.Product.Pins()["TTT"] != "FIN" || c.Servers()[0].ID != "ftp" || again.Combinations()[0]["SMP"] != "15M" {
		t.Error("mutation leaked into the live offering")
	}
}

func TestOfferingNoPinsOneCombination(t *testing.T) {
	got := pc.Offering{}.Combinations()
	if len(got) != 1 || len(got[0]) != 0 {
		t.Errorf("Combinations = %v", got)
	}
}

func TestOfferingNarrowedParameters(t *testing.T) {
	fx := centerFixture(t)
	reg, diags := pc.CompileCenters([]*specifications.CenterSpec{{Source: "c.yaml", ID: "X", Pos: at("c.yaml", 1),
		Servers: []specifications.Server{{ID: "ftp", Hostname: "ftp.xyz", Protocol: "ftp"}},
		Products: []specifications.CenterProduct{{ID: "o", ProductID: "ORBIT", ServerID: "ftp",
			Directory: specifications.PathPattern{Pattern: "d"},
			Pins: []specifications.Pin{
				{Name: "TTT", Pattern: "FIN|RAP"},
				{Name: "SMP", Value: "15M"},
			}}}}}, fx.products, fx.params)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	c, _ := reg.Get("X")
	o := c.Offerings()[0]
	if p, ok := o.Parameter("TTT"); !ok || p.Pattern() != "FIN|RAP" {
		t.Errorf("TTT = %q %v, want the pin pattern", p.Pattern(), ok)
	}
	if p, ok := o.Product.Parameter("TTT"); !ok || p.Pattern() != "[A-Z]{3}" {
		t.Errorf("product TTT changed: %q", p.Pattern())
	}
	if p, ok := o.Parameter("SMP"); !ok || p.Pattern() != `\d{2}[SMH]` {
		t.Errorf("SMP = %q %v, want the declared pattern", p.Pattern(), ok)
	}
	if _, ok := o.Product.Parameter("SMP"); ok {
		t.Error("product gained SMP")
	}
	names := []string{}
	for _, p := range o.Parameters() {
		names = append(names, p.Name())
	}
	if !reflect.DeepEqual(names, []string{"AAA", "TTT", "SMP"}) {
		t.Errorf("Parameters = %v", names)
	}
}

func TestCompileCentersInvalidPinPattern(t *testing.T) {
	fx := centerFixture(t)
	_, diags := pc.CompileCenters([]*specifications.CenterSpec{{Source: "c.yaml", ID: "X", Pos: at("c.yaml", 1),
		Servers: []specifications.Server{{ID: "ftp", Hostname: "ftp.xyz", Protocol: "ftp"}},
		Products: []specifications.CenterProduct{{ID: "o", ProductID: "ORBIT", ServerID: "ftp",
			Directory: specifications.PathPattern{Pattern: "d"}, Pos: at("c.yaml", 8),
			Pins: []specifications.Pin{{Name: "TTT", Pattern: "([A-Z"}}}}}}, fx.products, fx.params)
	err := diags.Err()
	if err == nil || !strings.Contains(err.Error(), `c.yaml:8: offering "o": pin TTT: invalid pattern "([A-Z"`) {
		t.Errorf("err = %v", err)
	}
}

func TestCompileServerListing(t *testing.T) {
	fx := centerFixture(t)
	no := false
	specs := []*specifications.CenterSpec{{
		Source: "api.yaml", ID: "API", Name: "Api", Pos: at("api.yaml", 1),
		Servers: []specifications.Server{
			{ID: "api", Hostname: "https://api.example", Listing: &no},
			{ID: "web", Hostname: "https://web.example"},
		},
	}}
	reg, diags := pc.CompileCenters(specs, fx.products, fx.params)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	c, _ := reg.Get("API")
	got := map[string]bool{}
	for _, s := range c.Servers() {
		got[s.ID] = s.Unlisted
	}
	if !got["api"] || got["web"] {
		t.Errorf("Unlisted = %v, want api only: listing defaults to true", got)
	}
}
