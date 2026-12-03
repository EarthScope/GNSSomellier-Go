package catalog

import (
	"fmt"
	"maps"
	"slices"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
)

// Offering is one product variant served by one center from one server and
// directory. It embeds the Product it serves, narrowed by the center's pins.
// It is immutable.
type Offering struct {
	Product
	id        string
	center    string
	server    Server
	directory template.Template
	checksum  string
	pinned    []string
	values    map[string][]string // by pinned field, deduplicated, declared order
	patterns  map[string]string   // pin patterns the center set
	params    []Parameter         // the product's parameters narrowed by the pins
	pos       specifications.Pos
}

// ID returns the offering's ID in the center spec. It shadows the product's;
// the product ID is o.Product.ID().
func (o Offering) ID() string { return o.id }

// Center returns the ID of the center that serves the offering.
func (o Offering) Center() string { return o.center }

// Server returns the server the offering is fetched from.
func (o Offering) Server() Server { return o.server }

// Directory returns the compiled directory template.
func (o Offering) Directory() template.Template { return o.directory }

// Checksum returns the checksum setting declared for the offering.
func (o Offering) Checksum() string { return o.checksum }

// Pos returns where the offering is declared.
func (o Offering) Pos() specifications.Pos { return o.pos }

// Pinned returns a copy of the names of the fields the center enumerates, in
// declaration order.
func (o Offering) Pinned() []string { return slices.Clone(o.pinned) }

// Values returns a copy of the values the center serves for field.
func (o Offering) Values(field string) []string { return slices.Clone(o.values[field]) }

// Pattern returns the center's pattern for field when it set one, otherwise the
// product's.
func (o Offering) Pattern(field string) string {
	if s, ok := o.patterns[field]; ok {
		return s
	}
	return o.Product.Pattern(field)
}

// Parameters returns the offering's parameters: the product's with the center's
// pattern pins applied, followed by any field a pin adds. Enumerated values are
// read with Values.
func (o Offering) Parameters() []Parameter { return slices.Clone(o.params) }

// Parameter returns the offering's parameter called name.
func (o Offering) Parameter(name string) (Parameter, bool) {
	for _, p := range o.params {
		if p.name == name {
			return p, true
		}
	}
	return Parameter{}, false
}

// Combinations expands the pinned fields into every combination of the values
// the center serves, one map per combination. The first pinned field varies
// slowest. An offering with no pins has one combination, the empty one.
func (o Offering) Combinations() []map[string]string {
	out := []map[string]string{{}}
	for _, name := range o.pinned {
		vals := o.values[name]
		next := make([]map[string]string, 0, len(out)*len(vals))
		for _, base := range out {
			for _, v := range vals {
				m := make(map[string]string, len(base)+1)
				maps.Copy(m, base)
				m[name] = v
				next = append(next, m)
			}
		}
		out = next
	}
	return out
}

// Center is a base center with its extensions merged in: the union of their
// servers and offerings. It is immutable.
type Center struct {
	id, name, desc, website string
	servers                 []Server
	offerings               []Offering
}

// ID returns the center ID.
func (c Center) ID() string { return c.id }

// Name returns the center's display name.
func (c Center) Name() string { return c.name }

// Description returns the center's description.
func (c Center) Description() string { return c.desc }

// Website returns the center's website.
func (c Center) Website() string { return c.website }

// Servers returns a copy of the center's servers, in declaration order.
func (c Center) Servers() []Server { return slices.Clone(c.servers) }

// Offerings returns a copy of the center's offerings, in declaration order.
func (c Center) Offerings() []Offering { return slices.Clone(c.offerings) }

// CompileCenters compiles center specs against the compiled products. A spec
// with Extends adds servers and offerings to the center whose ID it names,
// wherever that center's own file sits in the list; the base and its extensions
// share one server namespace and one offering namespace. Each available
// offering takes every variant of its product that the offering's
// product_version list admits. The registry lists centers in the order their
// base specs appear.
func CompileCenters(specs []*specifications.CenterSpec, products Products, params ParameterRegistry) (*Registry[Center], Diagnostics) {
	reg := NewRegistry[Center]("center")
	var diags Diagnostics

	// Index the base centers first, so an extension may precede its base.
	var bases []*specifications.CenterSpec
	extensions := map[string][]*specifications.CenterSpec{}
	firstCenter := map[string]specifications.Pos{}
	for _, cs := range specs {
		if cs.Extends != "" {
			continue
		}
		if prev, dup := firstCenter[cs.ID]; dup {
			diags = append(diags, Errorf(cs.Pos, "duplicate center id %q (first defined at %s)", cs.ID, prev))
			continue
		}
		firstCenter[cs.ID] = cs.Pos
		extensions[cs.ID] = nil
		bases = append(bases, cs)
	}
	for _, cs := range specs {
		if cs.Extends == "" {
			continue
		}
		if _, ok := extensions[cs.Extends]; !ok {
			diags = append(diags, Errorf(cs.Pos, "extends unknown center %q", cs.Extends))
			continue
		}
		extensions[cs.Extends] = append(extensions[cs.Extends], cs)
	}

	for _, base := range bases {
		c, ds := compileCenter(base, extensions[base.ID], products, params)
		diags = append(diags, ds...)
		reg.Add(base.ID, c, base.Pos)
	}
	return reg, diags
}

