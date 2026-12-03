package catalog

import (
	"maps"
	"regexp"
	"slices"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
)

// Product is one product bound to one format variant, with the binding's
// constraints and filename override applied. It is immutable.
type Product struct {
	Format
	id       string
	desc     string
	binding  int
	filename template.Template
	pins     map[string]string
	patterns map[string]string // product constraint patterns
	extra    []Parameter       // parameters the constraints add, in name order
	declared ParameterRegistry
}

// ID returns the product ID.
func (p Product) ID() string { return p.id }

// Description returns the product description.
func (p Product) Description() string { return p.desc }

// Binding returns the index of this variant in the product's formats list.
func (p Product) Binding() int { return p.binding }

// Filename returns the effective filename template: the product's override,
// else the format's.
func (p Product) Filename() template.Template { return p.filename }

// Pins returns a copy of the literal constraints.
func (p Product) Pins() map[string]string { return maps.Clone(p.pins) }

// Pattern returns the effective regex for field: the product's constraint,
// then the format's override, then the declared parameter. It is "" for an
// unknown field.
func (p Product) Pattern(field string) string {
	if s, ok := p.patterns[field]; ok {
		return s
	}
	if fp, ok := p.Format.Parameter(field); ok && fp.pattern != "" {
		return fp.pattern
	}
	if dp, ok := p.declared.Get(field); ok {
		return dp.pattern
	}
	return ""
}

// Parameters returns the format's parameters followed by those the product's
// constraints add, with the product's patterns applied.
func (p Product) Parameters() []Parameter {
	out := p.Format.Parameters()
	for i, fp := range out {
		if pat, ok := p.patterns[fp.name]; ok {
			out[i], _ = fp.withOverride(pat, "")
		}
	}
	return append(out, p.extra...)
}

// Parameter returns the product's parameter called name.
func (p Product) Parameter(name string) (Parameter, bool) {
	for _, q := range p.Parameters() {
		if q.name == name {
			return q, true
		}
	}
	return Parameter{}, false
}

// Key identifies the product variant as ID/version/variant.
func (p Product) Key() string { return p.id + "/" + p.Version() + "/" + p.Variant() }

// Products is the read-only registry of live products. Each entry holds the
// product's variants in binding order. The zero value is empty.
type Products struct{ v View[[]Product] }

// Get returns a copy of the variants declared under id, in binding order, and
// whether the product exists.
func (ps Products) Get(id string) ([]Product, bool) {
	vs, ok := ps.v.Get(id)
	return slices.Clone(vs), ok
}

// Names returns the product IDs in declaration order.
func (ps Products) Names() []string { return ps.v.Names() }

// Len returns the number of products.
func (ps Products) Len() int { return ps.v.Len() }

// has reports whether id names a product with at least one variant.
func (ps Products) has(id string) bool {
	vs, _ := ps.v.Get(id)
	return len(vs) > 0
}

// CompileProducts compiles product specs against the compiled formats and
// parameters. A product with any faulty binding contributes no variants.
func CompileProducts(specs []*specifications.ProductSpec, formats *Registry[Format], params ParameterRegistry) (Products, Diagnostics) {
	reg := NewRegistry[[]Product]("product")
	var diags Diagnostics
	for _, ps := range specs {
		for _, id := range sortedKeys(ps.Products) {
			entry := ps.Products[id]
			at := specifications.Pos{File: ps.Source}
			if len(entry.Bindings) > 0 {
				at = entry.Bindings[0].Pos
			}
			if _, dup := reg.Get(id); dup {
				d := reg.Add(id, nil, at)
				diags = append(diags, *d)
				continue
			}
			var out []Product
			bad := false
			for bi, b := range entry.Bindings {
				p, ds := compileBinding(id, entry.Desc, bi, b, formats, params)
				if len(ds) > 0 {
					diags = append(diags, ds...)
					bad = true
					continue
				}
				out = append(out, p)
			}
			if !bad && len(out) > 0 {
				reg.Add(id, out, at)
			}
		}
	}
	return Products{View[[]Product]{reg}}, diags
}

func compileBinding(id, desc string, bi int, b specifications.ProductBinding, formats *Registry[Format], params ParameterRegistry) (Product, Diagnostics) {
	version, variant := string(b.Version), string(b.Variant)
	if version == "" {
		version = "1"
	}
	if variant == "" {
		variant = "default"
	}
	key := string(b.Format) + "/" + version + "/" + variant
	f, ok := formats.Get(key)
	if !ok {
		return Product{}, Diagnostics{Errorf(b.Pos, "product %s references unknown format variant %s", id, key)}
	}
	p := Product{
		Format: f, id: id, desc: desc, binding: bi,
		filename: f.filename,
		pins:     map[string]string{},
		patterns: map[string]string{},
		declared: params,
	}
	var diags Diagnostics
	for _, name := range sortedKeys(b.Constraints) {
		v := string(b.Constraints[name])
		if specifications.IsPattern(v) {
			if _, err := regexp.Compile("^(?:" + v + ")$"); err != nil {
				diags = append(diags, Errorf(b.Pos, "product %s: field %s: invalid pattern %q: %v", id, name, v, err))
				continue
			}
			p.patterns[name] = v
		} else if v != "" {
			p.pins[name] = v
		}
		if _, inFormat := f.Parameter(name); !inFormat {
			base, declared := params.Get(name)
			if !declared {
				base = Parameter{name: name}
			}
			if pat, ok := p.patterns[name]; ok {
				base, _ = base.withOverride(pat, "")
			}
			p.extra = append(p.extra, base)
		}
	}
	if len(b.Templates) > 0 && b.Templates[0] != "" {
		p.filename = template.Compile(string(b.Templates[0]))
	}
	if p.filename.Raw() == "" {
		diags = append(diags, Errorf(b.Pos, "product %s variant %s has no filename template", id, key))
	}
	for _, field := range p.filename.Fields() {
		if _, ok := params.Get(field); ok {
			continue
		}
		if _, ok := p.pins[field]; ok {
			continue
		}
		if _, ok := p.patterns[field]; ok {
			continue
		}
		if fp, ok := f.Parameter(field); ok && fp.pattern != "" {
			continue // the format's own ref patterns it
		}
		diags = append(diags, Errorf(b.Pos, "product %s filename %q references undeclared field %s", id, p.filename.Raw(), field))
	}
	if len(diags) > 0 {
		return Product{}, diags
	}
	return p, nil
}
