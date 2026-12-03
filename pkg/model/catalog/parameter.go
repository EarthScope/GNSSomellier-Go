package catalog

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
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

// ParameterRegistry is the read-only registry of live parameters. The zero value is
// empty.
type ParameterRegistry struct {
	View[Parameter]
	computed []Parameter
	// names maps every way to name a field, in upper case, to the field: its
	// own name, and the readable names the query-names spec binds to it.
	names map[string]string
	// values holds each field's readable values, in upper case: for TTT,
	// FINAL -> FIN.
	values map[string]map[string]string
}

// Resolve turns a parameter as a person names it into the catalog's field
// and codes. It is the one place readable names meet the catalog: a query's
// filters and preferences, a dependency's constraints and the command's flags
// all pass through it, so each accepts the same names and rejects the same
// mistakes.
//
// name is a field's name or a readable name bound to it, in any case: "TTT"
// or "prodquality". Each value is one of the field's readable values, in any case
// ("final"), or a code that fits the field's pattern ("FIN"); a code is
// returned as given. With no values it only resolves the name.
//
// The readable names are data: the query-names spec (query/query_spec.yaml)
// declares them, and CompileParameters checks them against the fields.
//
// A field computed from the date cannot be named here: the date sets it.
//
//	ps.Resolve("prodquality", "final", "RAP") // "TTT", ["FIN" "RAP"], nil
//	ps.Resolve("TTT")                         // "TTT", nil, nil
//	ps.Resolve("prodquality", "best")         // error: "best" is not a value of TTT
//	ps.Resolve("YYYY", "2025")                // error: YYYY is set by the date
func (ps ParameterRegistry) Resolve(name string, values ...string) (field string, codes []string, err error) {
	field, ok := ps.names[strings.ToUpper(strings.TrimSpace(name))]
	if !ok {
		return "", nil, fmt.Errorf("unknown parameter %q: want a field name or one of %s", name, strings.Join(ps.readable(), ", "))
	}
	p, _ := ps.Get(field)
	if p.Computed() {
		return "", nil, fmt.Errorf("parameter %s is set by the date and cannot be given a value", field)
	}
	for _, v := range values {
		code, named := ps.values[field][strings.ToUpper(strings.TrimSpace(v))]
		switch {
		case named:
		case p.Match(v):
			code = v
		default:
			return "", nil, fmt.Errorf("%s: %q is not a value of %s: want %s", name, v, field, ps.wants(p))
		}
		codes = append(codes, code)
	}
	return field, codes, nil
}

// readable lists the readable names, in lower case, sorted.
func (ps ParameterRegistry) readable() []string {
	var out []string
	for n, field := range ps.names {
		if n != strings.ToUpper(field) {
			out = append(out, strings.ToLower(n))
		}
	}
	slices.Sort(out)
	return out
}

// wants describes the values p accepts, for an error.
func (ps ParameterRegistry) wants(p Parameter) string {
	s := "a code matching " + p.pattern
	if p.pattern == "" {
		s = "any code"
	}
	if vs := ps.values[p.name]; len(vs) > 0 {
		s = strings.Join(slices.Sorted(maps.Keys(vs)), ", ") + ", or " + s
	}
	return s
}

// Bind evaluates every computed field for t, in UTC.
func (ps ParameterRegistry) Bind(t time.Time) template.Values {
	t = t.UTC()
	v := make(template.Values, len(ps.computed))
	for _, p := range ps.computed {
		v[p.name] = p.compute(t)
	}
	return v
}

// CompileParameters compiles parameter specs into a registry, then binds the
// readable names of the query-names specs to its fields. The first
// declaration of a name wins; later ones are diagnostics.
func CompileParameters(specs []*specifications.ParameterSpec, names []*specifications.QuerySpec) (ParameterRegistry, Diagnostics) {
	reg := NewRegistry[Parameter]("field")
	ps := ParameterRegistry{View: View[Parameter]{reg}, names: map[string]string{}, values: map[string]map[string]string{}}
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
			ps.names[strings.ToUpper(sp.Name)] = sp.Name
			if p.compute != nil {
				ps.computed = append(ps.computed, p)
			}
		}
	}
	for _, s := range names {
		for _, n := range s.Names {
			diags = append(diags, ps.bind(n)...)
		}
	}
	return ps, diags
}

// bind adds one readable name, and its readable values, to the registry.
func (ps ParameterRegistry) bind(n specifications.QueryName) Diagnostics {
	p, ok := ps.Get(n.Field)
	switch key := strings.ToUpper(n.Name); {
	case !ok:
		return Diagnostics{Errorf(n.Pos, "name %s: field %s is not declared", n.Name, n.Field)}
	case p.Computed():
		return Diagnostics{Errorf(n.Pos, "name %s: field %s is computed from the date and cannot be named", n.Name, n.Field)}
	case ps.names[key] != "":
		return Diagnostics{Errorf(n.Pos, "name %s already means field %s", n.Name, ps.names[key])}
	default:
		ps.names[key] = n.Field
	}
	var diags Diagnostics
	for readable, code := range n.Values {
		if !p.Match(string(code)) {
			diags = append(diags, Errorf(n.Pos, "name %s: value %s: %q does not match the pattern of %s, %q", n.Name, readable, code, n.Field, p.pattern))
			continue
		}
		if ps.values[n.Field] == nil {
			ps.values[n.Field] = map[string]string{}
		}
		ps.values[n.Field][strings.ToUpper(readable)] = string(code)
	}
	return diags
}
