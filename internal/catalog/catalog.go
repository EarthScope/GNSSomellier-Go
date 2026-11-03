// Package catalog resolves the YAML specifications into one immutable, indexed
// structure in a single pass.
//
// The Python implementation resolves in three stages, each materialising a full
// copy of the one below it:
//
//	FormatCatalog   format × version × variant  -> Product
//	ProductCatalog  product × version × variant -> Product   (re-materialised)
//	ResourceCatalog center × product × pin-combo -> SearchTarget (cartesian, deep-copied)
//
// That produces 981 fully expanded SearchTargets at import time, and every
// subsequent query deep-copies the ones it touches. Here there is one pass:
//
//	Fields + Formats + Products -> []*Product   (shared, never copied)
//	Products + Centers          -> []*Offering  (holds *Product + unexpanded pin groups)
//
// Pin combinations are deliberately *not* expanded at build time. Expansion
// happens during planning, after the caller's constraints have been applied, so
// a query for TTT=FIN never materialises the RAP and ULT combinations at all.
package catalog

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/EarthScope/GNSSomellier-Go/internal/spec"
	"github.com/EarthScope/GNSSomellier-Go/internal/tmpl"
)

// Product is a resolved product template. One Product is shared by every
// Offering that serves it; it is immutable after Build.
type Product struct {
	// ID is the catalog product name, e.g. "ORBIT".
	ID      string
	Format  string
	Version string
	Variant string
	Desc    string

	// Filename is the compiled filename template.
	Filename tmpl.Template

	// Pins are field values fixed by the product spec itself.
	Pins map[string]string
	// patterns overrides the global field pattern for this product, from
	// regex-valued constraints and format-level pattern overrides.
	patterns map[string]string

	fields *Fields
}

// Pattern returns the effective regex for a field: the product's override if it
// has one, otherwise the global declaration.
func (p *Product) Pattern(field string) string {
	if s, ok := p.patterns[field]; ok {
		return s
	}
	return p.fields.Pattern(field)
}

// Key identifies the product variant.
func (p *Product) Key() string {
	return p.ID + "/" + p.Version + "/" + p.Variant
}

// PinGroup is one field and the set of values a center serves for it.
type PinGroup struct {
	Name   string
	Values []string
}

// Offering is a product served by one server at one directory template.
//
// This is the unit the planner filters. It replaces the fully expanded
// SearchTarget list: the cartesian product over Groups is applied lazily.
type Offering struct {
	Center   string
	Server   *spec.Server
	Product  *Product
	Dir      tmpl.Template
	Groups   []PinGroup
	Checksum string

	// Local marks offerings backed by a workspace directory rather than a
	// remote center. Local offerings sort ahead of remote ones.
	Local bool
}

// Combinations reports how many pin combinations the offering expands to.
func (o *Offering) Combinations() int {
	n := 1
	for _, g := range o.Groups {
		n *= len(g.Values)
	}
	return n
}

// Center is a data center's identity and endpoints.
type Center struct {
	ID       string
	Name     string
	Desc     string
	Website  string
	Servers  []spec.Server
	Products []string // sorted product IDs offered
}

// Catalog is the resolved, immutable specification set.
type Catalog struct {
	Fields *Fields

	products  map[string][]*Product
	offerings []*Offering
	byProduct map[string][]*Offering
	centers   map[string]*Center

	productIDs []string
	centerIDs  []string

	matcher []matchEntry
}

// Options collects the decoded specs that Build resolves.
type Options struct {
	Params   []*spec.ParamSpec
	Formats  []*spec.FormatSpec
	Products []*spec.ProductSpec
	Centers  []*spec.CenterSpec
}

// regexMeta detects a constraint value that is a pattern rather than a literal.
var regexMeta = regexp.MustCompile(`[\[\]\\(){}|*+?^$]`)

