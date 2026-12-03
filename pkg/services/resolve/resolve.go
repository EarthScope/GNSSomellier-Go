// Package resolve makes a dependency complete for a date: it finds every
// product the dependency names and brings the missing ones into local storage.
//
// A dependency is a YAML file, read with specifications.LoadDependency
// and used as it is. Nothing compiles it: a product or field it names that
// the catalog does not have is reported against that requirement when it is
// resolved.
//
// Resolving is idempotent, and that is the whole of its "is it already done?"
// logic. Each requirement is looked for in local storage first, so a dependency that
// is already complete is confirmed by listing local directories and no server
// is asked. Only what is missing is searched for and downloaded.
//
// For each requirement, in order:
//
//  1. Local storage: a file already there satisfies it.
//  2. The preference cascade: the dependency's first preference is tried one value
//     at a time (say AAA=COD, then AAA=GFZ), stopping at the first that finds
//     anything, then the search without it.
//  3. The best match is downloaded.
//
// Requirements a dependency groups into a bundle are resolved together, so
// that they come from one family; see bundle.go. Python's `refresh_on_force`
// key is not decoded.
//
// The package coordinates nothing between processes. Two processes resolving
// the same date may both download a file; each download is staged and renamed
// into place, so neither sees a partial file.
package resolve

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/fetch"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
	"golang.org/x/sync/errgroup"
)

var (
	// ErrNotLocal reports a requirement that is not in local storage, from a
	// resolution told not to look anywhere else.
	ErrNotLocal = errors.New("not in local storage")
	// ErrMissing reports a requirement no source has: every server asked
	// answered, and none had it. For a recent date it is usually not
	// published yet.
	ErrMissing = errors.New("not found on any source")
	// ErrUnreachable reports a requirement that was not found, where some
	// servers could not be asked. It may be there.
	ErrUnreachable = errors.New("not found, and some sources could not be reached")
)

// Status says how a requirement was satisfied, or why it was not.
type Status string

const (
	// Local means the file was already in local storage.
	Local Status = "local"
	// Fetched means the file was downloaded.
	Fetched Status = "fetched"
	// Remote means the file was found on a server and not downloaded,
	// because the resolution was a dry run.
	Remote Status = "remote"
	// Missing means no source has the file. See ErrMissing and ErrNotLocal.
	Missing Status = "missing"
	// Unreachable means it was not found and some sources could not be
	// asked. See ErrUnreachable.
	Unreachable Status = "unreachable"
	// Failed means it was found but could not be searched for or downloaded.
	Failed Status = "failed"
)

// Item is the outcome for one requirement.
type Item struct {
	// Requirement is the dependency's declaration this item answers.
	Requirement specifications.Requirement
	Status      Status
	// Path is the file in local storage, set when Status is Local or
	// Fetched.
	Path string
	// URI is where the file was found: its local path, or its location on a
	// server.
	URI string
	// Source is the center it was found at, or query.LocalSource.
	Source string
	// Values holds the file's field values, such as AAA and TTT.
	Values map[string]string
	// Bytes is how many bytes were downloaded; zero unless Status is Fetched.
	Bytes int64
	// Err explains a Missing, Unreachable or Failed item.
	Err error
}

// OK reports whether the requirement is satisfied.
func (it Item) OK() bool {
	return it.Status == Local || it.Status == Fetched || it.Status == Remote
}

// Result is the outcome of resolving one dependency for one date.
type Result struct {
	Dependency string
	Date       time.Time
	// Items has one entry per requirement, in the dependency's order.
	Items []Item
}

// Complete reports whether every requirement that is not optional is satisfied.
func (r Result) Complete() bool { return r.Err() == nil }

// Err returns nil when every requirement that is not optional is satisfied, and otherwise
// an error joining what is wrong with each that is not. errors.Is finds
// ErrNotLocal, ErrMissing and ErrUnreachable in it.
func (r Result) Err() error {
	var errs []error
	for _, it := range r.Items {
		if it.OK() || !it.Requirement.IsRequired() {
			continue
		}
		errs = append(errs, fmt.Errorf("%s %s: %s: %w", r.Dependency, r.Date.Format(time.DateOnly), describe(it.Requirement), it.Err))
	}
	return errors.Join(errs...)
}

// Path returns the local path of the first satisfied requirement on product.
// A dependency may name one product several times with different constraints; Items
// tells them apart.
func (r Result) Path(product string) (string, bool) {
	for _, it := range r.Items {
		if string(it.Requirement.Product) == product && it.Path != "" {
			return it.Path, true
		}
	}
	return "", false
}

