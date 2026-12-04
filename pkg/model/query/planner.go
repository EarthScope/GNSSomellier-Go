// Package query turns a question about a product into the places to look for
// it: one SearchTarget per directory to list and filename pattern to match.
//
// Planning is pure computation over a compiled catalog. It contacts no server
// and reads no file. Plan looks on the centers' servers; PlanLocal looks for
// the same files in a local cache directory given as an argument.
//
// Example. Plan where CODE's final orbit for a day would be, on the servers and
// in a local directory:
//
//	planner := query.NewPlanner(cat)
//	q := query.Query{
//		Product: "ORBIT",
//		Date:    time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC),
//		Where:   map[string][]string{"TTT": {"FIN"}, "AAA": {"COD"}}, // field codes
//	}
//	targets, err := planner.Plan(q)
//	for _, t := range targets {
//		fmt.Println(t.Source, t.Server.URL(), t.Dir, t.Prefix)
//		// CDDIS ftps://gdc.cddis.eosdis.nasa.gov gnss/products/2349/ COD
//	}
//	local, err := planner.PlanLocal(q, "/data/gnss")
//
// The Classifier goes the other way, from a filename to its product:
//
//	c, err := query.NewClassifier(cat)
//	m, ok := c.Classify("COD0OPSFIN_20250150000_01D_05M_ORB.SP3.gz", nil)
//	// ok == true, m.Product.ID() == "ORBIT", m.Values["AAA"] == "COD"
package query

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
)

// Query describes what to look for.
type Query struct {
	// Product is the catalog product ID, e.g. "ORBIT". Required.
	Product string
	// Date is the processing date. Required.
	Date time.Time

	// Versions and Variants restrict which product variants to plan for.
	// Empty means all.
	Versions []string
	Variants []string

	// Where hard-filters field values. A center that serves none of the
	// listed values for a field is left out entirely.
	Where map[string][]string

	// Centers restricts the search to these center IDs. Empty means all.
	Centers []string
}

// SearchTarget is one place a product may be: a directory on a server, and
// the pattern that identifies matching files in it.
type SearchTarget struct {
	// Offering is the center's declaration this target was planned from.
	Offering catalog.Offering
	// Source names where the target looks: the center's ID, or LocalSource
	// for a target PlanLocal made.
	Source string
	// Server is the server to look on.
	Server catalog.Server
	// Dir is the directory to look in, relative to the server.
	Dir string
	// File matches candidate filenames in Dir. Fields the query leaves
	// unbound appear as named capture groups.
	File *regexp.Regexp
	// Prefix is the literal text every matching filename starts with, for a
	// server that can filter a listing by prefix. It may be empty.
	Prefix string
	// Name is the file's name when every field is bound: a matching file is
	// called exactly this, or this plus a compression suffix (see
	// template.CompressionSuffixes). Such a target could be fetched without a
	// listing. It is empty when File can match more than one name.
	Name string
	// Values holds the field values bound for this target.
	Values Bindings
}

// Key identifies the file a target looks for: the product variant and the
// filename pattern. Targets with the same Key are copies of one file on
// different servers.
func (t SearchTarget) Key() string {
	return t.Offering.Product.Key() + "\x00" + t.File.String()
}

// Planner plans queries against a catalog. It is safe for concurrent use.
type Planner struct {
	cat *catalog.Catalog

	// rxCache memoises compiled filename matchers. Centers that serve the
	// same product with the same pins produce identical patterns, and a date
	// range re-plans the same shapes for every day in it.
	rxCache sync.Map // string -> *regexp.Regexp
}

// NewPlanner returns a Planner over cat.
func NewPlanner(cat *catalog.Catalog) *Planner { return &Planner{cat: cat} }

// Plan expands q into search targets: one per combination of the values each
// center serves, narrowed by q.Where. They come in center order (by ID), then
// the order each center declares its offerings.
//
// An unknown product or center is an error, so that a misspelling does not
// read as "nothing there today". A known product that no center serves gives
// no targets and no error.
func (p *Planner) Plan(q Query) ([]SearchTarget, error) {
	if q.Product == "" {
		return nil, fmt.Errorf("query: no product named")
	}
	if q.Date.IsZero() {
		return nil, fmt.Errorf("query: no date given")
	}
	if len(p.cat.Product(q.Product)) == 0 {
		return nil, fmt.Errorf("query: unknown product %q", q.Product)
	}
	for _, id := range q.Centers {
		if _, ok := p.cat.Center(id); !ok {
			return nil, fmt.Errorf("query: unknown center %q (known: %v)", id, p.centerIDs())
		}
	}

	// Date-derived fields: computed once, shared by every target.
	computed := p.cat.Parameters().Bind(q.Date)

	var out []SearchTarget
	for _, o := range p.cat.Offerings("", q.Product) {
		if len(q.Centers) > 0 && !slices.Contains(q.Centers, o.Center()) {
			continue
		}
		if len(q.Versions) > 0 && !slices.Contains(q.Versions, o.Product.Version()) {
			continue
		}
		if len(q.Variants) > 0 && !slices.Contains(q.Variants, o.Product.Variant()) {
			continue
		}
		pins := o.Product.Pins()
		// A query that contradicts a value the product itself pins can never
		// match; drop the offering without expanding anything.
		if contradictsPins(pins, q.Where) {
			continue
		}
		axes, ok := axesOf(o, pins, q.Where)
		if !ok {
			continue
		}
		out = append(out, p.expand(o, pins, axes, computed)...)
	}
	return out, nil
}

// LocalSource is the Source of a search target, and of a result, that is in
// a local cache directory and not on a center's server.
const LocalSource = "local"