// Build resolves every spec into a Catalog.
//
// Failures are reported with the offending spec file and entry. Unlike the
// Python loader, an offering that names a product or server that does not exist
// is a hard error rather than a silently skipped entry — a typo in a center YAML
// should not quietly remove a center's products from every future query.
func Build(o Options) (*Catalog, error) {
	fields, err := NewFields(o.Params...)
	if err != nil {
		return nil, err
	}

	c := &Catalog{
		Fields:    fields,
		products:  make(map[string][]*Product),
		byProduct: make(map[string][]*Offering),
		centers:   make(map[string]*Center),
	}

	if err := c.resolveProducts(o.Formats, o.Products); err != nil {
		return nil, err
	}
	if err := c.resolveCenters(o.Centers); err != nil {
		return nil, err
	}
	if err := c.buildMatcher(); err != nil {
		return nil, err
	}
	c.index()
	return c, nil
}

// resolveProducts collapses the format and product spec layers into one flat
// []*Product per product ID.
func (c *Catalog) resolveProducts(formats []*spec.FormatSpec, products []*spec.ProductSpec) error {
	// Index format variants by format/version/variant for direct lookup.
	type fkey struct{ format, version, variant string }
	variants := map[fkey]spec.FormatVariant{}
	for _, fs := range formats {
		for fname, f := range fs.Formats {
			for vname, v := range f.Versions {
				for varname, variant := range v.Variants {
					variants[fkey{fname, vname, varname}] = variant
				}
			}
		}
	}

	for _, ps := range products {
		for _, id := range sortedKeys(ps.Products) {
			entry := ps.Products[id]
			for _, b := range entry.Bindings {
				format := string(b.Format)
				version := string(b.Version)
				if version == "" {
					version = "1"
				}
				variant := string(b.Variant)
				if variant == "" {
					variant = "default"
				}

				fv, ok := variants[fkey{format, version, variant}]
				if !ok {
					return fmt.Errorf("%s: product %s references unknown format variant %s/%s/%s",
						ps.Source, id, format, version, variant)
				}

				p := &Product{
					ID:       id,
					Format:   format,
					Version:  version,
					Variant:  variant,
					Desc:     entry.Desc,
					Pins:     map[string]string{},
					patterns: map[string]string{},
					fields:   c.Fields,
				}

				// Format-level pattern overrides come first, so a product-level
				// constraint can still narrow them.
				for _, ref := range fv.Params {
					if ref.Pattern != "" {
						p.patterns[ref.Name] = ref.Pattern
					}
				}

				// A constraint is a pin when it is a literal and a pattern
				// override when it contains regex metacharacters. This is the
				// same split the Python loader makes, but the result is stored
				// in two typed maps instead of one Parameter list where .value
				// sometimes holds a regex.
				for _, name := range sortedKeys(b.Constraints) {
					v := string(b.Constraints[name])
					if regexMeta.MatchString(v) {
						p.patterns[name] = v
					} else {
						p.Pins[name] = v
					}
				}

				// A product-level file_templates entry overrides the format's
				// filename.
				fname := string(fv.Filename)
				if len(b.Templates) > 0 && b.Templates[0] != "" {
					fname = b.Templates[0]
				}
				if fname == "" {
					return fmt.Errorf("%s: product %s variant %s/%s/%s has no filename template",
						ps.Source, id, format, version, variant)
				}
				p.Filename = tmpl.Compile(fname)

				// Every placeholder must resolve to a declared field, or the
				// filename can never be matched. Python raises this only for
				// the format-library path and not for product overrides.
				for _, f := range p.Filename.Fields() {
					if _, ok := c.Fields.Get(f); !ok {
						if _, pinned := p.Pins[f]; pinned {
							continue
						}
						if _, pat := p.patterns[f]; pat {
							continue
						}
						return fmt.Errorf("%s: product %s filename %q references undeclared field %s",
							ps.Source, id, fname, f)
					}
				}

				c.products[id] = append(c.products[id], p)
			}
		}
	}
	if len(c.products) == 0 {
		return fmt.Errorf("no products resolved")
	}
	return nil
}

