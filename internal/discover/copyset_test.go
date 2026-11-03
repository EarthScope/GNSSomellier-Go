package discover

import (
	"regexp"
	"slices"
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/internal/catalog"
	"github.com/EarthScope/GNSSomellier-Go/internal/plan"
	"github.com/EarthScope/GNSSomellier-Go/internal/spec"
)

var testProduct = &catalog.Product{ID: "ORBIT", Version: "1", Variant: "default"}

func target(center, host, protocol string, local bool, file string) plan.Target {
	return plan.Target{
		Offering: &catalog.Offering{
			Center:  center,
			Server:  &spec.Server{Hostname: host, Protocol: protocol},
			Product: testProduct,
			Local:   local,
		},
		Dir:  "d",
		File: regexp.MustCompile(file),
	}
}

func centersOf(s copySet) []string {
	var out []string
	for _, t := range s.targets {
		out = append(out, t.Offering.Center+"@"+t.Host())
	}
	return out
}

// Each pair of neighbours in the wanted order is decided by exactly one key,
// and the input is shuffled against it, so dropping any one comparison from
// buildCopySets changes the result.
func TestCopySetOrder(t *testing.T) {
	targets := []plan.Target{
		target("AAA", "ftp://down.test", "ftp", false, "f"),
		target("DDD", "ftp://b.test", "ftp", false, "f"),
		target("BBB", "ftp://y.test", "ftps", false, "f"),
		target("DDD", "ftp://a.test", "ftp", false, "f"),
		target("CCC", "ftp://z.test", "ftp", false, "f"),
		// The workspace is down and its center sorts last: only the local key
		// keeps it first.
		target("ZZZ", "/data", "file", true, "f"),
	}
	down := func(addr string) bool { return addr == "ftp://down.test" || addr == "/data" }

	sets := buildCopySets(targets, down)
	if len(sets) != 1 {
		t.Fatalf("got %d copy sets, want 1", len(sets))
	}
	want := []string{
		"ZZZ@/data",           // local first, though down and last by center
		"CCC@ftp://z.test",    // not down beats the down AAA
		"DDD@ftp://a.test",    // center before address
		"DDD@ftp://b.test",    // address breaks the tie
		"BBB@ftp://y.test",    // ftps after ftp, though BBB sorts first
		"AAA@ftp://down.test", // down goes last (walkCopySet then skips it)
	}
	if got := centersOf(sets[0]); !slices.Equal(got, want) {
		t.Errorf("order\n got %v\nwant %v", got, want)
	}
}

func TestCopySetsGroupByFileAndKeepFirstAppearance(t *testing.T) {
	targets := []plan.Target{
		target("BBB", "ftp://b.test", "ftp", false, "second"),
		target("AAA", "ftp://a.test", "ftp", false, "first"),
		target("CCC", "ftp://c.test", "ftp", false, "second"),
		{Offering: target("EEE", "ftp://e.test", "ftp", false, "x").Offering}, // no Dir
	}
	sets := buildCopySets(targets, nil) // nil down: every host reachable
	if len(sets) != 2 {
		t.Fatalf("got %d copy sets, want 2", len(sets))
	}
	if got, want := centersOf(sets[0]), []string{"BBB@ftp://b.test", "CCC@ftp://c.test"}; !slices.Equal(got, want) {
		t.Errorf("first set %v, want %v", got, want)
	}
	if got, want := centersOf(sets[1]), []string{"AAA@ftp://a.test"}; !slices.Equal(got, want) {
		t.Errorf("second set %v, want %v", got, want)
	}
}
