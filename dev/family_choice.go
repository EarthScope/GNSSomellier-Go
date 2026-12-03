//go:build ignore

// family_choice checks how a bundle chooses its family, with made-up
// candidates and no network: resolve.Choose, resolve.Family and
// search.Preference.Position. It prints one line per check and exits 1 if
// any fails.
//
//	go run dev/family_choice.go
package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
)

var coherence = []string{"AAA", "TTT", "PPP"}

// file is a candidate with values given as "AAA=COD TTT=FIN ...".
func file(name, values string) search.Result {
	vs := map[string]string{}
	for _, kv := range strings.Fields(values) {
		k, v, _ := strings.Cut(kv, "=")
		vs[k] = v
	}
	return search.Result{Filename: name, Values: vs}
}

func member(product string, required bool, cands ...search.Result) resolve.Member {
	return resolve.Member{Product: product, Required: required, Candidates: cands}
}

func names(fams []resolve.Family) []string {
	out := make([]string, len(fams))
	for i, f := range fams {
		out[i] = f.String()
	}
	return out
}

var failed int

func check(what string, got, want any) {
	g, w := fmt.Sprint(got), fmt.Sprint(want)
	if g == w {
		fmt.Printf("ok    %s: %s\n", what, g)
		return
	}
	failed++
	fmt.Printf("FAIL  %s\n        got  %s\n        want %s\n", what, g, w)
}

