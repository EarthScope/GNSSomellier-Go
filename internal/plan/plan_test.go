package plan_test

import (
	"testing"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/bundle"
	"github.com/EarthScope/GNSSomellier-Go/internal/plan"
)

var day = time.Date(2025, time.January, 15, 0, 0, 0, 0, time.UTC)

func planner(t testing.TB) *plan.Planner {
	t.Helper()
	c, _, err := bundle.Catalog()
	if err != nil {
		t.Fatalf("build catalog: %v", err)
	}
	return plan.New(c)
}

func TestPlanOrbit(t *testing.T) {
	p := planner(t)
	got, err := p.Plan(plan.Request{Product: "ORBIT", Date: day})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 {
		t.Fatal("no targets planned for ORBIT")
	}
	t.Logf("ORBIT unconstrained: %d targets", len(got))

	for _, tg := range got {
		if tg.Dir == "" {
			t.Fatalf("target on %s has empty directory", tg.Host())
		}
		if tg.File == nil {
			t.Fatalf("target on %s has no filename matcher", tg.Host())
		}
		// Date fields must be resolved, never left as placeholders.
		if tg.Values.Get("YYYY") != "2025" || tg.Values.Get("DDD") != "015" {
			t.Fatalf("date fields unresolved: %v", tg.Values.Map())
		}
	}
}

// Narrowing before expansion is the core performance claim: a constrained query
// must plan strictly fewer targets, not filter after the fact.
func TestConstraintsNarrowBeforeExpansion(t *testing.T) {
	p := planner(t)
	all, err := p.Plan(plan.Request{Product: "ORBIT", Date: day})
	if err != nil {
		t.Fatal(err)
	}
	fin, err := p.Plan(plan.Request{
		Product: "ORBIT", Date: day,
		Where: map[string][]string{"TTT": {"FIN"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(fin) >= len(all) {
		t.Errorf("TTT=FIN planned %d targets, unconstrained planned %d", len(fin), len(all))
	}
	for _, tg := range fin {
		if tg.Values.Get("TTT") != "FIN" {
			t.Errorf("target on %s has TTT=%q", tg.Host(), tg.Values.Get("TTT"))
		}
	}
	t.Logf("ORBIT: %d targets unconstrained, %d with TTT=FIN", len(all), len(fin))
}

func TestCenterFilter(t *testing.T) {
	p := planner(t)
	got, err := p.Plan(plan.Request{
		Product: "ORBIT", Date: day, Centers: []string{"COD"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 {
		t.Fatal("no COD targets")
	}
	for _, tg := range got {
		if tg.Offering.Center != "COD" {
			t.Errorf("center filter leaked %s", tg.Offering.Center)
		}
	}
}

func TestUnknownCenterIsAnError(t *testing.T) {
	p := planner(t)
	if _, err := p.Plan(plan.Request{
		Product: "ORBIT", Date: day, Centers: []string{"NOPE"},
	}); err == nil {
		t.Error("expected an error for an unknown center id")
	}
}

func TestUnknownProductIsAnError(t *testing.T) {
	p := planner(t)
	if _, err := p.Plan(plan.Request{Product: "NOT_A_PRODUCT", Date: day}); err == nil {
		t.Error("expected an error for an unknown product")
	}
}

func TestImpossibleConstraintPlansNothing(t *testing.T) {
	p := planner(t)
	got, err := p.Plan(plan.Request{
		Product: "ORBIT", Date: day,
		Where: map[string][]string{"AAA": {"NOSUCHCENTER"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("planned %d targets for an impossible constraint", len(got))
	}
}

// A planned filename matcher must accept the real product filename the center
// serves. This is the end-to-end check that resolution, binding and regex
// construction agree.
func TestPlannedMatcherAcceptsRealFilename(t *testing.T) {
	p := planner(t)
	got, err := p.Plan(plan.Request{
		Product: "ORBIT", Date: day,
		Where: map[string][]string{"AAA": {"COD"}, "TTT": {"FIN"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 {
		t.Fatal("no COD/FIN orbit targets")
	}
	const real = "COD0OPSFIN_20250150000_01D_05M_ORB.SP3.gz"
	for _, tg := range got {
		if tg.File.MatchString(real) {
			t.Logf("matched by %s dir=%s", tg.Offering.Center, tg.Dir)
			return
		}
	}
	t.Errorf("no planned matcher accepted %q; first pattern was %s", real, got[0].File)
}

func TestPlanIsDeterministic(t *testing.T) {
	p := planner(t)
	first, err := p.Plan(plan.Request{Product: "CLOCK", Date: day})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		again, err := p.Plan(plan.Request{Product: "CLOCK", Date: day})
		if err != nil {
			t.Fatal(err)
		}
		if len(again) != len(first) {
			t.Fatalf("target count varies: %d then %d", len(first), len(again))
		}
		for i := range first {
			if first[i].Dir != again[i].Dir || first[i].File.String() != again[i].File.String() {
				t.Fatalf("target %d differs between runs", i)
			}
		}
	}
}

func TestPlanIsConcurrencySafe(t *testing.T) {
	p := planner(t)
	done := make(chan int, 8)
	for i := range 8 {
		go func(i int) {
			d := day.AddDate(0, 0, i)
			tg, err := p.Plan(plan.Request{Product: "ORBIT", Date: d})
			if err != nil {
				t.Error(err)
			}
			done <- len(tg)
		}(i)
	}
	for range 8 {
		if n := <-done; n == 0 {
			t.Error("concurrent plan returned nothing")
		}
	}
}

func BenchmarkPlanOrbit(b *testing.B) {
	p := planner(b)
	req := plan.Request{Product: "ORBIT", Date: day}
	for b.Loop() {
		if _, err := p.Plan(req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPlanClock(b *testing.B) {
	p := planner(b)
	req := plan.Request{Product: "CLOCK", Date: day}
	for b.Loop() {
		if _, err := p.Plan(req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPlanOrbitConstrained(b *testing.B) {
	p := planner(b)
	req := plan.Request{
		Product: "ORBIT", Date: day,
		Where: map[string][]string{"TTT": {"FIN"}},
	}
	for b.Loop() {
		if _, err := p.Plan(req); err != nil {
			b.Fatal(err)
		}
	}
}

// A year of daily planning is the workload that motivated the port.
func BenchmarkPlanYear(b *testing.B) {
	p := planner(b)
	for b.Loop() {
		for d := range 365 {
			if _, err := p.Plan(plan.Request{
				Product: "ORBIT", Date: day.AddDate(0, 0, d),
			}); err != nil {
				b.Fatal(err)
			}
		}
	}
}
