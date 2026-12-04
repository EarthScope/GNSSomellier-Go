package catalog_test

import (
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults/specs"
	pc "github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
)

func metaSpecs(t *testing.T) []*specifications.ParameterSpec {
	t.Helper()
	files, err := specs.FS.ReadDir("meta")
	if err != nil {
		t.Fatal(err)
	}
	var out []*specifications.ParameterSpec
	for _, f := range files {
		s, err := specifications.LoadParameters(specs.FS, "meta/"+f.Name())
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestCompileParametersMeta(t *testing.T) {
	ss := metaSpecs(t)
	ps, diags := pc.CompileParameters(ss, nil)
	if err := diags.Err(); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 2, 14, 12, 30, 0, 0, time.UTC)

	ddd, ok := ps.Get("DDD")
	if !ok {
		t.Fatal("DDD missing")
	}
	if !ddd.Computed() || ddd.Compute(day) != "045" {
		t.Errorf("DDD.Compute = %q, computed=%v", ddd.Compute(day), ddd.Computed())
	}

	ssss, _ := ps.Get("SSSS")
	if ssss.Computed() || ssss.Compute(day) != "" {
		t.Error("SSSS should not be computed")
	}
	if !ssss.Match("ALIC") || ssss.Match("ALICE") {
		t.Error("SSSS full-match wrong")
	}

	want := template.Values{
		"YYYY": "2026", "DDD": "045", "YY": "26", "MONTH": "02", "DAY": "14",
		"HH": "12", "MM": "30", "GPSWEEK": "2405", "REFFRAME": "igs20",
	}
	got := ps.Bind(day)
	if !maps.Equal(got, want) {
		t.Errorf("Bind = %v, want %v", got, want)
	}
}

func TestCompileParametersDuplicate(t *testing.T) {
	a := &specifications.ParameterSpec{Source: "a.yaml", Parameters: []specifications.Parameter{
		{Name: "SSSS", Pattern: "[A-Z]{4}", Pos: specifications.Pos{File: "a.yaml", Line: 2}},
	}}
	b := &specifications.ParameterSpec{Source: "b.yaml", Parameters: []specifications.Parameter{
		{Name: "SSSS", Pattern: "x", Pos: specifications.Pos{File: "b.yaml", Line: 5}},
	}}
	ps, diags := pc.CompileParameters([]*specifications.ParameterSpec{a, b}, nil)
	if len(diags) != 1 {
		t.Fatalf("diags = %v", diags)
	}
	m := diags[0].String()
	if !strings.Contains(m, "a.yaml") || !strings.Contains(m, "b.yaml") {
		t.Errorf("diagnostic %q should name both files", m)
	}
	p, _ := ps.Get("SSSS")
	if p.Pattern() != "[A-Z]{4}" {
		t.Errorf("first declaration should win, got %q", p.Pattern())
	}
}

func TestCompileParametersUnknownComputed(t *testing.T) {
	s := &specifications.ParameterSpec{Source: "a.yaml", Parameters: []specifications.Parameter{
		{Name: "NOPE", Derivation: "computed", Pos: specifications.Pos{File: "a.yaml", Line: 3}},
	}}
	_, diags := pc.CompileParameters([]*specifications.ParameterSpec{s}, nil)
	if len(diags) != 1 || !strings.Contains(diags[0].Msg, "field NOPE is declared computed but has no compute function") {
		t.Fatalf("diags = %v", diags)
	}
}

func TestCompileParametersBadPattern(t *testing.T) {
	s := &specifications.ParameterSpec{Source: "a.yaml", Parameters: []specifications.Parameter{
		{Name: "BAD", Pattern: "(", Pos: specifications.Pos{File: "a.yaml", Line: 7}},
	}}
	_, diags := pc.CompileParameters([]*specifications.ParameterSpec{s}, nil)
	if len(diags) != 1 || diags[0].Pos.Line != 7 {
		t.Fatalf("diags = %v", diags)
	}
}
