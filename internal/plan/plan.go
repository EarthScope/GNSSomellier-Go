// Package plan turns a query into the set of concrete directories to list and
// filename patterns to match.
//
// Planning is pure computation: no network, no filesystem, no mutation of the
// catalog. That is the main structural difference from the Python
// SearchPlanner, which deep-copies every product template and every search
// target it touches (30 ms and ~1300 pydantic clones for a single ORBIT query)
// and mutates parameter objects in place as it goes.
//
// Two things make this cheap:
//
//   - Date-derived fields are evaluated once per request, not once per template.
//   - Pin combinations are narrowed by the caller's constraints *before* the
//     cartesian product is taken, so a TTT=FIN query never materialises the RAP
//     and ULT branches.
package plan

import (
	"fmt"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/catalog"
	"github.com/EarthScope/GNSSomellier-Go/internal/tmpl"
)

// Request describes what to look for.
type Request struct {
	// Product is the catalog product name, e.g. "ORBIT". Required.
	Product string
	// Date is the processing date. Required.
	Date time.Time

	// Versions and Variants restrict which resolved product variants to plan
	// for. Empty means all.
	Versions []string
	Variants []string

	// Where hard-filters field values. A center that pins the field to
	// something outside the listed values is dropped entirely.
	Where map[string][]string

	// Centers restricts the search to these center ids. Empty means all.
	Centers []string

	// Locals restricts the search to these workspace aliases. Empty means all
	// registered workspaces; SkipLocal excludes them entirely.
	Locals []string
	// SkipLocal omits workspace offerings, for a deliberately remote-only
	// search.
	SkipLocal bool
	// SkipRemote omits center offerings, answering "is this already on disk?"
	// without touching the network.
	SkipRemote bool
}

// Target is one directory to list plus the pattern that identifies matching
// files in it.
type Target struct {
	Offering *catalog.Offering

	// Dir is the rendered directory path.
	Dir string
	// File matches candidate filenames in Dir. Fields left unbound by the
	// request appear as named capture groups.
	File *regexp.Regexp
	// Values holds the field values bound for this target.
	Values Bindings
}

// Host returns the server address to list Dir on.
func (t *Target) Host() string { return t.Offering.Server.Hostname }

// Protocol returns the transport protocol for the target's server.
func (t *Target) Protocol() string { return t.Offering.Server.Protocol }

// LocalProvider supplies workspace-backed offerings. Implemented by
// workspace.Workspace; kept as an interface so the planner does not depend on
// storage registration.
type LocalProvider interface {
	// Offerings returns the local offerings for a product.
	Offerings(productID string) []*catalog.Offering
	// Aliases returns every registered workspace alias.
	Aliases() []string
}

// Planner plans requests against a catalog. It is safe for concurrent use.
type Planner struct {
	cat    *catalog.Catalog
	locals LocalProvider

	// rxCache memoises compiled filename matchers. Centers that serve the same
	// product with the same pins produce identical patterns, and a date-range
	// query re-plans the same shapes for every day in the range.
	rxCache sync.Map // string -> *regexp.Regexp
}

// New returns a Planner over cat.
func New(cat *catalog.Catalog) *Planner { return &Planner{cat: cat} }

// WithLocals returns a Planner that also plans against local storage. Local
// offerings are planned first so that ranking sees on-disk files ahead of any
// remote source.
func (p *Planner) WithLocals(l LocalProvider) *Planner {
	return &Planner{cat: p.cat, locals: l}
}

// Catalog returns the underlying catalog.
func (p *Planner) Catalog() *catalog.Catalog { return p.cat }

// Plan expands req into targets.
//
// An unknown product is an error. An unknown center id in req.Centers is also
// an error — the Python planner silently returns nothing, which reads as "this
// center has no data today" rather than "you misspelled the center".
func (p *Planner) Plan(req Request) ([]Target, error) {
	if req.Product == "" {
		return nil, fmt.Errorf("plan: no product named")
	}
	if req.Date.IsZero() {
		return nil, fmt.Errorf("plan: no date given")
	}
	if len(p.cat.Variants(req.Product)) == 0 {
		return nil, fmt.Errorf("plan: unknown product %q", req.Product)
	}

	// Local offerings come first so that, at equal rank, an on-disk copy is
	// preferred over a download.
	var offerings []*catalog.Offering
	if p.locals != nil && !req.SkipLocal {
		wantLocal, err := localFilter(p.locals, req.Locals)
		if err != nil {
			return nil, err
		}
		for _, o := range p.locals.Offerings(req.Product) {
			if wantLocal == nil || wantLocal[o.Center] {
				offerings = append(offerings, o)
			}
		}
	}
	if !req.SkipRemote {
		offerings = append(offerings, p.cat.Offerings(req.Product)...)
	}
	if len(offerings) == 0 {
		return nil, nil // known product, nothing serves it
	}

	wantCenter, err := p.centerFilter(req.Centers)
	if err != nil {
		return nil, err
	}
	wantVersion := set(req.Versions)
	wantVariant := set(req.Variants)

	// Date-derived fields: computed once, shared by every target.
	computed := p.cat.Fields.Bind(req.Date)

	var out []Target
	for _, o := range offerings {
		// Centers filters remote centers only; workspaces are selected with
		// Locals, so naming a center does not implicitly disable local lookup.
		if wantCenter != nil && !o.Local && !wantCenter[o.Center] {
			continue
		}
		if wantVersion != nil && !wantVersion[o.Product.Version] {
			continue
		}
		if wantVariant != nil && !wantVariant[o.Product.Variant] {
			continue
		}
		// A request that contradicts a value the product itself pins can never
		// match; drop the offering without expanding anything.
		if contradictsPins(o.Product.Pins, req.Where) {
			continue
		}
		axes, ok := p.axes(o, req.Where)
		if !ok {
			continue
		}
		out = append(out, p.expand(o, axes, computed)...)
	}
	return out, nil
}

