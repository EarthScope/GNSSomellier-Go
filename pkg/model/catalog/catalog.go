// Package catalog compiles the decoded specifications into live, immutable
// objects held in registries, the way a compiler turns source into a program:
// parameters, then formats, products, centers and layouts, each compiled
// against the registries before it.
//
// The compiled Catalog answers what the specs say: every product, every
// offering each analysis center declares, and where each product is stored.
// It does no I/O: nothing here lists a server or checks that a file exists.
//
// Example. Collect the spec files, compile them, and ask the catalog
// questions:
//
//	var src catalog.Sources
//	if err := src.AddTreeFS(os.DirFS("specs"), "specs"); err != nil {
//		return err
//	}
//	cat, err := catalog.Compile(src) // err lists every problem, with file and line
//	if err != nil {
//		return err
//	}
//
//	// Which solutions of the orbit product does CDDIS serve?
//	for _, o := range cat.Offerings("CDDIS", "ORBIT") {
//		fmt.Println(o.ID(), o.Values("TTT")) // cddis_orbit [FIN RAP]
//	}
//
//	// Turn a name a person would use into the catalog's field and codes.
//	field, codes, err := cat.Parameters().Resolve("prodquality", "final")
//	// field == "TTT", codes == []string{"FIN"}
package catalog

import (
	"slices"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

// Catalog is a compiled spec set. It is read-only after Compile and safe for
// concurrent use; every accessor returns copies or read-only views.
type Catalog struct {
	params   ParameterRegistry
	formats  *Registry[Format]
	products Products
	centers  *Registry[Center]
	layouts  Layouts

	productIDs []string // sorted
	byID       []Center // sorted by ID
}

// Centers returns every analysis center, sorted by ID.
func (c *Catalog) Centers() []Center { return slices.Clone(c.byID) }

// Center returns the analysis center called id.
func (c *Catalog) Center(id string) (Center, bool) { return c.centers.Get(id) }

// LinkedCenters returns every analysis center in the order the specs declare
// them.
func (c *Catalog) LinkedCenters() []Center {
	out := make([]Center, 0, c.centers.Len())
	for _, id := range c.centers.Names() {
		ac, _ := c.centers.Get(id)
		out = append(out, ac)
	}
	return out
}

// Offerings returns the offerings of center for product, where an empty
// argument matches any: in center order (sorted by ID), then the order the
// centers declare them.
func (c *Catalog) Offerings(center, product string) []Offering {
	var out []Offering
	for _, ac := range c.byID {
		if center != "" && ac.id != center {
			continue
		}
		for _, o := range ac.offerings {
			if product != "" && o.Product.id != product {
				continue
			}
			out = append(out, o)
		}
	}
	return out
}

// Products returns every product ID, sorted.
func (c *Catalog) Products() []string { return slices.Clone(c.productIDs) }

// Product returns the variants of product id, in the order its spec binds
// them, or nil when there is no such product.
func (c *Catalog) Product(id string) []Product {
	vs, _ := c.products.Get(id)
	return vs
}

// Parameters returns the compiled parameters.
func (c *Catalog) Parameters() ParameterRegistry { return c.params }

// Formats returns the compiled format variants, keyed
// "format/version/variant".
func (c *Catalog) Formats() View[Format] { return View[Format]{c.formats} }

// Layouts returns the compiled storage layouts, in declaration order.
func (c *Catalog) Layouts() Layouts { return c.layouts }

// CompileLayouts compiles extra layout specs against the catalog's products
// and parameters without adding them to the catalog, for callers that bind a
// layout of their own to a storage root. The layouts are returned in the
// order given; any fault fails the whole call.
func (c *Catalog) CompileLayouts(specs []*specifications.CacheSpec) ([]Layout, error) {
	ls, diags := CompileLayouts(specs, c.products, c.params)
	if err := diags.Err(); err != nil {
		return nil, err
	}
	out := make([]Layout, 0, ls.Len())
	for _, name := range ls.Names() {
		l, _ := ls.Get(name)
		out = append(out, l)
	}
	return out, nil
}
