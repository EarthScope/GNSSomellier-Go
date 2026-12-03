package resolve

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
	"golang.org/x/sync/errgroup"
)

// A bundle is a set of requirements that must come from one family: files
// that agree on the bundle's coherence fields. For PRIDE-PPPAR, ORBIT, CLOCK,
// ERP, BIA and ATTOBX must share AAA, TTT and PPP. The strategy is that of the
// Python package (gnss-product-management, _resolve_bundle):
//
//  1. Every member is searched for all its candidates, on every server, so
//     the search is not greedy and waits for each server to answer or fail.
//  2. Each member's candidates are grouped by their coherence values.
//  3. The families every required member has a candidate in are kept.
//  4. Those are ordered by the dependency's preferences, in order.
//  5. The first family in which every required member can be had is taken;
//     an optional member may be missing from it. If a required member's
//     download fails, the next family is tried.
//
// Steps 2 to 4 are Choose (family.go), which does no I/O; resolveBundle does
// the searching and downloading around it, and reports the family it took in
// Result.Bundles.
//
// A bundle resolves as a whole or not at all: when no family is complete,
// every member reports the same failure, even those some source has.
//
// Local storage comes first here too. A family whose required members are all
// in local storage is taken without asking a server about them, even if the
// servers now hold a family the preferences rank higher.

// bundleMembers returns, for each of dep's bundles, the indexes of the
// requirements that belong to it.
func bundleMembers(dep *specifications.Dependency) ([][]int, error) {
	out := make([][]int, len(dep.Bundles))
	owner := map[int]string{}
	for b, bundle := range dep.Bundles {
		for _, m := range bundle.Members {
			n := len(out[b])
			for i, req := range dep.Requirements {
				if string(req.Product) != m {
					continue
				}
				if other, ok := owner[i]; ok {
					return nil, fmt.Errorf("%s: %s is a member of bundles %s and %s", dep.Name, m, other, bundle.Name)
				}
				owner[i] = bundle.Name
				out[b] = append(out[b], i)
			}
			if len(out[b]) == n {
				return nil, fmt.Errorf("%s: bundle %s names %s, which the dependency does not require", dep.Name, bundle.Name, m)
			}
		}
	}
	return out, nil
}

