package catalog_test

import (
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
)

func TestHomeDirAndStored(t *testing.T) {
	cat := compileTree(t)

	orbit, ok := cat.Layouts().Home("ORBIT")
	if !ok {
		t.Fatal("ORBIT has no home")
	}
	if got := orbit.Dir(template.Values{"YYYY": "2025", "DDD": "015"}); got != "2025/015/products" {
		t.Errorf("Dir = %q, want 2025/015/products", got)
	}
	if got := orbit.Stored("X.SP3.gz"); got != "X.SP3" {
		t.Errorf("Stored = %q: a collection that expands files keeps them without .gz", got)
	}
	if got := orbit.Stored("X.SP3"); got != "X.SP3" {
		t.Errorf("Stored = %q", got)
	}

	pos, ok := cat.Layouts().Home("JPL_GNSS_POS")
	if !ok {
		t.Fatal("JPL_GNSS_POS has no home")
	}
	if got := pos.Stored("X.pos.gz"); got != "X.pos.gz" {
		t.Errorf("Stored = %q: keep_compressed keeps the archive's name", got)
	}

	if _, ok := cat.Layouts().Home("NOT_A_PRODUCT"); ok {
		t.Error("an unknown product has a home")
	}
}