// PlanLocal plans q against the local cache directory dir instead of the
// centers: for each file q could find on a server, one target looking for
// the same filename in the directory the catalog's layouts store that
// product in, under dir. Copies of one file on many servers share one local
// target. A product no layout stores has none.
//
// The directory is searched as a server whose protocol is File, so the same
// finder and ranking serve "is it already on disk?" and "which center has
// it?". Planning it reads nothing: dir need not exist.
func (p *Planner) PlanLocal(q Query, dir string) ([]SearchTarget, error) {
	if dir == "" {
		return nil, fmt.Errorf("query: no local directory given")
	}
	if strings.Contains(dir, "://") {
		return nil, fmt.Errorf("query: %q is not a local directory", dir)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	remote, err := p.Plan(q)
	if err != nil {
		return nil, err
	}
	home, ok := p.cat.Layouts().Home(q.Product)
	if !ok {
		return nil, nil
	}
	srv := catalog.Server{
		ID: LocalSource, Name: "local directory",
		Protocol: catalog.File, Base: abs, MaxConns: catalog.DefaultMaxConns,
	}
	var out []SearchTarget
	seen := map[string]bool{}
	for _, t := range remote {
		t.Source, t.Server = LocalSource, srv
		t.Dir = home.Dir(t.Values)
		key := t.Dir + "\x00" + t.Key()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, t)
	}
	return out, nil
}

func (p *Planner) centerIDs() []string {
	centers := p.cat.Centers()
	ids := make([]string, len(centers))
	for i, c := range centers {
		ids[i] = c.ID()
	}
	return ids
}

// axis is one field and the values to expand it over.
type axis struct {
	name   string
	values []string
}

// axesOf computes the expansion axes for an offering under the query's
// constraints, narrowing each field the center enumerates by any matching
// filter. It reports false when a constraint rules the offering out.
func axesOf(o catalog.Offering, pins map[string]string, where map[string][]string) ([]axis, bool) {
	pinned := o.Pinned()
	out := make([]axis, 0, len(pinned))
	covered := make(map[string]bool, len(pinned))

	for _, name := range pinned {
		covered[name] = true
		vals := o.Values(name)
		if want := where[name]; len(want) > 0 {
			vals = intersect(vals, want)
			if len(vals) == 0 {
				// This center serves none of the requested values.
				return nil, false
			}
		}
		out = append(out, axis{name, vals})
	}

	// A constraint on a field the center does not enumerate still narrows the
	// filename, so it becomes an axis of its own.
	//
	// Only fields the templates reference are expanded. Expanding one that
	// appears in neither would produce identical targets.
	referenced := append(o.Product.Filename().Fields(), o.Directory().Fields()...)
	extra := make([]string, 0, len(where))
	for name, want := range where {
		if covered[name] || len(want) == 0 {
			continue
		}
		if _, pinned := pins[name]; pinned {
			continue // already handled by contradictsPins
		}
		if slices.Contains(referenced, name) {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra) // deterministic target order
	for _, name := range extra {
		out = append(out, axis{name, where[name]})
	}
	return out, true
}

// expand walks every combination of the axes, emitting one target each. The
// first axis varies slowest.
func (p *Planner) expand(o catalog.Offering, pins map[string]string, axes []axis, computed template.Values) []SearchTarget {
	n := 1
	for _, a := range axes {
		n *= len(a.values)
	}
	if n == 0 {
		return nil
	}

	srv, dir, filename := o.Server(), o.Directory(), o.Product.Filename()
	out := make([]SearchTarget, 0, n)
	idx := make([]int, len(axes))
	for {
		// Only the pins and axis values are per-target; the date-derived
		// fields stay shared behind Bindings.
		own := make(template.Values, len(pins)+len(axes))
		for k, v := range pins {
			own[k] = v
		}
		for i, a := range axes {
			own[a.name] = a.values[idx[i]]
		}
		bind := Bindings{shared: computed, own: own}

		if rx, err := p.filenameRegex(o.Product, filename, bind); err == nil {
			t := SearchTarget{Offering: o, Source: o.Center(), Server: srv, File: rx, Values: bind}
			t.Dir, _ = dir.Render(bind)
			var whole bool
			if t.Prefix, whole = filename.Prefix(bind); whole {
				t.Name = t.Prefix
			}
			out = append(out, t)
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

// filenameRegex compiles, or reuses, the matcher for a product under bind.
//
// The key is the product variant plus the bound values of the fields its
// filename references. Fields the filename does not use cannot change the
// matcher, so unrelated bindings still share one.
func (p *Planner) filenameRegex(prod catalog.Product, filename template.Template, bind Bindings) (*regexp.Regexp, error) {
	key := make([]byte, 0, 64)
	key = append(key, prod.Key()...)
	for _, f := range filename.Fields() {
		key = append(key, '\x1f')
		key = append(key, f...)
		key = append(key, '=')
		if v, ok := bind.Lookup(f); ok {
			key = append(key, v...)
		}
	}
	if v, ok := p.rxCache.Load(string(key)); ok {
		return v.(*regexp.Regexp), nil
	}
	rx, err := filename.Regex(bind, prod.Pattern)
	if err != nil {
		return nil, err
	}
	p.rxCache.Store(string(key), rx)
	return rx, nil
}

// contradictsPins reports whether any constraint excludes the value a product
// pins a field to.
func contradictsPins(pins map[string]string, where map[string][]string) bool {
	for name, want := range where {
		if len(want) == 0 {
			continue
		}
		if have, ok := pins[name]; ok && !slices.Contains(want, have) {
			return true
		}
	}
	return false
}

// intersect returns the values of have that are in want, in have's order.
func intersect(have, want []string) []string {
	out := make([]string, 0, len(have))
	for _, h := range have {
		if slices.Contains(want, h) {
			out = append(out, h)
		}
	}
	return out
}
