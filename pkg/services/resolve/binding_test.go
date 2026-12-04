package resolve

import (
	"strings"
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults/specs"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

func builtin(t *testing.T) *catalog.Catalog {
	t.Helper()
	var src catalog.Sources
	if err := src.AddTreeFS(specs.FS, "embedded"); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func list(vs ...string) specifications.StrList { return specifications.StrList(vs) }

func TestBindNamesAsTheCatalogDoes(t *testing.T) {
	r := &Resolver{cat: builtin(t)}
	dep := &specifications.Dependency{
		Name:        "test",
		Preferences: []specifications.Preference{{Parameter: "prodquality", Sorting: list("FINAL", "RAPID")}},
		Bundles:     []specifications.Bundle{{Name: "precise", Members: list("ORBIT", "CLOCK")}},
		Requirements: []specifications.Requirement{
			{Product: "ORBIT", Constraints: map[string]specifications.StrList{"prodquality": list("FINAL")}},
			{Product: "CLOCK"},
			{Product: "ERP"},
		},
	}
	b, err := r.bind(dep)
	if err != nil {
		t.Fatal(err)
	}
	if p := b.prefs[0]; p.Field != "TTT" || strings.Join(p.Order, ",") != "FIN,RAP" {
		t.Errorf("preference bound to %s %v, want TTT [FIN RAP]", p.Field, p.Order)
	}
	if w := b.reqs[0].where["TTT"]; strings.Join(w, ",") != "FIN" {
		t.Errorf("constraint bound to %v, want TTT [FIN]", b.reqs[0].where)
	}
	if got := strings.Join(b.bundles[0].fields, ","); got != "AAA,TTT,PPP" {
		t.Errorf("default coherence bound to %s, want AAA,TTT,PPP", got)
	}
	if len(b.unbundled) != 1 || b.unbundled[0] != 2 {
		t.Errorf("unbundled = %v, want [2] (ERP)", b.unbundled)
	}
}

func TestBindFailsOnlyWhatUsesABadName(t *testing.T) {
	r := &Resolver{cat: builtin(t)}
	dep := &specifications.Dependency{
		Name:    "test",
		Bundles: []specifications.Bundle{{Name: "odd", Members: list("CLOCK"), Coherence: list("NOPE")}},
		Requirements: []specifications.Requirement{
			{Product: "NOT_A_PRODUCT"},
			{Product: "ORBIT", Constraints: map[string]specifications.StrList{"nope": list("X")}},
			{Product: "CLOCK"},
			{Product: "ERP"},
		},
	}
	b, err := r.bind(dep)
	if err != nil {
		t.Fatalf("bind failed the whole dependency: %v", err)
	}
	if b.reqs[0].err == nil || !strings.Contains(b.reqs[0].err.Error(), "NOT_A_PRODUCT") {
		t.Errorf("unknown product: err = %v", b.reqs[0].err)
	}
	if b.reqs[1].err == nil {
		t.Error("unknown constraint name was not reported")
	}
	if b.bundles[0].err == nil {
		t.Error("unknown coherence field was not reported")
	}
	if b.reqs[3].err != nil {
		t.Errorf("a good requirement failed: %v", b.reqs[3].err)
	}
}

func TestBindFailsTheDependencyOnABadPreference(t *testing.T) {
	r := &Resolver{cat: builtin(t)}
	dep := &specifications.Dependency{
		Name:         "test",
		Preferences:  []specifications.Preference{{Parameter: "nope", Sorting: list("X")}},
		Requirements: []specifications.Requirement{{Product: "ORBIT"}},
	}
	if _, err := r.bind(dep); err == nil {
		t.Error("a preference the catalog cannot name did not fail the dependency")
	}
}

func TestBindRejectsAProductInTwoBundles(t *testing.T) {
	r := &Resolver{cat: builtin(t)}
	dep := &specifications.Dependency{
		Name: "test",
		Bundles: []specifications.Bundle{
			{Name: "a", Members: list("ORBIT")},
			{Name: "b", Members: list("ORBIT")},
		},
		Requirements: []specifications.Requirement{{Product: "ORBIT"}},
	}
	if _, err := r.bind(dep); err == nil {
		t.Error("a product in two bundles was accepted")
	}
}
