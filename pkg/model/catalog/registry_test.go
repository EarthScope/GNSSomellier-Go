package catalog_test

import (
	"strings"
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

func TestRegistryDuplicateAndOrder(t *testing.T) {
	r := catalog.NewRegistry[int]("product")
	first := specifications.Pos{File: "f1.yaml", Line: 2}
	second := specifications.Pos{File: "f1.yaml", Line: 9}

	if d := r.Add("a", 1, first); d != nil {
		t.Fatalf("first Add of a returned diagnostic %q", d.Msg)
	}
	if d := r.Add("b", 2, specifications.Pos{File: "f2.yaml", Line: 4}); d != nil {
		t.Fatalf("Add of b returned diagnostic %q", d.Msg)
	}

	d := r.Add("a", 3, second)
	if d == nil {
		t.Fatal("duplicate Add of a returned no diagnostic")
	}
	if !strings.Contains(d.Msg, first.String()) {
		t.Errorf("duplicate message %q does not mention first position %s", d.Msg, first)
	}
	if !strings.Contains(d.Msg, "duplicate product a") {
		t.Errorf("duplicate message %q does not name the kind and entry", d.Msg)
	}
	if d.Pos != second {
		t.Errorf("duplicate diagnostic Pos = %v, want the new position %v", d.Pos, second)
	}
	if got, want := d.String(), second.String()+": "+d.Msg; got != want {
		t.Errorf("duplicate diagnostic renders %q, want %q", got, want)
	}

	if got := strings.Join(r.Names(), " "); got != "a b" {
		t.Errorf("Names() = %q, want %q", got, "a b")
	}
	if got, ok := r.Get("a"); !ok || got != 1 {
		t.Errorf("Get(a) = %d, %v; want 1, true", got, ok)
	}
	if _, ok := r.Get("missing"); ok {
		t.Errorf("Get(missing) reported found")
	}
	if r.Len() != 2 {
		t.Errorf("Len() = %d, want 2", r.Len())
	}
}