// axis is one field and the values to expand it over.
type axis struct {
	name   string
	values []string
}

// axes computes the expansion axes for an offering under the request's
// constraints, narrowing each center pin group by any matching filter.
//
// The bool result is false when a constraint eliminates the offering outright,
// which lets the caller skip it without allocating.
func (p *Planner) axes(o *catalog.Offering, where map[string][]string) ([]axis, bool) {
	out := make([]axis, 0, len(o.Groups))
	covered := make(map[string]bool, len(o.Groups))

	for _, g := range o.Groups {
		covered[g.Name] = true
		vals := g.Values
		if want, ok := where[g.Name]; ok && len(want) > 0 {
			vals = intersect(g.Values, want)
			if len(vals) == 0 {
				// This center does not serve any requested value.
				return nil, false
			}
		}
		out = append(out, axis{g.Name, vals})
	}

	// Constraints on fields the center does not pin still narrow the filename,
	// so they become axes of their own.
	//
	// Only fields the templates actually reference are expanded. Expanding one
	// that appears in neither template would produce N identical targets that
	// differ in nothing observable.
	extra := make([]string, 0, len(where))
	for name := range where {
		if covered[name] || len(where[name]) == 0 {
			continue
		}
		if _, pinned := o.Product.Pins[name]; pinned {
			continue // already handled by contradictsPins
		}
		if references(o, name) {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra) // deterministic target order
	for _, name := range extra {
		out = append(out, axis{name, where[name]})
	}
	return out, true
}

// references reports whether either of the offering's templates uses field.
func references(o *catalog.Offering, field string) bool {
	for _, f := range o.Product.Filename.Fields() {
		if f == field {
			return true
		}
	}
	for _, f := range o.Dir.Fields() {
		if f == field {
			return true
		}
	}
	return false
}

// expand walks the cartesian product of axes, emitting one Target per
// combination.
func (p *Planner) expand(o *catalog.Offering, axes []axis, computed tmpl.Values) []Target {
	n := 1
	for _, a := range axes {
		n *= len(a.values)
	}
	if n == 0 {
		return nil
	}

	out := make([]Target, 0, n)
	idx := make([]int, len(axes))
	for {
		// Only the pins and axis values are per-target; the date-derived fields
		// stay shared behind Bindings.
		own := make(tmpl.Values, len(o.Product.Pins)+len(axes))
		for k, v := range o.Product.Pins {
			own[k] = v
		}
		for i, a := range axes {
			own[a.name] = a.values[idx[i]]
		}

		bind := newBindings(computed, own)
		dir, _ := o.Dir.Render(bind)
		rx, err := p.filenameRegex(o.Product, bind)
		if err == nil {
			out = append(out, Target{Offering: o, Dir: dir, File: rx, Values: bind})
		}

		// Odometer increment over the axes.
		i := len(axes) - 1
		for ; i >= 0; i-- {
			idx[i]++
			if idx[i] < len(axes[i].values) {
				break
			}
			idx[i] = 0
		}
		if i < 0 {
			break
		}
	}
	return out
}

// filenameRegex compiles (or reuses) the matcher for a product under bind.
func (p *Planner) filenameRegex(prod *catalog.Product, bind Bindings) (*regexp.Regexp, error) {
	key := regexKey(prod, bind)
	if v, ok := p.rxCache.Load(key); ok {
		return v.(*regexp.Regexp), nil
	}
	rx, err := prod.Filename.Regex(bind, prod.Pattern)
	if err != nil {
		return nil, err
	}
	p.rxCache.Store(key, rx)
	return rx, nil
}

// regexKey identifies a compiled matcher by product plus the bound values of
// the fields its filename template references. Fields the template does not use
// cannot change the regex and are excluded, so unrelated bindings still hit the
// cache.
func regexKey(prod *catalog.Product, bind Bindings) string {
	buf := make([]byte, 0, 64)
	buf = append(buf, prod.Key()...)
	for _, f := range prod.Filename.Fields() {
		buf = append(buf, '\x1f')
		buf = append(buf, f...)
		buf = append(buf, '=')
		if v, ok := bind.Lookup(f); ok {
			buf = append(buf, v...)
		}
	}
	return string(buf)
}

// centerFilter validates requested center ids and returns a lookup set, or nil
// for "all centers".
func (p *Planner) centerFilter(ids []string) (map[string]bool, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if _, ok := p.cat.Center(id); !ok {
			return nil, fmt.Errorf("plan: unknown center %q (known: %v)", id, p.cat.CenterIDs())
		}
		out[id] = true
	}
	return out, nil
}

// localFilter validates requested workspace aliases and returns a lookup set,
// or nil for "all workspaces".
func localFilter(l LocalProvider, ids []string) (map[string]bool, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	known := l.Aliases()
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !contains(known, id) {
			return nil, fmt.Errorf("plan: unknown workspace %q (known: %v)", id, known)
		}
		out[id] = true
	}
	return out, nil
}

// contradictsPins reports whether any constraint excludes every value a pinned
// field could take.
func contradictsPins(pins map[string]string, where map[string][]string) bool {
	for name, want := range where {
		if len(want) == 0 {
			continue
		}
		if have, ok := pins[name]; ok && !contains(want, have) {
			return true
		}
	}
	return false
}

func intersect(have, want []string) []string {
	out := make([]string, 0, len(have))
	for _, h := range have {
		if contains(want, h) {
			out = append(out, h)
		}
	}
	return out
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func set(xs []string) map[string]bool {
	if len(xs) == 0 {
		return nil
	}
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}
