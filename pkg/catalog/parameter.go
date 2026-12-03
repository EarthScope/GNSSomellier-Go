package catalog

import (
	"regexp"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/template"
)

// Parameter is a live field declaration: a pattern describing its values and,
// for date-derived fields, a function computing the value for a date. It is
// immutable.
type Parameter struct {
	name        string
	pattern     string
	description string
	re          *regexp.Regexp // anchored; nil when pattern is empty
	compute     ComputeFn
}

// Name returns the field name.
func (p Parameter) Name() string { return p.name }

// Pattern returns the field's regex source.
func (p Parameter) Pattern() string { return p.pattern }

// Description returns the field's description.
func (p Parameter) Description() string { return p.description }

// Computed reports whether the field is derived from the processing date.
func (p Parameter) Computed() bool { return p.compute != nil }

// Compute returns the field's value for t, or "" when it is not computed.
func (p Parameter) Compute(t time.Time) string {
	if p.compute == nil {
		return ""
	}
	return p.compute(t.UTC())
}

// Match reports whether v matches the whole pattern. An empty pattern matches
// anything.
func (p Parameter) Match(v string) bool {
	return p.re == nil || p.re.MatchString(v)
}

// Parameters is the read-only registry of live parameters. The zero value is
// empty.
type Parameters struct {
	View[Parameter]
	computed []Parameter
}

// Bind evaluates every computed field for t, in UTC.
func (ps Parameters) Bind(t time.Time) template.Values {
	t = t.UTC()
	v := make(template.Values, len(ps.computed))
	for _, p := range ps.computed {
		v[p.name] = p.compute(t)
	}
	return v
}

// CompileParameters compiles parameter specs into a registry. The first
// declaration of a name wins; later ones are diagnostics.
func CompileParameters(specs []*specifications.ParameterSpec) (Parameters, Diagnostics) {
	reg := NewRegistry[Parameter]("field")
	ps := Parameters{View: View[Parameter]{reg}}
	var diags Diagnostics
	for _, s := range specs {
		for _, sp := range s.Parameters {
			p := Parameter{name: sp.Name, pattern: sp.Pattern, description: sp.Description, compute: computeFns[sp.Name]}
			if sp.Pattern != "" {
				re, err := regexp.Compile("^(?:" + sp.Pattern + ")$")
				if err != nil {
					diags = append(diags, Errorf(sp.Pos, "field %s: invalid pattern %q: %v", sp.Name, sp.Pattern, err))
					continue
				}
				p.re = re
			}
			if sp.Derivation == "computed" && p.compute == nil {
				diags = append(diags, Errorf(sp.Pos, "field %s is declared computed but has no compute function", sp.Name))
				continue
			}
			if d := reg.Add(sp.Name, p, sp.Pos); d != nil {
				diags = append(diags, *d)
				continue
			}
			if p.compute != nil {
				ps.computed = append(ps.computed, p)
			}
		}
	}
	return ps, diags
}
