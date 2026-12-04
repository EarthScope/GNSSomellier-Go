package query

import (
	"sort"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
)

// Bindings is a two-level view of the field values bound for one target.
//
// A query binds the date-derived fields, which are identical for every
// target planned from it, plus a handful of per-target values from product
// pins and expansion axes. Layering keeps each target's own map to the few
// entries that differ, instead of copying the shared half into every target.
//
// The zero value has no bindings.
type Bindings struct {
	shared template.Values // date-derived, owned by the query
	own    template.Values // pins and axis values for this target
}

// Lookup implements template.Binder. Target-specific values shadow shared
// ones, so a center that pins a field the date also determines gets its
// pinned value.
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

// Own returns a copy of the values specific to this target: the product pins
// and expansion axis values. Callers reporting which parameters produced a
// result want these, not the date arithmetic.
func (b Bindings) Own() map[string]string {
	out := make(map[string]string, len(b.own))
	for k, v := range b.own {
		out[k] = v
	}
	return out
}

// Map flattens both levels into a new map.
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