// resolveBundle resolves the requirements of one bundle together. It returns
// one item per requirement, in order, and what the bundle resolved to.
func (r *Resolver) resolveBundle(ctx context.Context, bb boundBundle, in []bound, prefs []search.Preference, date time.Time, o Options) ([]Item, Bundle) {
	b := bb.spec
	reqs := make([]specifications.Requirement, len(in))
	out := Bundle{Name: b.Name}
	for i, m := range in {
		reqs[i] = m.req
		out.Products = append(out.Products, string(m.req.Product))
	}
	all := func(status Status, err error) ([]Item, Bundle) {
		items := make([]Item, len(reqs))
		for i, req := range reqs {
			items[i] = Item{Requirement: req, Status: status, Err: fmt.Errorf("bundle %s: %w", b.Name, err)}
		}
		return items, out
	}

	if bb.err != nil {
		return all(Failed, bb.err)
	}
	fields := bb.fields
	bases := make([]query.Query, len(in))
	for i, m := range in {
		if m.err != nil {
			return all(Failed, fmt.Errorf("%s: %w", describe(m.req), m.err))
		}
		bases[i] = m.query(date)
	}

	// found[i] holds member i's candidates, best first within each search.
	found := make([]Member, len(reqs))
	for i, req := range reqs {
		found[i] = Member{Product: string(req.Product), Required: req.IsRequired()}
	}
	choose := func() Choice { return Choose(fields, prefs, found) }
	// explain records the closest family and says why it is not whole.
	explain := func() string {
		fam, lacks := choose().Closest()
		out.Closest, out.Lacks = fam, lacks
		if fam.IsZero() {
			return "no member was found"
		}
		return fmt.Sprintf("no family (%s) has every required member; the preferred one found, %s, lacks %s",
			strings.Join(fields, "/"), fam, strings.Join(lacks, ", "))
	}
	// look runs one search per listed member and files what it finds. It
	// returns how many directories could not be listed.
	look := func(members []int, plan func(i int) ([]query.SearchTarget, error)) (int, error) {
		reports := make([]search.Report, len(reqs))
		g, ctx := errgroup.WithContext(ctx)
		for _, i := range members {
			g.Go(func() error {
				targets, err := plan(i)
				if err != nil {
					return err
				}
				reports[i], err = r.finder.Find(ctx, targets, prefs, false)
				return err
			})
		}
		if err := g.Wait(); err != nil {
			return 0, err
		}
		unreachable := 0
		for i, rep := range reports {
			unreachable += len(rep.Failures)
			found[i].Candidates = append(found[i].Candidates, rep.Results...)
		}
		return unreachable, nil
	}
	// take resolves every member from one family.
	take := func(c Choice, fam Family) []Item {
		items := make([]Item, len(reqs))
		var g errgroup.Group
		for i, req := range reqs {
			g.Go(func() error {
				items[i] = Item{Requirement: req, Status: Missing, Err: ErrMissing}
				if o.LocalOnly {
					items[i].Err = ErrNotLocal
				}
				// A family's file may be on several servers; one that will
				// not download does not rule the family out.
				for _, cand := range c.Candidates(i, fam) {
					if items[i] = r.take(ctx, req, cand, o); items[i].OK() {
						break
					}
				}
				return nil
			})
		}
		_ = g.Wait()
		return items
	}
	whole := func(items []Item) bool {
		for _, it := range items {
			if !it.OK() && it.Requirement.IsRequired() {
				return false
			}
		}
		return true
	}

	members := make([]int, len(reqs))
	for i := range members {
		members[i] = i
	}
	if o.Dir != "" {
		if _, err := look(members, func(i int) ([]query.SearchTarget, error) { return r.planner.PlanLocal(bases[i], o.Dir) }); err != nil {
			return all(Failed, err)
		}
		if fams := choose().Families(); len(fams) > 0 {
			fam := fams[0]
			// Only an optional member can be absent from it; look for that
			// one on the servers, in this family alone.
			local := choose()
			var absent []int
			for i := range reqs {
				if len(local.Candidates(i, fam)) == 0 && !o.LocalOnly {
					absent = append(absent, i)
				}
			}
			if _, err := look(absent, func(i int) ([]query.SearchTarget, error) {
				return r.planner.Plan(fam.Pin(bases[i]))
			}); err != nil {
				return all(Failed, err)
			}
			out.Family = fam
			return take(choose(), fam), out
		}
	}
	if o.LocalOnly {
		return all(Missing, fmt.Errorf("%s: %w", explain(), ErrNotLocal))
	}

	unreachable, err := look(members, func(i int) ([]query.SearchTarget, error) { return r.planner.Plan(bases[i]) })
	if err != nil {
		return all(Failed, err)
	}
	c := choose()
	var first error
	for _, fam := range c.Families() {
		items := take(c, fam)
		if whole(items) {
			out.Family = fam
			return items, out
		}
		if ctx.Err() != nil {
			return items, out
		}
		for _, it := range items {
			if first == nil && !it.OK() && it.Requirement.IsRequired() {
				first = fmt.Errorf("family %s: %s: %w", fam, describe(it.Requirement), it.Err)
			}
		}
	}
	switch {
	case first != nil:
		explain()
		return all(Failed, fmt.Errorf("no family could be fetched whole; the preferred one failed: %w", first))
	case unreachable > 0:
		return all(Unreachable, fmt.Errorf("%s: %w", explain(), ErrUnreachable))
	}
	return all(Missing, fmt.Errorf("%s: %w", explain(), ErrMissing))
}
