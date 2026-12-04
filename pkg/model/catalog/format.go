package catalog

import (
	"regexp"
	"slices"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
)

// Format is a live format variant: an ordered parameter list, with the
// format's own overrides applied, and a filename template. It is immutable.
type Format struct {
	name     string
	version  string
	variant  string
	params   []Parameter
	filename template.Template
	pos      specifications.Pos
}

// Name returns the format name, for example "RINEX".
func (f Format) Name() string { return f.name }

// Version returns the format version.
func (f Format) Version() string { return f.version }

// Variant returns the variant name.
func (f Format) Variant() string { return f.variant }

// Parameters returns a copy of the format's parameters, in declaration order,
// with the format's overrides applied.
func (f Format) Parameters() []Parameter { return slices.Clone(f.params) }

// Parameter returns the format's parameter called name.
func (f Format) Parameter(name string) (Parameter, bool) {
	for _, p := range f.params {
		if p.name == name {
			return p, true
		}
	}
	return Parameter{}, false
}

// Pos returns where the format variant is declared.
func (f Format) Pos() specifications.Pos { return f.pos }

// Filename returns the compiled filename template.
func (f Format) Filename() template.Template { return f.filename }

// withOverride returns p with a non-empty pattern or description laid over it.
// The pattern is recompiled; an invalid pattern is returned as an error.
func (p Parameter) withOverride(pattern, description string) (Parameter, error) {
	if description != "" {
		p.description = description
	}
	if pattern != "" && pattern != p.pattern {
		re, err := regexp.Compile("^(?:" + pattern + ")$")
		if err != nil {
			return p, err
		}
		p.pattern, p.re = pattern, re
	}
	return p, nil
}

// CompileFormats compiles format specs into a registry keyed
// "format/version/variant", using the spec's map keys. Each parameter reference
// inherits from params; a reference to an undeclared parameter keeps only its
// own fields.
func CompileFormats(specs []*specifications.FormatSpec, params ParameterRegistry) (*Registry[Format], Diagnostics) {
	reg := NewRegistry[Format]("format variant")
	var diags Diagnostics
	for _, fs := range specs {
		for _, fname := range sortedKeys(fs.Formats) {
			ver := fs.Formats[fname].Versions
			for _, vname := range sortedKeys(ver) {
				vars := ver[vname].Variants
				for _, varname := range sortedKeys(vars) {
					sv := vars[varname]
					f := Format{
						name: fname, version: vname, variant: varname,
						filename: template.Compile(string(sv.Filename)),
						pos:      sv.Pos,
					}
					ok := true
					for _, ref := range sv.Parameters {
						base, declared := params.Get(ref.Name)
						if !declared {
							base = Parameter{name: ref.Name}
						}
						p, err := base.withOverride(ref.Pattern, ref.Description)
						if err != nil {
							diags = append(diags, Errorf(sv.Pos, "format %s/%s/%s: field %s: invalid pattern %q: %v",
								fname, vname, varname, ref.Name, ref.Pattern, err))
							ok = false
							continue
						}
						f.params = append(f.params, p)
					}
					if !ok {
						continue
					}
					if d := reg.Add(fname+"/"+vname+"/"+varname, f, sv.Pos); d != nil {
						diags = append(diags, *d)
					}
				}
			}
		}
	}
	return reg, diags
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