func main() {
	prefs := []search.Preference{
		{Field: "AAA", Order: []string{"COD", "GFZ"}},
		{Field: "TTT", Order: []string{"FIN", "RAP"}},
	}

	// A family is kept only if every required member has a candidate in it.
	c := resolve.Choose(coherence, prefs, []resolve.Member{
		member("ORBIT", true, file("o1", "AAA=COD TTT=FIN PPP=MGX"), file("o2", "AAA=GFZ TTT=FIN PPP=MGX")),
		member("CLOCK", true, file("c1", "AAA=GFZ TTT=FIN PPP=MGX")),
	})
	check("only whole families", names(c.Families()), []string{"GFZ/FIN/MGX"})

	// The first preference outranks the second: COD/RAP beats GFZ/FIN.
	c = resolve.Choose(coherence, prefs, []resolve.Member{
		member("ORBIT", true, file("o1", "AAA=GFZ TTT=FIN PPP=MGX"), file("o2", "AAA=COD TTT=RAP PPP=MGX")),
		member("CLOCK", true, file("c1", "AAA=COD TTT=RAP PPP=MGX"), file("c2", "AAA=GFZ TTT=FIN PPP=MGX")),
	})
	check("preferences in order", names(c.Families()), []string{"COD/RAP/MGX", "GFZ/FIN/MGX"})

	// An optional member may be missing from the family taken.
	c = resolve.Choose(coherence, prefs, []resolve.Member{
		member("ORBIT", true, file("o1", "AAA=COD TTT=FIN PPP=MGX")),
		member("BIA", false, file("b1", "AAA=GFZ TTT=FIN PPP=MGX")),
	})
	fams := c.Families()
	// GFZ is not kept: only the optional member has it, and ORBIT is required.
	check("optional member does not rule a family out", names(fams), []string{"COD/FIN/MGX"})
	check("optional member absent from the best family", len(c.Candidates(1, fams[0])), 0)

	// With no whole family, Closest says which required products the best one lacks.
	c = resolve.Choose(coherence, prefs, []resolve.Member{
		member("ORBIT", true, file("o1", "AAA=COD TTT=FIN PPP=MGX")),
		member("CLOCK", true, file("c1", "AAA=GFZ TTT=FIN PPP=MGX")),
		member("ERP", true, file("e1", "AAA=GFZ TTT=FIN PPP=MGX")),
	})
	closest, lacks := c.Closest()
	check("no whole family", len(c.Families()), 0)
	check("closest family", closest, "COD/FIN/MGX")
	check("closest lacks", lacks, []string{"CLOCK", "ERP"})

	nothing, none := resolve.Choose(coherence, prefs, []resolve.Member{member("ORBIT", true)}).Closest()
	check("nothing found: zero closest", nothing.IsZero() && len(none) == 0, true)

	// V is not a coherence field by default: files that differ only in V are
	// one family. With V in the coherence they are two, and neither is whole.
	vMembers := []resolve.Member{
		member("ORBIT", true, file("o1", "AAA=WUM TTT=RTS PPP=MGX V=0")),
		member("CLOCK", true, file("c1", "AAA=WUM TTT=RTS PPP=MGX V=1")),
	}
	check("V ignored when not coherent", names(resolve.Choose(coherence, prefs, vMembers).Families()), []string{"WUM/RTS/MGX"})
	check("V splits families when coherent", len(resolve.Choose(append(slices.Clone(coherence), "V"), prefs, vMembers).Families()), 0)

	// Values compare without regard to case; unranked values sort last and
	// then by their values.
	lower := []search.Preference{{Field: "AAA", Order: []string{"cod"}}}
	c = resolve.Choose(coherence, lower, []resolve.Member{
		member("ORBIT", true, file("o1", "AAA=WUM TTT=FIN PPP=MGX"), file("o2", "AAA=ESA TTT=FIN PPP=MGX"), file("o3", "AAA=COD TTT=FIN PPP=MGX")),
	})
	check("case-insensitive, unranked last by value", names(c.Families()), []string{"COD/FIN/MGX", "ESA/FIN/MGX", "WUM/FIN/MGX"})

	// A preference on a field that is not coherent cannot tell families apart.
	onV := []search.Preference{{Field: "V", Order: []string{"1", "0"}}}
	c = resolve.Choose(coherence, onV, []resolve.Member{
		member("ORBIT", true, file("o1", "AAA=GFZ TTT=FIN PPP=MGX V=1"), file("o2", "AAA=COD TTT=FIN PPP=MGX V=0")),
	})
	check("non-coherent preference ignored", names(c.Families()), []string{"COD/FIN/MGX", "GFZ/FIN/MGX"})

	// Candidates keep the order they were given in, within a family.
	c = resolve.Choose(coherence, prefs, []resolve.Member{
		member("ORBIT", true, file("best", "AAA=COD TTT=FIN PPP=MGX"), file("other", "AAA=GFZ TTT=FIN PPP=MGX"), file("second", "AAA=COD TTT=FIN PPP=MGX")),
	})
	var order []string
	for _, r := range c.Candidates(0, c.Families()[0]) {
		order = append(order, r.Filename)
	}
	check("candidates keep their order", order, []string{"best", "second"})

	// Pin narrows a query to the family, leaving fields it has no value for.
	fam := resolve.Family{Fields: coherence, Values: []string{"COD", "", "MGX"}}
	q := fam.Pin(query.Query{Product: "ORBIT", Where: map[string][]string{"TTT": {"FIN", "RAP"}}})
	check("pin", fmt.Sprint(q.Where), "map[AAA:[COD] PPP:[MGX] TTT:[FIN RAP]]")
	v, ok := fam.Value("PPP")
	check("value of a coherence field", v+fmt.Sprint(ok), "MGXtrue")
	_, ok = fam.Value("V")
	check("value of another field", ok, false)

	// search.Rank uses the same rule as families.
	rs := []search.Result{file("rap", "TTT=rap"), file("ult", "TTT=ULT"), file("fin", "TTT=Fin")}
	search.Rank(rs, []search.Preference{{Field: "TTT", Order: []string{"FIN", "RAP"}}})
	check("Rank by Position", []string{rs[0].Filename, rs[1].Filename, rs[2].Filename}, []string{"fin", "rap", "ult"})

	if failed > 0 {
		fmt.Printf("\n%d checks failed\n", failed)
		os.Exit(1)
	}
	fmt.Println("\nall checks passed")
}
