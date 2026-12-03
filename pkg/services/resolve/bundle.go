package resolve

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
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

// resolveBundle resolves the requirements of one bundle together and returns
// one item per requirement, in order.
func (r *Resolver) resolveBundle(ctx context.Context, b specifications.Bundle, reqs []specifications.Requirement, prefs []search.Preference, date time.Time, o Options) []Item {
	names := []string(b.Coherence)
	if len(names) == 0 {
		names = specifications.DefaultCoherence
	}
	all := func(status Status, err error) []Item {
		items := make([]Item, len(reqs))
		for i, req := range reqs {
			items[i] = Item{Requirement: req, Status: status, Err: fmt.Errorf("bundle %s: %w", b.Name, err)}
		}
		return items
	}
	fields := make([]string, len(names))
	for i, n := range names {
		field, _, err := r.cat.Parameters().Resolve(n)
		if err != nil {
			return all(Failed, fmt.Errorf("coherence: %w", err))
		}
		fields[i] = field
	}
	bases := make([]query.Query, len(reqs))
	for i, req := range reqs {
		where, err := r.constraints(req.Constraints)
		if err != nil {
			return all(Failed, fmt.Errorf("%s: %w", describe(req), err))
		}
		bases[i] = query.Query{Product: string(req.Product), Date: date, Where: where}
	}

	// cands[i] holds member i's candidates by family, best first within each.
	cands := make([]map[string][]search.Result, len(reqs))
	for i := range cands {
		cands[i] = map[string][]search.Result{}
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
			for _, c := range rep.Results {
				k := family(fields, c.Values)
				cands[i][k] = append(cands[i][k], c)
			}
		}
		return unreachable, nil
	}
	// families returns the families every required member has a candidate
	// in, best first; with no required member, every family seen.
	families := func() []string {
		seen := map[string]int{}
		required := 0
		for i, req := range reqs {
			if !req.IsRequired() {
				continue
			}
			required++
			for k := range cands[i] {
				seen[k]++
			}
		}
		if required == 0 {
			for i := range reqs {
				for k := range cands[i] {
					seen[k] = 0
				}
			}
		}
		var out []string
		for k, n := range seen {
			if n == required {
				out = append(out, k)
			}
		}
		sortFamilies(out, fields, prefs)
		return out
	}
	// take resolves every member from one family.
	take := func(fam string) []Item {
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
				for _, c := range cands[i][fam] {
					if items[i] = r.take(ctx, req, c, o); items[i].OK() {
						break
					}
				}
				return nil
			})
		}
		_ = g.Wait()
		return items
	}
	complete := func(items []Item) bool {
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
		if fams := families(); len(fams) > 0 {
			fam := fams[0]
			// Only an optional member can be absent from it; look for that
			// one on the servers, in this family alone.
			var absent []int
			for i := range reqs {
				if len(cands[i][fam]) == 0 && !o.LocalOnly {
					absent = append(absent, i)
				}
			}
			if _, err := look(absent, func(i int) ([]query.SearchTarget, error) {
				return r.planner.Plan(pin(bases[i], fields, fam))
			}); err != nil {
				return all(Failed, err)
			}
			return take(fam)
		}
	}
	if o.LocalOnly {
		return all(Missing, fmt.Errorf("%s: %w", closest(reqs, cands, fields, prefs), ErrNotLocal))
	}

	unreachable, err := look(members, func(i int) ([]query.SearchTarget, error) { return r.planner.Plan(bases[i]) })
	if err != nil {
		return all(Failed, err)
	}
	var first error
	for _, fam := range families() {
		items := take(fam)
		if complete(items) {
			return items
		}
		if ctx.Err() != nil {
			return items
		}
		for _, it := range items {
			if first == nil && !it.OK() && it.Requirement.IsRequired() {
				first = fmt.Errorf("family %s: %s: %w", show(fam), describe(it.Requirement), it.Err)
			}
		}
	}
	switch {
	case first != nil:
		return all(Failed, fmt.Errorf("no family could be fetched whole; the preferred one failed: %w", first))
	case unreachable > 0:
		return all(Unreachable, fmt.Errorf("%s: %w", closest(reqs, cands, fields, prefs), ErrUnreachable))
	}
	return all(Missing, fmt.Errorf("%s: %w", closest(reqs, cands, fields, prefs), ErrMissing))
}

// family is the key of the family a file with values belongs to: its value
// for each coherence field, in order. A field the file does not have is "".
func family(fields []string, values map[string]string) string {
	vs := make([]string, len(fields))
	for i, f := range fields {
		vs[i] = values[f]
	}
	return strings.Join(vs, "\x00")
}

// show prints a family key for a message, as COD/FIN/OPS.
func show(fam string) string { return strings.ReplaceAll(fam, "\x00", "/") }

// pin narrows q to one family.
func pin(q query.Query, fields []string, fam string) query.Query {
	q.Where = maps.Clone(q.Where)
	if q.Where == nil {
		q.Where = map[string][]string{}
	}
	for i, v := range strings.Split(fam, "\x00") {
		if v != "" {
			q.Where[fields[i]] = []string{v}
		}
	}
	return q
}

// sortFamilies orders family keys by the preferences, in order, then by key
// so the order is total. A preference on a field that is not a coherence
// field cannot tell families apart and is skipped.
func sortFamilies(fams, fields []string, prefs []search.Preference) {
	rank := func(fam string) []int {
		vs := strings.Split(fam, "\x00")
		var out []int
		for _, p := range prefs {
			at := slices.Index(fields, p.Field)
			if at < 0 {
				continue
			}
			n := slices.IndexFunc(p.Order, func(want string) bool { return strings.EqualFold(want, vs[at]) })
			if n < 0 {
				n = len(p.Order)
			}
			out = append(out, n)
		}
		return out
	}
	slices.SortFunc(fams, func(a, b string) int {
		return cmp.Or(slices.Compare(rank(a), rank(b)), cmp.Compare(a, b))
	})
}

// closest says why no family is complete: which required members the best
// family by preference lacks.
func closest(reqs []specifications.Requirement, cands []map[string][]search.Result, fields []string, prefs []search.Preference) string {
	seen := map[string]bool{}
	for i := range cands {
		for k := range cands[i] {
			seen[k] = true
		}
	}
	if len(seen) == 0 {
		return "no member was found"
	}
	fams := slices.Collect(maps.Keys(seen))
	sortFamilies(fams, fields, prefs)
	var lacks []string
	for i, req := range reqs {
		if req.IsRequired() && len(cands[i][fams[0]]) == 0 {
			lacks = append(lacks, string(req.Product))
		}
	}
	return fmt.Sprintf("no family (%s) has every required member; the preferred one found, %s, lacks %s",
		strings.Join(fields, "/"), show(fams[0]), strings.Join(lacks, ", "))
}
