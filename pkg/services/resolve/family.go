package resolve

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
)

// Family is one assignment of values to a bundle's coherence fields, such as
// AAA=COD, TTT=FIN, PPP=OPS. A file belongs to the family its own values for
// those fields name, and a bundle resolves to exactly one family.
//
// The zero Family is no family.
type Family struct {
	// Fields are the coherence fields, as the catalog names them, in the
	// bundle's order.
	Fields []string
	// Values holds one value per field. A field the files do not have is "".
	Values []string
}

// familyOf is the family a file with values belongs to.
func familyOf(fields []string, values map[string]string) Family {
	vs := make([]string, len(fields))
	for i, f := range fields {
		vs[i] = values[f]
	}
	return Family{Fields: fields, Values: vs}
}

// IsZero reports whether f is no family.
func (f Family) IsZero() bool { return len(f.Fields) == 0 }

// Value returns the family's value for field, and whether field is one of its
// coherence fields.
func (f Family) Value(field string) (string, bool) {
	if i := slices.Index(f.Fields, field); i >= 0 {
		return f.Values[i], true
	}
	return "", false
}

// String prints the family as its values in order, such as COD/FIN/OPS.
func (f Family) String() string { return strings.Join(f.Values, "/") }

// Pin narrows q to files of this family. A field the family has no value for
// is left as q has it.
func (f Family) Pin(q query.Query) query.Query {
	q.Where = maps.Clone(q.Where)
	if q.Where == nil {
		q.Where = map[string][]string{}
	}
	for i, v := range f.Values {
		if v != "" {
			q.Where[f.Fields[i]] = []string{v}
		}
	}
	return q
}

// key identifies f among the families of one bundle.
func (f Family) key() string { return strings.Join(f.Values, "\x00") }

// Member is one bundle member's candidates, as Choose takes them.
type Member struct {
	// Product names the member, for explanations.
	Product string
	// Required is false for a member a family may lack.
	Required bool
	// Candidates are the files found for it, best first.
	Candidates []search.Result
}

// Choice is a bundle's candidates grouped by family, with the families ranked.
// Choose makes one; it does no I/O.
type Choice struct {
	fields  []string
	prefs   []search.Preference
	members []Member
	// cands[i][key] are member i's candidates in that family, best first.
	cands []map[string][]search.Result
	// seen holds every family any member has a candidate in, by key.
	seen map[string]Family
}

// Choose groups each member's candidates by their values for the coherence
// fields, and ranks the families by prefs, in order. Only a preference on a
// coherence field can tell families apart; the others are ignored. Families
// that rank the same are ordered by their values, so the order is total.
func Choose(fields []string, prefs []search.Preference, members []Member) Choice {
	c := Choice{
		fields:  fields,
		prefs:   prefs,
		members: members,
		cands:   make([]map[string][]search.Result, len(members)),
		seen:    map[string]Family{},
	}
	for i, m := range members {
		c.cands[i] = map[string][]search.Result{}
		for _, r := range m.Candidates {
			f := familyOf(fields, r.Values)
			k := f.key()
			c.cands[i][k] = append(c.cands[i][k], r)
			c.seen[k] = f
		}
	}
	return c
}

// Families returns the families every required member has a candidate in,
// best first. With no required member, it returns every family seen.
func (c Choice) Families() []Family {
	var out []Family
	for k, f := range c.seen {
		if c.whole(k) {
			out = append(out, f)
		}
	}
	c.sort(out)
	return out
}

// Candidates returns member i's candidates in family f, best first.
func (c Choice) Candidates(i int, f Family) []search.Result { return c.cands[i][f.key()] }

// Closest returns the best-ranked family any member was found in, and the
// required products it lacks. It explains why no family is whole; with
// nothing found, it returns the zero Family.
func (c Choice) Closest() (Family, []string) {
	fams := slices.Collect(maps.Values(c.seen))
	if len(fams) == 0 {
		return Family{}, nil
	}
	c.sort(fams)
	best := fams[0]
	var lacks []string
	for i, m := range c.members {
		if m.Required && len(c.cands[i][best.key()]) == 0 {
			lacks = append(lacks, m.Product)
		}
	}
	return best, lacks
}

// whole reports whether every required member has a candidate in the family
// with key k.
func (c Choice) whole(k string) bool {
	for i, m := range c.members {
		if m.Required && len(c.cands[i][k]) == 0 {
			return false
		}
	}
	return true
}

// sort orders fams best first.
func (c Choice) sort(fams []Family) {
	rank := func(f Family) []int {
		var out []int
		for _, p := range c.prefs {
			if v, ok := f.Value(p.Field); ok {
				out = append(out, p.Position(v))
			}
		}
		return out
	}
	slices.SortFunc(fams, func(a, b Family) int {
		return cmp.Or(slices.Compare(rank(a), rank(b)), cmp.Compare(a.key(), b.key()))
	})
}