// resolveCenters turns each center's product entries into Offerings.
func (c *Catalog) resolveCenters(centers []*spec.CenterSpec) error {
	for _, cs := range centers {
		if _, dup := c.centers[cs.ID]; dup {
			return fmt.Errorf("%s: duplicate center id %q", cs.Source, cs.ID)
		}
		servers := map[string]*spec.Server{}
		for i := range cs.Servers {
			servers[cs.Servers[i].ID] = &cs.Servers[i]
		}

		center := &Center{
			ID: cs.ID, Name: cs.Name, Desc: cs.Desc,
			Website: cs.Website, Servers: cs.Servers,
		}
		offered := map[string]bool{}

		for _, cp := range cs.Products {
			if !cp.IsAvailable() {
				continue
			}
			srv, ok := servers[cp.ServerID]
			if !ok {
				return fmt.Errorf("%s: offering %q references unknown server %q",
					cs.Source, cp.ID, cp.ServerID)
			}
			pid := string(cp.ProductID)
			all := c.products[pid]
			if len(all) == 0 {
				return fmt.Errorf("%s: offering %q references unknown product %q",
					cs.Source, cp.ID, pid)
			}
			if cp.Directory.Pattern == "" {
				return fmt.Errorf("%s: offering %q has no directory pattern", cs.Source, cp.ID)
			}

			// product_version filters which variants this center serves.
			want := map[string]bool{}
			for _, v := range cp.Versions {
				want[v] = true
			}

			groups := pinGroups(cp.Pins)
			dir := tmpl.Compile(cp.Directory.Pattern)

			for _, p := range all {
				if len(want) > 0 && !want[p.Version] {
					continue
				}
				// A center pin for a field the product pins to a different
				// value describes a file that cannot exist. Skipping here keeps
				// the planner from having to re-check it on every query.
				if conflicts(p.Pins, groups) {
					continue
				}
				c.offerings = append(c.offerings, &Offering{
					Center:   cs.ID,
					Server:   srv,
					Product:  p,
					Dir:      dir,
					Groups:   groups,
					Checksum: cp.Checksum,
				})
				offered[pid] = true
			}
		}

		for pid := range offered {
			center.Products = append(center.Products, pid)
		}
		sort.Strings(center.Products)
		c.centers[cs.ID] = center
	}
	return nil
}

// pinGroups collapses a center's flat pin list into one group per field,
// preserving declaration order for both fields and values so that expansion is
// deterministic.
func pinGroups(pins []spec.Pin) []PinGroup {
	var order []string
	byName := map[string][]string{}
	for _, p := range pins {
		v := string(p.Value)
		if v == "" {
			continue // pattern-only pins narrow nothing enumerable
		}
		if _, seen := byName[p.Name]; !seen {
			order = append(order, p.Name)
		}
		if !contains(byName[p.Name], v) {
			byName[p.Name] = append(byName[p.Name], v)
		}
	}
	out := make([]PinGroup, 0, len(order))
	for _, n := range order {
		out = append(out, PinGroup{Name: n, Values: byName[n]})
	}
	return out
}

// conflicts reports whether a product pin and a center pin group disagree on
// every value for the same field.
func conflicts(productPins map[string]string, groups []PinGroup) bool {
	for _, g := range groups {
		want, ok := productPins[g.Name]
		if !ok {
			continue
		}
		if !contains(g.Values, want) {
			return true
		}
	}
	return false
}

func (c *Catalog) index() {
	for _, o := range c.offerings {
		c.byProduct[o.Product.ID] = append(c.byProduct[o.Product.ID], o)
	}
	for id := range c.products {
		c.productIDs = append(c.productIDs, id)
	}
	for id := range c.centers {
		c.centerIDs = append(c.centerIDs, id)
	}
	sort.Strings(c.productIDs)
	sort.Strings(c.centerIDs)
}

// ---------------------------------------------------------------------------
// Accessors
// ---------------------------------------------------------------------------

// ProductIDs returns every known product name, sorted.
func (c *Catalog) ProductIDs() []string { return c.productIDs }

// CenterIDs returns every known center id, sorted.
func (c *Catalog) CenterIDs() []string { return c.centerIDs }

