package plan

import (
	"sort"

	"github.com/EarthScope/GNSSomellier-Go/internal/tmpl"
)

// Bindings is a two-level view of the field values bound for one target.
//
// A request binds around 33 date-derived fields that are identical for every
// target planned from it, plus a handful of per-target values from product pins
// and expansion axes. Copying the shared half into each of a few hundred
// targets is what made planning allocation-heavy; layering instead keeps the
// per-target map to the few entries that actually differ.
//
// The zero value is not useful; construct with newBindings.
type Bindings struct {
	shared tmpl.Values // date-derived, owned by the request
	own    tmpl.Values // pins and axis values for this target
}

func newBindings(shared tmpl.Values, own tmpl.Values) Bindings {
	return Bindings{shared: shared, own: own}
}

// Lookup implements tmpl.Binder. Target-specific values shadow shared ones, so
// a center that pins a field the request also computes gets its pinned value.
func (b Bindings) Lookup(field string) (string, bool) {
	if v, ok := b.own[field]; ok {
		return v, true
	}
	v, ok := b.shared[field]
	return v, ok
}

// Get returns a bound value, or "" when the field is unbound.
func (b Bindings) Get(field string) string {
	v, _ := b.Lookup(field)
	return v
}

// Own returns only the values specific to this target — the product pins and
// expansion axis values. Callers reporting "which parameters produced this
// result" want these, not the date arithmetic.
func (b Bindings) Own() map[string]string { return b.own }

// Map flattens both levels into a new map. Only for callers that need a plain
// map, such as JSON output; it allocates.
func (b Bindings) Map() map[string]string {
	out := make(map[string]string, len(b.shared)+len(b.own))
	for k, v := range b.shared {
		out[k] = v
	}
	for k, v := range b.own {
		out[k] = v
	}
	return out
}

// Fields returns every bound field name, sorted.
func (b Bindings) Fields() []string {
	out := make([]string, 0, len(b.shared)+len(b.own))
	for k := range b.shared {
		out = append(out, k)
	}
	for k := range b.own {
		if _, dup := b.shared[k]; !dup {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
