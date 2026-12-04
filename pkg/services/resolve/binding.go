package resolve

import (
	"fmt"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
)

// binding is a dependency bound to the catalog: every readable name it uses
// (in its preferences, its requirements' constraints and its bundles'
// coherence) named as the catalog names it, and every product it requires
// checked to exist. A dependency is bound once per Resolve or ResolveRange,
// however many dates that covers.
//
// A name the catalog cannot resolve fails only what uses it. The planner
// ignores a field it does not know, so a constraint left unresolved would
// match files its author meant to exclude.
type binding struct {
	dep   *specifications.Dependency
	prefs []search.Preference
	// reqs has one entry per requirement, in the dependency's order.
	reqs []bound
	// bundles has one entry per bundle, in the dependency's order.
	bundles []boundBundle
	// unbundled are the indexes of the requirements in no bundle.
	unbundled []int
}

// bound is one requirement, bound.
type bound struct {
	req specifications.Requirement
	// where is the requirement's constraints as query filters, by field code.
	where map[string][]string
	// err is why the requirement cannot be resolved: an unknown product or
	// constraint.
	err error
}

// query is the requirement's query for date.
func (b bound) query(date time.Time) query.Query {
	return query.Query{Product: string(b.req.Product), Date: date, Where: b.where}
}

// boundBundle is one bundle, bound.
type boundBundle struct {
	spec specifications.Bundle
	// members are the indexes of its requirements.
	members []int
	// fields are its coherence fields, by code.
	fields []string
	// err is why the bundle cannot be resolved: an unknown coherence field.
	err error
}

// bind binds dep to the catalog. The error is one that stops the whole
// dependency: a preference the catalog cannot name, or a malformed bundle.
func (r *Resolver) bind(dep *specifications.Dependency) (*binding, error) {
	b := &binding{dep: dep}
	for _, p := range dep.Preferences {
		field, order, err := r.cat.Parameters().Resolve(p.Parameter, p.Sorting...)
		if err != nil {
			return nil, fmt.Errorf("%s: preference: %w", dep.Name, err)
		}
		b.prefs = append(b.prefs, search.Preference{Field: field, Order: order})
	}

	b.reqs = make([]bound, len(dep.Requirements))
	for i, req := range dep.Requirements {
		b.reqs[i] = bound{req: req}
		if len(r.cat.Product(string(req.Product))) == 0 {
			b.reqs[i].err = fmt.Errorf("the catalog has no product %s", req.Product)
			continue
		}
		b.reqs[i].where, b.reqs[i].err = r.constraints(req.Constraints)
	}

	members, err := bundleMembers(dep)
	if err != nil {
		return nil, err
	}
	bundled := map[int]bool{}
	for k, spec := range dep.Bundles {
		bb := boundBundle{spec: spec, members: members[k]}
		for _, i := range bb.members {
			bundled[i] = true
		}
		names := []string(spec.Coherence)
		if len(names) == 0 {
			names = specifications.DefaultCoherence
		}
		for _, n := range names {
			field, _, err := r.cat.Parameters().Resolve(n)
			if err != nil {
				bb.err = fmt.Errorf("coherence: %w", err)
				break
			}
			bb.fields = append(bb.fields, field)
		}
		b.bundles = append(b.bundles, bb)
	}
	for i := range dep.Requirements {
		if !bundled[i] {
			b.unbundled = append(b.unbundled, i)
		}
	}
	return b, nil
}

// constraints turns a requirement's constraints into a query's filters,
// naming each as the catalog does (so `prodquality: FINAL` and `TTT: FIN`
// are the same constraint). A constraint the catalog cannot name is an
// error.
func (r *Resolver) constraints(c map[string]specifications.StrList) (map[string][]string, error) {
	if len(c) == 0 {
		return nil, nil
	}
	out := make(map[string][]string, len(c))
	for k, v := range c {
		field, codes, err := r.cat.Parameters().Resolve(k, v...)
		if err != nil {
			return nil, fmt.Errorf("constraint: %w", err)
		}
		if _, exists := out[field]; exists {
			return nil, fmt.Errorf("constraint: parameter %s specified more than once", field)
		}
		out[field] = codes
	}
	return out, nil
}