// Paths returns the local path of every satisfied requirement, in the dependency's
// order.
func (r Result) Paths() []string {
	var out []string
	for _, it := range r.Items {
		if it.Path != "" {
			out = append(out, it.Path)
		}
	}
	return out
}

// describe names a requirement by its product and constraints.
func describe(d specifications.Requirement) string {
	if len(d.Constraints) == 0 {
		return string(d.Product)
	}
	keys := slices.Sorted(maps.Keys(d.Constraints))
	s := string(d.Product) + " ("
	for i, k := range keys {
		if i > 0 {
			s += " "
		}
		s += k + "=" + string(d.Constraints[k])
	}
	return s + ")"
}

// Options tunes one resolution. The zero value looks locally, then on the
// servers, and downloads what is missing.
type Options struct {
	// Dir is the local cache directory: where each requirement is looked for
	// first, and where what is missing is downloaded. It may be empty only
	// for a DryRun, which then looks on the servers alone.
	Dir string
	// LocalOnly looks only in Dir and contacts no server. A requirement that
	// is not there is Missing with ErrNotLocal.
	LocalOnly bool
	// DryRun finds every requirement and reports where it would come from,
	// but downloads nothing.
	DryRun bool
}

// Resolver resolves dependencies. It is safe for concurrent use.
type Resolver struct {
	cat     *catalog.Catalog
	planner *query.Planner
	finder  *search.Finder
	fetcher *fetch.Fetcher
}

// New returns a Resolver that plans against cat, looks through finder, and
// downloads with fetcher. The local cache directory is given with each
// Resolve, in Options.Dir.
func New(cat *catalog.Catalog, planner *query.Planner, finder *search.Finder, fetcher *fetch.Fetcher) *Resolver {
	return &Resolver{cat: cat, planner: planner, finder: finder, fetcher: fetcher}
}

// Resolve makes dep complete for date and reports each requirement's outcome.
// Requirements are resolved concurrently; the servers' own limits bound what
// reaches them.
//
// The error is nil only when every requirement that is not optional is satisfied; it is
// then Result.Err, or ctx's cause when ctx ended. The Result is returned
// either way.
func (r *Resolver) Resolve(ctx context.Context, dep *specifications.Dependency, date time.Time, o Options) (Result, error) {
	reqs := dep.Requirements
	res := Result{Dependency: dep.Name, Date: date, Items: make([]Item, len(reqs))}
	if o.Dir == "" && !o.DryRun {
		return res, fmt.Errorf("resolve: no local directory: set Options.Dir")
	}

	var prefs []search.Preference
	for _, p := range dep.Preferences {
		field, order, err := r.cat.Parameters().Resolve(p.Parameter, p.Sorting...)
		if err != nil {
			return res, fmt.Errorf("%s: preference: %w", dep.Name, err)
		}
		prefs = append(prefs, search.Preference{Field: field, Order: order})
	}

	members, err := bundleMembers(dep)
	if err != nil {
		return res, err
	}
	bundled := map[int]bool{}
	for _, idx := range members {
		for _, i := range idx {
			bundled[i] = true
		}
	}

	var g errgroup.Group
	for i := range reqs {
		if bundled[i] {
			continue
		}
		g.Go(func() error {
			res.Items[i] = r.resolveRequirement(ctx, reqs[i], prefs, date, o)
			return nil
		})
	}
	for b, idx := range members {
		g.Go(func() error {
			in := make([]specifications.Requirement, len(idx))
			for j, i := range idx {
				in[j] = reqs[i]
			}
			for j, it := range r.resolveBundle(ctx, dep.Bundles[b], in, prefs, date, o) {
				res.Items[idx[j]] = it
			}
			return nil
		})
	}
	_ = g.Wait()
	if ctx.Err() != nil {
		return res, context.Cause(ctx)
	}
	return res, res.Err()
}

