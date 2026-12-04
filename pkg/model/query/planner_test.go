package query_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults/specs"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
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

var day = time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

func TestPlanBindsTheDateAndHonoursWhere(t *testing.T) {
	p := query.NewPlanner(builtin(t))
	all, err := p.Plan(query.Query{Product: "ORBIT", Date: day})
	if err != nil {
		t.Fatal(err)
	}
	final, err := p.Plan(query.Query{Product: "ORBIT", Date: day, Where: map[string][]string{"TTT": {"FIN"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 || len(final) == 0 || len(final) >= len(all) {
		t.Fatalf("targets: all %d, TTT=FIN %d; want some of each, and fewer with the filter", len(all), len(final))
	}
	for _, tg := range final {
		if strings.Contains(tg.Dir, "{") {
			t.Errorf("%s: directory %q has an unbound field", tg.Source, tg.Dir)
		}
		if v, ok := tg.Values.Lookup("YYYY"); !ok || v != "2025" {
			t.Errorf("%s: YYYY bound to %q", tg.Source, v)
		}
		if tg.File.MatchString("COD0MGXRAP_20250150000_01D_05M_ORB.SP3") {
			t.Errorf("%s: matches a rapid orbit under TTT=FIN", tg.Source)
		}
	}
}

func TestPlanRestrictsToCenters(t *testing.T) {
	p := query.NewPlanner(builtin(t))
	targets, err := p.Plan(query.Query{Product: "ORBIT", Date: day, Centers: []string{"CDDIS"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) == 0 {
		t.Fatal("no targets at CDDIS")
	}
	for _, tg := range targets {
		if tg.Source != "CDDIS" {
			t.Errorf("target at %s, want only CDDIS", tg.Source)
		}
	}
}

func TestPlanLocal(t *testing.T) {
	p := query.NewPlanner(builtin(t))
	dir := t.TempDir()
	targets, err := p.PlanLocal(query.Query{Product: "ORBIT", Date: day}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) == 0 {
		t.Fatal("no local targets")
	}
	seen := map[string]bool{}
	for _, tg := range targets {
		if tg.Source != query.LocalSource || tg.Server.Protocol != catalog.File || tg.Server.Base != dir {
			t.Errorf("target %s on %v, want the local directory as a file server", tg.Source, tg.Server)
		}
		if tg.Dir != filepath.ToSlash("2025/015/products") {
			t.Errorf("local directory %q, want the layout's 2025/015/products", tg.Dir)
		}
		key := tg.Dir + "\x00" + tg.Key()
		if seen[key] {
			t.Errorf("duplicate local target for %s: copies on many servers share one", tg.Key())
		}
		seen[key] = true
	}
}

func TestPlanLocalRejectsAURL(t *testing.T) {
	p := query.NewPlanner(builtin(t))
	if _, err := p.PlanLocal(query.Query{Product: "ORBIT", Date: day}, "s3://bucket/x"); err == nil {
		t.Error("PlanLocal accepted a URL as a local directory")
	}
	if _, err := p.PlanLocal(query.Query{Product: "ORBIT", Date: day}, ""); err == nil {
		t.Error("PlanLocal accepted an empty directory")
	}
}

func TestClassify(t *testing.T) {
	c, err := query.NewClassifier(builtin(t))
	if err != nil {
		t.Fatal(err)
	}
	m, ok := c.Classify("some/dir/WUM0MGXRAP_20250150000_01D_05M_ORB.SP3.gz", nil)
	if !ok {
		t.Fatal("a Wuhan rapid orbit was not classified")
	}
	if m.Product.ID() != "ORBIT" || m.Values["AAA"] != "WUM" || m.Values["TTT"] != "RAP" {
		t.Errorf("classified as %s %v", m.Product.ID(), m.Values)
	}
	if _, ok := c.Classify("WUM0MGXRAP_20250150000_01D_05M_ORB.SP3", map[string]string{"TTT": "FIN"}); ok {
		t.Error("a constraint the file contradicts did not reject it")
	}
	if _, ok := c.Classify("README.txt", nil); ok {
		t.Error("a file that is no product was classified")
	}
}
