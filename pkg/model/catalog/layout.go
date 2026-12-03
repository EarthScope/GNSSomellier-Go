package catalog

import (
	"slices"
	"strings"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
)

// Home is where one product is stored locally: the collection that holds it,
// the collection's directory template, and whether files keep their
// compression.
type Home struct {
	// Layout and Collection name where the product is stored: the layout, and
	// the collection within it.
	Layout, Collection string
	// Directory is the collection's directory, as a template relative to the
	// cache root.
	Directory template.Template
	// KeepCompressed reports that the collection stores .gz files as
	// published instead of expanding them.
	KeepCompressed bool
}

// Dir is the directory, relative to the local directory, that holds a file
// with values. A field the values do not bind renders as its {FIELD} name.
func (h Home) Dir(values template.Binder) string {
	dir, _ := h.Directory.Render(values)
	return dir
}

// Stored is the name a file served as filename is kept under: the name
// itself when the collection keeps files compressed or the file is not
// gzipped, and otherwise the name with its .gz removed, since the file is
// stored expanded.
func (h Home) Stored(filename string) string {
	if h.KeepCompressed {
		return filename
	}
	return strings.TrimSuffix(filename, ".gz")
}

// Layout is a compiled cache layout: where each product it lists is stored. It
// is immutable; its accessors return copies.
type Layout struct {
	name  string
	spec  *specifications.CacheSpec
	homes map[string]Home
}

// Name returns the layout name.
func (l Layout) Name() string { return l.name }

// Home returns where the layout stores productID.
func (l Layout) Home(productID string) (Home, bool) {
	h, ok := l.homes[productID]
	return h, ok
}

// Collections returns a deep copy of the layout's collections, by name.
func (l Layout) Collections() map[string]specifications.CacheCollection {
	if l.spec == nil {
		return nil
	}
	return copyCollections(l.spec.Collections)
}

// Spec returns a deep copy of the spec the layout was compiled from.
func (l Layout) Spec() *specifications.CacheSpec {
	if l.spec == nil {
		return nil
	}
	s := *l.spec
	s.Collections = copyCollections(l.spec.Collections)
	return &s
}

func copyCollections(in map[string]specifications.CacheCollection) map[string]specifications.CacheCollection {
	if in == nil {
		return nil
	}
	out := make(map[string]specifications.CacheCollection, len(in))
	for k, c := range in {
		c.Items = slices.Clone(c.Items)
		out[k] = c
	}
	return out
}

// Layouts is the read-only registry of live layouts. The zero value is empty.
type Layouts struct{ View[Layout] }

// Home returns where productID is stored across every layout. A product lives
// in at most one collection, so the answer is unambiguous.
func (ls Layouts) Home(productID string) (Home, bool) {
	for _, name := range ls.Names() {
		l, _ := ls.Get(name)
		if h, ok := l.Home(productID); ok {
			return h, true
		}
	}
	return Home{}, false
}

// CompileLayouts compiles cache specs against the compiled products. A product
// may live in at most one collection across every layout. A duplicate layout
// name is a diagnostic and the first declaration wins. Directory fields are
// checked against params.
func CompileLayouts(specs []*specifications.CacheSpec, products Products, params ParameterRegistry) (Layouts, Diagnostics) {
	reg := NewRegistry[Layout]("layout")
	var diags Diagnostics
	owner := map[string]string{} // product -> "source collection name"
	first := map[string]string{}
	for _, cs := range specs {
		if prev, dup := first[cs.Name]; dup {
			diags = append(diags, Errorf(specifications.Pos{File: cs.Source}, "duplicate layout %s (first defined in %s)", cs.Name, prev))
			continue
		}
		first[cs.Name] = cs.Source
		spec := *cs
		spec.Collections = copyCollections(cs.Collections)
		l := Layout{name: cs.Name, spec: &spec, homes: map[string]Home{}}
		for _, cname := range sortedKeys(cs.Collections) {
			coll := cs.Collections[cname]
			dir := template.Compile(coll.Directory)
			for _, f := range dir.Fields() {
				if _, ok := params.Get(f); !ok {
					diags = append(diags, Errorf(coll.Pos, "collection %q directory %q references undeclared field %s", cname, coll.Directory, f))
				}
			}
			for _, item := range coll.Items {
				if !products.has(item) {
					diags = append(diags, Errorf(coll.Pos, "collection %q lists unknown product %s", cname, item))
					continue
				}
				where := cs.Source + " collection " + cname
				if prev, dup := owner[item]; dup {
					diags = append(diags, Errorf(coll.Pos, "product %s in collection %q is already stored by %s", item, cname, prev))
					continue
				}
				owner[item] = where
				l.homes[item] = Home{Layout: cs.Name, Collection: cname, Directory: dir, KeepCompressed: coll.KeepCompressed}
			}
		}
		reg.Add(cs.Name, l, specifications.Pos{File: cs.Source})
	}
	return Layouts{View[Layout]{reg}}, diags
}
