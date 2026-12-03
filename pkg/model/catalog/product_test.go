package catalog_test

import (
	"strings"
	"testing"

	pc "github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

type (
	sp = specifications.Parameter
	fr = specifications.FieldRef
)

// inheritFixture mirrors the inheritance case in pkg/model/specifications.
func inheritFixture() ([]*specifications.ParameterSpec, []*specifications.FormatSpec, []*specifications.ProductSpec) {
	params := []*specifications.ParameterSpec{{Source: "meta.yaml", Parameters: []sp{
		{Name: "SSSS", Pattern: "[A-Z0-9]{4}", Description: "station", Derivation: "enum"},
		{Name: "DDD", Pattern: `\d{3}`, Description: "day of year", Derivation: "computed"},
		{Name: "T", Pattern: "[a-z]", Description: "type"},
		{Name: "AC", Pattern: "[A-Z]{3}", Description: "analysis center"},
	}}}
	formats := []*specifications.FormatSpec{{Source: "format.yaml", Formats: map[string]specifications.Format{
		"RINEX": {Versions: map[string]specifications.FormatVersion{"2": {Variants: map[string]specifications.FormatVariant{
			"observation": {
				Parameters: []fr{{Name: "SSSS"}, {Name: "DDD", Description: "day"}, {Name: "T", Pattern: "[dot]"}},
				Filename:   "{SSSS}{DDD}0.{T}",
			},
		}}}},
	}}}
	pos := func(l int) specifications.Pos { return specifications.Pos{File: "product.yaml", Line: l} }
	products := []*specifications.ProductSpec{{Source: "product.yaml", Products: map[string]specifications.ProductEntry{
		"RINEX_OBS": {Desc: "observations", Bindings: []specifications.ProductBinding{{
			Format: "RINEX", Version: "2", Variant: "observation", Pos: pos(3),
			Constraints: map[string]specifications.Str{"SSSS": "P123", "T": `\b[do]\b`, "AC": "JPL"},
		}}},
		"RINEX_OBS_LONG": {Bindings: []specifications.ProductBinding{{
			Format: "RINEX", Version: "2", Variant: "observation", Pos: pos(8),
			Templates: specifications.StrList{"{SSSS}_{DDD}.rnx"},
		}}},
		"TWICE": {Bindings: []specifications.ProductBinding{
			{Format: "RINEX", Version: "2", Variant: "observation", Pos: pos(12),
				Constraints: map[string]specifications.Str{"SSSS": "AAAA"}},
			{Format: "RINEX", Version: "2", Variant: "observation", Pos: pos(14),
				Constraints: map[string]specifications.Str{"SSSS": "BBBB"}},
		}},
	}}}
	return params, formats, products
}

func compileAll(t *testing.T, ps []*specifications.ParameterSpec, fs []*specifications.FormatSpec,
	prs []*specifications.ProductSpec) (pc.Products, pc.Diagnostics) {
	t.Helper()
	params, diags := pc.CompileParameters(ps, nil)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	formats, diags := pc.CompileFormats(fs, params)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	return pc.CompileProducts(prs, formats, params)
}

func TestInheritanceDownTheChain(t *testing.T) {
	ps, fs, prs := inheritFixture()
	products, diags := compileAll(t, ps, fs, prs)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	vs, _ := products.Get("RINEX_OBS")
	if len(vs) != 1 {
		t.Fatalf("variants = %d", len(vs))
	}
	p := vs[0]
	if p.Name() != "RINEX" || p.Version() != "2" || p.Variant() != "observation" || p.ID() != "RINEX_OBS" ||
		p.Description() != "observations" || p.Key() != "RINEX_OBS/2/observation" {
		t.Errorf("identity wrong: %s %s %s %s", p.Name(), p.Version(), p.Variant(), p.Key())
	}
	if p.Filename().Raw() != "{SSSS}{DDD}0.{T}" {
		t.Errorf("filename = %q", p.Filename().Raw())
	}

	// Format overrides a description; derivation still from the parameter.
	ddd, _ := p.Parameter("DDD")
	if ddd.Description() != "day" || ddd.Pattern() != `\d{3}` || !ddd.Computed() {
		t.Errorf("DDD = %q %q computed=%v", ddd.Description(), ddd.Pattern(), ddd.Computed())
	}
	// Format narrows, product narrows again.
	tp, _ := p.Parameter("T")
	if tp.Pattern() != `\b[do]\b` || tp.Description() != "type" {
		t.Errorf("T = %q %q", tp.Pattern(), tp.Description())
	}
	if p.Pattern("T") != `\b[do]\b` {
		t.Errorf("Pattern(T) = %q", p.Pattern("T"))
	}
	// The format's own variant still has the first narrowing.
	if p.Format.Parameters()[2].Pattern() != "[dot]" {
		t.Errorf("format T = %q", p.Format.Parameters()[2].Pattern())
	}
	// A pin keeps the declared pattern.
	if got := p.Pins(); len(got) != 2 || got["SSSS"] != "P123" || got["AC"] != "JPL" {
		t.Errorf("Pins = %v", got)
	}
	if p.Pattern("SSSS") != "[A-Z0-9]{4}" {
		t.Errorf("Pattern(SSSS) = %q", p.Pattern("SSSS"))
	}
	// A constraint adds an unlisted parameter, inheriting from the declaration.
	ac, ok := p.Parameter("AC")
	if !ok || ac.Pattern() != "[A-Z]{3}" || ac.Description() != "analysis center" {
		t.Errorf("AC = %+v ok=%v", ac, ok)
	}
	if len(p.Parameters()) != 4 {
		t.Errorf("Parameters = %d, want 4", len(p.Parameters()))
	}
	// Pins is a copy.
	p.Pins()["X"] = "y"
	if _, bad := p.Pins()["X"]; bad {
		t.Error("Pins not a copy")
	}
	// Unknown field is "".
	if p.Pattern("NOPE") != "" {
		t.Error("unknown field should have no pattern")
	}
}

func TestFilenameOverride(t *testing.T) {
	ps, fs, prs := inheritFixture()
	products, diags := compileAll(t, ps, fs, prs)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	vs, _ := products.Get("RINEX_OBS_LONG")
	if vs[0].Filename().Raw() != "{SSSS}_{DDD}.rnx" {
		t.Errorf("filename = %q", vs[0].Filename().Raw())
	}
	// The format's own filename is untouched.
	if vs[0].Format.Filename().Raw() != "{SSSS}{DDD}0.{T}" {
		t.Errorf("format filename = %q", vs[0].Format.Filename().Raw())
	}
}

func TestSameVariantBoundTwice(t *testing.T) {
	ps, fs, prs := inheritFixture()
	products, diags := compileAll(t, ps, fs, prs)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	vs, _ := products.Get("TWICE")
	if len(vs) != 2 || vs[0].Binding() != 0 || vs[1].Binding() != 1 {
		t.Fatalf("variants = %d", len(vs))
	}
	if vs[0].Pins()["SSSS"] != "AAAA" || vs[1].Pins()["SSSS"] != "BBBB" {
		t.Errorf("pins = %v / %v", vs[0].Pins(), vs[1].Pins())
	}
}

func TestUndeclaredPlaceholderDiagnostic(t *testing.T) {
	ps, fs, prs := inheritFixture()
	e := prs[0].Products["RINEX_OBS_LONG"]
	e.Bindings[0].Templates = specifications.StrList{"{SSSSS}.rnx"}
	prs[0].Products["RINEX_OBS_LONG"] = e
	params, _ := pc.CompileParameters(ps, nil)
	formats, _ := pc.CompileFormats(fs, params)
	products, diags := pc.CompileProducts(prs, formats, params)
	if len(diags) != 1 {
		t.Fatalf("diags = %v", diags)
	}
	d := diags[0]
	if d.Pos.File != "product.yaml" || d.Pos.Line != 8 || !strings.Contains(d.Msg, "undeclared field SSSSS") {
		t.Errorf("diag = %s", d)
	}
	if _, ok := products.Get("RINEX_OBS_LONG"); ok {
		t.Error("faulty product should contribute no variants")
	}
	if _, ok := products.Get("RINEX_OBS"); !ok {
		t.Error("other products should still compile")
	}
}

func TestPlaceholderPinnedOrPatternedIsDeclared(t *testing.T) {
	ps, fs, prs := inheritFixture()
	e := prs[0].Products["RINEX_OBS_LONG"]
	e.Bindings[0].Templates = specifications.StrList{"{ZZ}_{YY}.rnx"}
	e.Bindings[0].Constraints = map[string]specifications.Str{"ZZ": "lit", "YY": "[ab]"}
	prs[0].Products["RINEX_OBS_LONG"] = e
	_, diags := compileAll(t, ps, fs, prs)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownFormatVariantAndDuplicates(t *testing.T) {
	ps, fs, prs := inheritFixture()
	prs[0].Products["BAD"] = specifications.ProductEntry{Bindings: []specifications.ProductBinding{{
		Format: "NOPE", Pos: specifications.Pos{File: "product.yaml", Line: 20},
	}}}
	prs = append(prs, &specifications.ProductSpec{Source: "other.yaml", Products: map[string]specifications.ProductEntry{
		"RINEX_OBS": prs[0].Products["RINEX_OBS"],
	}})
	_, diags := compileAll(t, ps, fs, prs)
	var unknown, dup bool
	for _, d := range diags {
		unknown = unknown || (d.Pos.Line == 20 && strings.Contains(d.Msg, "unknown format variant NOPE/1/default"))
		dup = dup || strings.Contains(d.Msg, "duplicate product RINEX_OBS")
	}
	if !unknown || !dup {
		t.Errorf("diags = %v", diags)
	}
}

func TestDuplicateFormatVariant(t *testing.T) {
	ps, fs, _ := inheritFixture()
	fs = append(fs, &specifications.FormatSpec{Source: "f2.yaml", Formats: fs[0].Formats})
	params, _ := pc.CompileParameters(ps, nil)
	_, diags := pc.CompileFormats(fs, params)
	if len(diags) != 1 || !strings.Contains(diags[0].Msg, "duplicate") {
		t.Errorf("diags = %v", diags)
	}
}

func TestFormatUndeclaredParameterKeepsOwnFields(t *testing.T) {
	ps, fs, _ := inheritFixture()
	v := fs[0].Formats["RINEX"].Versions["2"].Variants["observation"]
	v.Parameters = append(v.Parameters, fr{Name: "ODD", Pattern: "x+", Description: "odd"})
	fs[0].Formats["RINEX"].Versions["2"].Variants["observation"] = v
	params, _ := pc.CompileParameters(ps, nil)
	formats, diags := pc.CompileFormats(fs, params)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	f, _ := formats.Get("RINEX/2/observation")
	odd, ok := f.Parameter("ODD")
	if !ok || odd.Pattern() != "x+" || odd.Description() != "odd" || !odd.Match("xx") || odd.Match("y") {
		t.Errorf("ODD = %+v", odd)
	}
}

func TestProductWithOneBadBindingIsDropped(t *testing.T) {
	ps, fs, prs := inheritFixture()
	e := prs[0].Products["TWICE"]
	e.Bindings = append(e.Bindings, specifications.ProductBinding{
		Format: "RINEX", Version: "2", Variant: "observation",
		Pos: specifications.Pos{File: "product.yaml", Line: 22}, Templates: specifications.StrList{"{SSSSS}.rnx"},
	})
	prs[0].Products["TWICE"] = e
	params, _ := pc.CompileParameters(ps, nil)
	formats, _ := pc.CompileFormats(fs, params)
	products, diags := pc.CompileProducts(prs, formats, params)
	if len(diags) != 1 || diags[0].Pos.Line != 22 {
		t.Fatalf("diags = %v", diags)
	}
	if _, ok := products.Get("TWICE"); ok {
		t.Error("TWICE has a bad binding and should be absent")
	}
	if _, ok := products.Get("RINEX_OBS"); !ok {
		t.Error("RINEX_OBS should compile")
	}
}

func TestProductsGetReturnsCopy(t *testing.T) {
	ps, fs, prs := inheritFixture()
	products, diags := compileAll(t, ps, fs, prs)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	vs, _ := products.Get("TWICE")
	vs[0] = vs[1]
	again, _ := products.Get("TWICE")
	if again[0].Binding() != 0 {
		t.Error("registry changed through returned slice")
	}
}

func TestFormatPatternedUndeclaredFieldAccepted(t *testing.T) {
	ps, fs, prs := inheritFixture()
	fs[0].Formats["XF"] = specifications.Format{Versions: map[string]specifications.FormatVersion{"1": {
		Variants: map[string]specifications.FormatVariant{"default": {
			Parameters: []fr{{Name: "XYZ", Pattern: "[a-z]+"}},
			Filename:   "{XYZ}.x",
		}},
	}}}
	prs[0].Products["XP"] = specifications.ProductEntry{Bindings: []specifications.ProductBinding{
		{Format: "XF", Pos: specifications.Pos{File: "product.yaml", Line: 30}},
	}}
	products, diags := compileAll(t, ps, fs, prs)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	vs, ok := products.Get("XP")
	if !ok || vs[0].Pattern("XYZ") != "[a-z]+" {
		t.Errorf("XP = %v ok=%v", vs, ok)
	}
}
