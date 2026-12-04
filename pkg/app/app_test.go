package app_test

import (
	"strings"
	"testing"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults/specs"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
)

// newApp builds an App over the built-in specs. Planning contacts no server.
func newApp(t *testing.T, baseDir string) *app.App {
	t.Helper()
	var src catalog.Sources
	if err := src.AddTreeFS(specs.FS, "embedded"); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	a, err := app.New(cat, app.Options{BaseDir: baseDir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

var day = time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

func TestWhereTakesReadableNames(t *testing.T) {
	a := newApp(t, "")
	byCode, err := a.Query().ForProduct("ORBIT").On(day).Where("TTT", "FIN").Targets()
	if err != nil {
		t.Fatal(err)
	}
	byName, err := a.Query().ForProduct("ORBIT").On(day).Where("prodquality", "final").Targets()
	if err != nil {
		t.Fatal(err)
	}
	if len(byCode) == 0 || len(byCode) != len(byName) {
		t.Errorf("TTT=FIN plans %d targets, prodquality=final %d; want the same, and some", len(byCode), len(byName))
	}
}

func TestQueryMistakesAreReportedWhenRun(t *testing.T) {
	a := newApp(t, "")
	for name, q := range map[string]app.Query{
		"no date":                     a.Query().ForProduct("ORBIT"),
		"unknown name":                a.Query().ForProduct("ORBIT").On(day).Where("nope", "X"),
		"a field the date sets":       a.Query().ForProduct("ORBIT").On(day).Where("YYYY", "2024"),
		"range ends before it starts": a.Query().ForProduct("ORBIT").OnRange(day, day.AddDate(0, 0, -1)),
	} {
		if _, err := q.Targets(); err == nil {
			t.Errorf("%s: Targets succeeded", name)
		}
	}
}

func TestScopes(t *testing.T) {
	dir := t.TempDir()
	a := newApp(t, dir)
	q := a.Query().ForProduct("ORBIT").On(day)

	local, err := q.Targets(app.LocalOnly)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := q.Targets(app.RemoteOnly)
	if err != nil {
		t.Fatal(err)
	}
	both, err := q.Targets()
	if err != nil {
		t.Fatal(err)
	}
	if len(local) == 0 || len(remote) == 0 || len(both) != len(local)+len(remote) {
		t.Fatalf("local %d, remote %d, everywhere %d", len(local), len(remote), len(both))
	}
	for _, tg := range local {
		if tg.Source != query.LocalSource {
			t.Errorf("LocalOnly planned a target at %s", tg.Source)
		}
	}
	for _, tg := range remote {
		if tg.Source == query.LocalSource {
			t.Error("RemoteOnly planned a local target")
		}
	}
	if both[0].Source != query.LocalSource {
		t.Error("local targets do not come first")
	}
}

func TestOnRangePlansEveryDay(t *testing.T) {
	a := newApp(t, "")
	one, err := a.Query().ForProduct("ORBIT").On(day).Targets()
	if err != nil {
		t.Fatal(err)
	}
	three, err := a.Query().ForProduct("ORBIT").OnRange(day, day.AddDate(0, 0, 2)).Targets()
	if err != nil {
		t.Fatal(err)
	}
	if len(three) != 3*len(one) {
		t.Errorf("three days plan %d targets, one day %d", len(three), len(one))
	}
}

func TestDependencies(t *testing.T) {
	a := newApp(t, "")
	dep := &specifications.Dependency{Name: "mine", Requirements: []specifications.Requirement{{Product: "ORBIT"}}}
	if err := a.AddDependency(dep); err != nil {
		t.Fatal(err)
	}
	if err := a.AddDependency(dep); err == nil {
		t.Error("a second dependency with the same name was added")
	}
	if got := a.Dependencies(); len(got) != 1 || got[0] != "mine" {
		t.Errorf("Dependencies() = %v", got)
	}

	ctx := t.Context()
	if _, err := a.Dependency("unknown").On(day).Resolve(ctx, resolve.Options{DryRun: true}); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Errorf("unknown dependency: err = %v", err)
	}
	if _, err := a.Dependency("mine").Resolve(ctx, resolve.Options{DryRun: true}); err == nil {
		t.Error("Resolve with no date succeeded")
	}
	if _, err := a.Dependency("mine").OnRange(day, day.AddDate(0, 0, 1)).Resolve(ctx, resolve.Options{DryRun: true}); err == nil {
		t.Error("Resolve over a range succeeded; it takes one date")
	}
	if _, err := a.Dependency("mine").On(day).Resolve(ctx, resolve.Options{}); err == nil {
		t.Error("Resolve without a local directory succeeded")
	}
}