// resolveRequirement finds, and unless told otherwise fetches, one requirement.
func (r *Resolver) resolveRequirement(ctx context.Context, req specifications.Requirement, prefs []search.Preference, date time.Time, o Options) Item {
	item := Item{Requirement: req}
	fail := func(err error) Item {
		item.Status, item.Err = Failed, err
		return item
	}

	where, err := r.constraints(req.Constraints)
	if err != nil {
		return fail(err)
	}
	base := query.Query{Product: string(req.Product), Date: date, Where: where}
	// Local storage first: no server is asked for anything already there.
	if o.Dir != "" {
		local, err := r.planner.PlanLocal(base, o.Dir)
		if err != nil {
			return fail(err)
		}
		rep, err := r.finder.Find(ctx, local, prefs, true)
		if err != nil {
			return fail(err)
		}
		if len(rep.Results) > 0 {
			return r.take(ctx, req, rep.Results[0], o)
		}
	}
	if o.LocalOnly {
		item.Status, item.Err = Missing, ErrNotLocal
		return item
	}

	unreachable := 0
	for _, step := range r.cascade(base, prefs) {
		targets, err := r.planner.Plan(step.query)
		if err != nil {
			return fail(err)
		}
		// Greedy: a requirement needs one good file, not every copy of it.
		rep, err := r.finder.Find(ctx, targets, step.prefs, true)
		if err != nil {
			return fail(err)
		}
		unreachable += len(rep.Failures)
		if len(rep.Results) == 0 {
			continue
		}
		return r.take(ctx, req, rep.Results[0], o)
	}

	if unreachable > 0 {
		item.Status, item.Err = Unreachable, ErrUnreachable
	} else {
		item.Status, item.Err = Missing, ErrMissing
	}
	return item
}

// take turns a file that was found into a requirement's outcome: a file in
// local storage is used where it is, and one on a server is downloaded unless
// this is a dry run.
func (r *Resolver) take(ctx context.Context, req specifications.Requirement, found search.Result, o Options) Item {
	item := Item{Requirement: req, Source: found.Source, Values: found.Values}
	if found.Local() {
		item.Status = Local
		item.Path = filepath.Join(found.Server.Base, filepath.FromSlash(found.Path()))
		item.URI = item.Path
		return item
	}
	item.URI = found.URI()
	if o.DryRun {
		item.Status = Remote
		return item
	}
	out := r.fetcher.One(ctx, found, o.Dir)
	if !out.OK() {
		item.Status, item.Err = Failed, out.Err
		return item
	}
	item.Status, item.Path, item.Bytes = Fetched, out.Path, out.Bytes
	return item
}

// step is one search of a cascade.
type step struct {
	query query.Query
	prefs []search.Preference
}

// cascade returns the searches to try in order, stopping at the first that
// finds anything.
//
// Only the first preference cascades, because it is the one that decides which
// servers are contacted: AAA=COD searches only centers serving CODE products.
// Later preferences (TTT) choose among files in directories already listed and
// just rank. Preferences rank rather than exclude, so the cascade ends with the
// unrestricted search, for files outside the preference list.
//
// A preference on a field the product's filename does not have cannot narrow
// anything, and would repeat one search per value, so it does not cascade.
func (r *Resolver) cascade(base query.Query, prefs []search.Preference) []step {
	if len(prefs) == 0 || !r.references(base.Product, prefs[0].Field) {
		return []step{{base, prefs}}
	}
	first, rest := prefs[0], prefs[1:]
	allowed := base.Where[first.Field]

	var out []step
	for _, v := range first.Order {
		if len(allowed) > 0 && !slices.Contains(allowed, v) {
			continue
		}
		q := base
		q.Where = maps.Clone(base.Where)
		if q.Where == nil {
			q.Where = map[string][]string{}
		}
		q.Where[first.Field] = []string{v}
		out = append(out, step{q, rest})
	}
	return append(out, step{base, prefs})
}

// references reports whether any variant of product has field in its filename.
func (r *Resolver) references(product, field string) bool {
	for _, v := range r.cat.Product(product) {
		if slices.Contains(v.Filename().Fields(), field) {
			return true
		}
	}
	return false
}

// constraints turns a requirement's single-valued constraints into a query's
// filters, naming each as the catalog does (so `prodquality: FINAL` and
// `TTT: FIN` are the same constraint). A constraint the catalog cannot name
// is an error: the planner would ignore it, and the requirement would then
// match files its author meant to exclude.
func (r *Resolver) constraints(c map[string]specifications.Str) (map[string][]string, error) {
	if len(c) == 0 {
		return nil, nil
	}
	out := make(map[string][]string, len(c))
	for k, v := range c {
		field, codes, err := r.cat.Parameters().Resolve(k, string(v))
		if err != nil {
			return nil, fmt.Errorf("constraint: %w", err)
		}
		out[field] = codes
	}
	return out, nil
}