// Center returns a center by id.
func (c *Catalog) Center(id string) (*Center, bool) {
	ct, ok := c.centers[id]
	return ct, ok
}

// Variants returns every resolved variant of a product.
func (c *Catalog) Variants(productID string) []*Product { return c.products[productID] }

// Offerings returns every offering for a product, or nil when the product is
// not served anywhere.
func (c *Catalog) Offerings(productID string) []*Offering { return c.byProduct[productID] }

// AllOfferings returns every offering in the catalog.
func (c *Catalog) AllOfferings() []*Offering { return c.offerings }

// Stats summarises catalog size, for the CLI and for regression tests that
// assert the resolution did not silently drop entries.
type Stats struct {
	Fields, Products, Variants, Centers, Servers, Offerings, Combinations int
}

// Stats computes catalog size counters.
func (c *Catalog) Stats() Stats {
	s := Stats{
		Fields:    len(c.Fields.Names()),
		Products:  len(c.products),
		Centers:   len(c.centers),
		Offerings: len(c.offerings),
	}
	for _, v := range c.products {
		s.Variants += len(v)
	}
	for _, ct := range c.centers {
		s.Servers += len(ct.Servers)
	}
	for _, o := range c.offerings {
		s.Combinations += o.Combinations()
	}
	return s
}

// ---------------------------------------------------------------------------
// Filename classification
// ---------------------------------------------------------------------------

type matchEntry struct {
	rx      *regexp.Regexp
	product *Product
	weight  int
}

// buildMatcher precompiles one anchored regex per product variant.
//
// Product pins are bound, so they appear in the regex as literals rather than
// capture groups — a WUM orbit filename must not classify as some other product
// that happens to share the same generic field layout.
//
// Entries are ordered by the length of the pin-substituted template, longest
// first, so the most specific variant wins. Weighing the *raw* template instead
// would tie every product that derives from the same format (ORBIT, CLOCK and
// ATTOBX all come from PRODUCT/1/default) and pick between them arbitrarily.
func (c *Catalog) buildMatcher() error {
	for _, id := range sortedKeys(c.products) {
		for _, p := range c.products[id] {
			pins := tmpl.Values(p.Pins)
			rx, err := p.Filename.Regex(pins, p.Pattern)
			if err != nil {
				// RE2 rejects constructs Python's re accepts (lookaround,
				// backreferences). Failing loudly beats a variant that silently
				// never matches anything.
				return fmt.Errorf("product %s: filename %q does not compile: %w",
					p.Key(), p.Filename.Raw(), err)
			}
			specific, _ := p.Filename.Render(pins)
			c.matcher = append(c.matcher, matchEntry{
				rx: rx, product: p, weight: len(specific),
			})
		}
	}
	sort.SliceStable(c.matcher, func(i, j int) bool {
		return c.matcher[i].weight > c.matcher[j].weight
	})
	return nil
}

// Match is the result of classifying a filename.
type Match struct {
	Product *Product
	Values  map[string]string
}

// Classify parses a product filename back into its product variant and field
// values. Any leading directory is ignored.
//
// constraints, when non-empty, reject a candidate whose pinned or extracted
// values disagree.
func (c *Catalog) Classify(filename string, constraints map[string]string) (Match, bool) {
	name := filename
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}

	for _, e := range c.matcher {
		if disagrees(e.product.Pins, constraints) {
			continue
		}
		got := tmpl.Extract(e.rx, name)
		if got == nil {
			continue
		}
		if disagrees(got, constraints) {
			continue
		}
		values := make(map[string]string, len(got)+len(e.product.Pins))
		for k, v := range e.product.Pins {
			values[k] = v
		}
		for k, v := range got {
			values[k] = v
		}
		return Match{Product: e.product, Values: values}, true
	}
	return Match{}, false
}

// disagrees reports whether have and want conflict on any shared key.
func disagrees(have, want map[string]string) bool {
	for k, w := range want {
		if h, ok := have[k]; ok && h != w {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