func compileCenter(base *specifications.CenterSpec, exts []*specifications.CenterSpec, products Products, params ParameterRegistry) (Center, Diagnostics) {
	var diags Diagnostics
	files := append([]*specifications.CenterSpec{base}, exts...)
	c := Center{id: base.ID, name: base.Name, desc: base.Desc, website: base.Website}

	// declared holds every server ID seen, so a server that failed to compile
	// is reported once and not again as "unknown" by each offering on it.
	declared := map[string]specifications.Pos{}
	servers := map[string]Server{}
	for _, cs := range files {
		for _, spec := range cs.Servers {
			if prev, dup := declared[spec.ID]; dup {
				diags = append(diags, Errorf(spec.Pos, "duplicate server id %q in center %q (first defined at %s)", spec.ID, base.ID, prev))
				continue
			}
			declared[spec.ID] = spec.Pos
			srv, ds, ok := compileServer(spec)
			diags = append(diags, ds...)
			if !ok {
				continue
			}
			servers[srv.ID] = srv
			c.servers = append(c.servers, srv)
		}
	}

	offeringIDs := map[string]specifications.Pos{}
	for _, cs := range files {
		for _, cp := range cs.Products {
			if prev, dup := offeringIDs[cp.ID]; dup {
				diags = append(diags, Errorf(cp.Pos, "duplicate offering id %q in center %q (first defined at %s)", cp.ID, base.ID, prev))
				continue
			}
			offeringIDs[cp.ID] = cp.Pos
			if !cp.IsAvailable() {
				continue
			}
			srv, ok := servers[cp.ServerID]
			if !ok {
				if _, faulty := declared[cp.ServerID]; !faulty {
					diags = append(diags, Errorf(cp.Pos, "offering %q references unknown server %q", cp.ID, cp.ServerID))
				}
				continue
			}
			pid := string(cp.ProductID)
			variants, _ := products.Get(pid)
			if len(variants) == 0 {
				diags = append(diags, Errorf(cp.Pos, "offering %q references unknown product %q", cp.ID, pid))
				continue
			}
			if cp.Directory.Pattern == "" {
				diags = append(diags, Errorf(cp.Pos, "offering %q has no directory pattern", cp.ID))
				continue
			}
			if err := checkPins(cp); err != nil {
				diags = append(diags, Errorf(cp.Pos, "offering %q: %v", cp.ID, err))
				continue
			}
			dir := template.Compile(cp.Directory.Pattern)
			for _, p := range variants {
				// product_version filters which variants this center serves.
				if len(cp.Versions) > 0 && !slices.Contains(cp.Versions, p.Version()) {
					continue
				}
				o, ok := offer(cp, p, params)
				if !ok {
					continue
				}
				o.center, o.server, o.directory = base.ID, srv, dir
				c.offerings = append(c.offerings, o)
			}
		}
	}
	return c, diags
}

// checkPins reports the first pin whose pattern does not compile.
func checkPins(cp specifications.CenterProduct) error {
	for _, pin := range cp.Pins {
		if pin.Pattern == "" {
			continue
		}
		if _, err := (Parameter{name: pin.Name}).withOverride(pin.Pattern, ""); err != nil {
			return fmt.Errorf("pin %s: invalid pattern %q: %v", pin.Name, pin.Pattern, err)
		}
	}
	return nil
}

// offer builds the offering cp makes of p. ok is false when a pin excludes the
// value p is pinned to, since that describes a file that cannot exist.
func offer(cp specifications.CenterProduct, p Product, params ParameterRegistry) (Offering, bool) {
	o := Offering{
		Product: p, id: cp.ID, checksum: cp.Checksum, pos: cp.Pos,
		values: map[string][]string{}, patterns: map[string]string{},
		params: p.Parameters(),
	}
	for _, pin := range cp.Pins {
		i := slices.IndexFunc(o.params, func(q Parameter) bool { return q.name == pin.Name })
		if i < 0 {
			base, ok := params.Get(pin.Name)
			if !ok {
				base = Parameter{name: pin.Name}
			}
			o.params = append(o.params, base)
			i = len(o.params) - 1
		}
		if pin.Pattern != "" {
			o.patterns[pin.Name] = pin.Pattern
			// checkPins has already rejected an invalid pattern.
			if np, err := o.params[i].withOverride(pin.Pattern, ""); err == nil {
				o.params[i] = np
			}
		}
		v := string(pin.Value)
		if v == "" {
			continue // a pattern-only pin narrows nothing enumerable
		}
		if len(o.values[pin.Name]) == 0 {
			o.pinned = append(o.pinned, pin.Name)
		}
		if !slices.Contains(o.values[pin.Name], v) {
			o.values[pin.Name] = append(o.values[pin.Name], v)
		}
	}
	for _, name := range o.pinned {
		if pv, ok := p.pins[name]; ok && !slices.Contains(o.values[name], pv) {
			return Offering{}, false
		}
	}
	return o, true
}
