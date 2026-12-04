package catalog_test

import (
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

func TestDiagnosticsErrSortsByFileAndLine(t *testing.T) {
	ds := catalog.Diagnostics{
		catalog.Errorf(specifications.Pos{File: "f2", Line: 3}, "third"),
		catalog.Errorf(specifications.Pos{File: "f1", Line: 9}, "second"),
		catalog.Errorf(specifications.Pos{File: "f1", Line: 2}, "first"),
	}
	want := "f1:2: first\nf1:9: second\nf2:3: third"
	err := ds.Err()
	if err == nil {
		t.Fatal("Err() = nil, want an error")
	}
	if got := err.Error(); got != want {
		t.Errorf("Err().Error() =\n%s\nwant\n%s", got, want)
	}
	// Err must not reorder the receiver.
	if ds[0].Pos.File != "f2" {
		t.Errorf("Err() mutated the receiver order")
	}
}

func TestDiagnosticsErrNilWhenEmpty(t *testing.T) {
	if err := catalog.Diagnostics(nil).Err(); err != nil {
		t.Errorf("Diagnostics(nil).Err() = %v, want nil", err)
	}
	if err := (catalog.Diagnostics{}).Err(); err != nil {
		t.Errorf("empty Diagnostics.Err() = %v, want nil", err)
	}
}

func TestErrorfRendersPositionAndMessage(t *testing.T) {
	d := catalog.Errorf(specifications.Pos{File: "p.yaml"}, "bad %s %d", "value", 7)
	if d.Msg != "bad value 7" {
		t.Errorf("Msg = %q, want %q", d.Msg, "bad value 7")
	}
	if d.Pos.File != "p.yaml" {
		t.Errorf("Pos.File = %q, want p.yaml", d.Pos.File)
	}
	if got := d.String(); got != "p.yaml: bad value 7" {
		t.Errorf("String() = %q, want %q", got, "p.yaml: bad value 7")
	}
}
