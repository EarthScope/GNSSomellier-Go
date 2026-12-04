package resolve_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
)

var coherence = []string{"AAA", "TTT", "PPP"}

var acTimeliness = []search.Preference{
	{Field: "AAA", Order: []string{"COD", "GFZ"}},
	{Field: "TTT", Order: []string{"FIN", "RAP"}},
}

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
	out := []string{}
	for _, f := range fams {
		out = append(out, f.String())
	}
	return out
}

func TestChooseFamilies(t *testing.T) {
	tests := []struct {
		name    string
		fields  []string
		prefs   []search.Preference
		members []resolve.Member
		want    []string
	}{
		{
			name:  "only families every required member has",
			prefs: acTimeliness,
			members: []resolve.Member{
				member("ORBIT", true, file("o1", "AAA=COD TTT=FIN PPP=MGX"), file("o2", "AAA=GFZ TTT=FIN PPP=MGX")),
				member("CLOCK", true, file("c1", "AAA=GFZ TTT=FIN PPP=MGX")),
			},
			want: []string{"GFZ/FIN/MGX"},
		},
		{
			name:  "the first preference outranks the second",
			prefs: acTimeliness,
			members: []resolve.Member{
				member("ORBIT", true, file("o1", "AAA=GFZ TTT=FIN PPP=MGX"), file("o2", "AAA=COD TTT=RAP PPP=MGX")),
				member("CLOCK", true, file("c1", "AAA=COD TTT=RAP PPP=MGX"), file("c2", "AAA=GFZ TTT=FIN PPP=MGX")),
			},
			want: []string{"COD/RAP/MGX", "GFZ/FIN/MGX"},
		},
		{
			name:  "an optional member does not rule a family out, nor make one",
			prefs: acTimeliness,
			members: []resolve.Member{
				member("ORBIT", true, file("o1", "AAA=COD TTT=FIN PPP=MGX")),
				member("BIA", false, file("b1", "AAA=GFZ TTT=FIN PPP=MGX")),
			},
			want: []string{"COD/FIN/MGX"},
		},
		{
			name:  "with no required member, every family seen",
			prefs: acTimeliness,
			members: []resolve.Member{
				member("BIA", false, file("b1", "AAA=GFZ TTT=FIN PPP=MGX"), file("b2", "AAA=COD TTT=FIN PPP=MGX")),
			},
			want: []string{"COD/FIN/MGX", "GFZ/FIN/MGX"},
		},
		{
			name:  "V is ignored when it is not a coherence field",
			prefs: acTimeliness,
			members: []resolve.Member{
				member("ORBIT", true, file("o1", "AAA=WUM TTT=RTS PPP=MGX V=0")),
				member("CLOCK", true, file("c1", "AAA=WUM TTT=RTS PPP=MGX V=1")),
			},
			want: []string{"WUM/RTS/MGX"},
		},
		{
			name:   "V splits families when it is a coherence field",
			fields: []string{"AAA", "TTT", "PPP", "V"},
			prefs:  acTimeliness,
			members: []resolve.Member{
				member("ORBIT", true, file("o1", "AAA=WUM TTT=RTS PPP=MGX V=0")),
				member("CLOCK", true, file("c1", "AAA=WUM TTT=RTS PPP=MGX V=1")),
			},
			want: []string{},
		},
		{
			name:  "values compare without case; unranked values sort last, by value",
			prefs: []search.Preference{{Field: "AAA", Order: []string{"cod"}}},
			members: []resolve.Member{
				member("ORBIT", true, file("o1", "AAA=WUM TTT=FIN PPP=MGX"), file("o2", "AAA=ESA TTT=FIN PPP=MGX"), file("o3", "AAA=COD TTT=FIN PPP=MGX")),
			},
			want: []string{"COD/FIN/MGX", "ESA/FIN/MGX", "WUM/FIN/MGX"},
		},
		{
			name:  "a preference on a field that is not coherent is ignored",
			prefs: []search.Preference{{Field: "V", Order: []string{"1", "0"}}},
			members: []resolve.Member{
				member("ORBIT", true, file("o1", "AAA=GFZ TTT=FIN PPP=MGX V=1"), file("o2", "AAA=COD TTT=FIN PPP=MGX V=0")),
			},
			want: []string{"COD/FIN/MGX", "GFZ/FIN/MGX"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fields := tt.fields
			if fields == nil {
				fields = coherence
			}
			got := names(resolve.Choose(fields, tt.prefs, tt.members).Families())
			if !slices.Equal(got, tt.want) {
				t.Errorf("Families() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestChooseCandidatesKeepTheirOrder(t *testing.T) {
	c := resolve.Choose(coherence, acTimeliness, []resolve.Member{
		member("ORBIT", true,
			file("best", "AAA=COD TTT=FIN PPP=MGX"),
			file("other", "AAA=GFZ TTT=FIN PPP=MGX"),
			file("second", "AAA=COD TTT=FIN PPP=MGX")),
		member("BIA", false, file("b", "AAA=GFZ TTT=FIN PPP=MGX")),
	})
	best := c.Families()[0]
	var got []string
	for _, r := range c.Candidates(0, best) {
		got = append(got, r.Filename)
	}
	if want := []string{"best", "second"}; !slices.Equal(got, want) {
		t.Errorf("Candidates(0, %s) = %v, want %v", best, got, want)
	}
	if n := len(c.Candidates(1, best)); n != 0 {
		t.Errorf("optional member has %d candidates in %s, want 0", n, best)
	}
}

func TestChooseClosest(t *testing.T) {
	c := resolve.Choose(coherence, acTimeliness, []resolve.Member{
		member("ORBIT", true, file("o1", "AAA=COD TTT=FIN PPP=MGX")),
		member("CLOCK", true, file("c1", "AAA=GFZ TTT=FIN PPP=MGX")),
		member("ERP", true, file("e1", "AAA=GFZ TTT=FIN PPP=MGX")),
		member("BIA", false),
	})
	if n := len(c.Families()); n != 0 {
		t.Fatalf("Families() has %d, want none", n)
	}
	fam, lacks := c.Closest()
	if fam.String() != "COD/FIN/MGX" {
		t.Errorf("Closest() family = %s, want COD/FIN/MGX", fam)
	}
	if want := []string{"CLOCK", "ERP"}; !slices.Equal(lacks, want) {
		t.Errorf("Closest() lacks = %v, want %v (an optional member is never lacked)", lacks, want)
	}

	fam, lacks = resolve.Choose(coherence, acTimeliness, []resolve.Member{member("ORBIT", true)}).Closest()
	if !fam.IsZero() || lacks != nil {
		t.Errorf("Closest() with nothing found = %v, %v; want the zero Family", fam, lacks)
	}
}

func TestFamily(t *testing.T) {
	fam := resolve.Family{Fields: coherence, Values: []string{"COD", "", "MGX"}}
	if fam.String() != "COD//MGX" {
		t.Errorf("String() = %q", fam.String())
	}
	if v, ok := fam.Value("PPP"); v != "MGX" || !ok {
		t.Errorf(`Value("PPP") = %q, %v`, v, ok)
	}
	if _, ok := fam.Value("V"); ok {
		t.Error(`Value("V") reports a field the family does not have`)
	}
	if fam.IsZero() || !(resolve.Family{}).IsZero() {
		t.Error("IsZero is wrong")
	}

	q := query.Query{Product: "ORBIT", Where: map[string][]string{"TTT": {"FIN", "RAP"}}}
	pinned := fam.Pin(q)
	want := map[string][]string{"AAA": {"COD"}, "PPP": {"MGX"}, "TTT": {"FIN", "RAP"}}
	if !reflect.DeepEqual(pinned.Where, want) {
		t.Errorf("Pin().Where = %v, want %v (an empty value leaves the field as it was)", pinned.Where, want)
	}
	if len(q.Where) != 1 {
		t.Errorf("Pin changed the query it was given: %v", q.Where)
	}
}
