package catalog

import (
	"sort"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

// Sources is every decoded spec to compile, each kind in declaration order:
// the order files were added.
type Sources struct {
	// Parameters holds the parameter specs: the fields filenames are made of.
	Parameters []*specifications.ParameterSpec
	// Names holds the query-names specs: readable names for parameters.
	Names []*specifications.QuerySpec
	// Formats holds the format specs: the filename shapes.
	Formats []*specifications.FormatSpec
	// Products holds the product specs: which formats each product comes in.
	Products []*specifications.ProductSpec
	// Centers holds the center specs: who serves which product, and where.
	Centers []*specifications.CenterSpec
	// Layouts holds the cache layouts: where products are stored locally.
	Layouts []*specifications.CacheSpec
	// Files names every file the Add methods decoded, as label/name, in the
	// order they were added. Compile does not read it.
	Files []string
}

// Compile runs every compile stage in dependency order and returns the
// compiled catalog. A stage runs only when every stage it compiles against
// produced no diagnostics, since checking against a registry that failed would
// only report noise; stages that do not depend on a failed one still run, so
// one call reports every fault it can find.
//
//	Parameters  always
//	Formats     Parameters
//	Products    Parameters, Formats
//	Centers     Parameters, Products
//	Layouts     Products
//
// When any stage reports a diagnostic, Compile returns a nil catalog and the
// diagnostics as one error (Diagnostics.Err).
func Compile(src Sources) (*Catalog, error) {
	var all Diagnostics
	run := func(d Diagnostics) bool {
		all = append(all, d...)
		return len(d) == 0
	}

	params, d := CompileParameters(src.Parameters, src.Names)
	paramsOK := run(d)

	var formats *Registry[Format]
	formatsOK := false
	if paramsOK {
		formats, d = CompileFormats(src.Formats, params)
		formatsOK = run(d)
	}

	var products Products
	productsOK := false
	if paramsOK && formatsOK {
		products, d = CompileProducts(src.Products, formats, params)
		productsOK = run(d)
	}

	var centers *Registry[Center]
	if paramsOK && productsOK {
		centers, d = CompileCenters(src.Centers, products, params)
		run(d)
	}

	var layouts Layouts
	if productsOK {
		layouts, d = CompileLayouts(src.Layouts, products, params)
		run(d)
	}

	if err := all.Err(); err != nil {
		return nil, err
	}

	c := &Catalog{
		params: params, formats: formats, products: products,
		centers: centers, layouts: layouts,
		productIDs: products.Names(),
	}
	sort.Strings(c.productIDs)
	c.byID = c.LinkedCenters()
	sort.SliceStable(c.byID, func(i, j int) bool { return c.byID[i].id < c.byID[j].id })
	return c, nil
}
