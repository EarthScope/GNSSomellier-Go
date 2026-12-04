// Package resolve makes a dependency complete for a date: it finds every
// product the dependency names and brings the missing ones into local storage.
//
// A dependency is a YAML file, read with specifications.LoadDependency
// and used as it is. Nothing compiles it. Each Resolve or ResolveRange binds
// it to the catalog once, naming its preferences, constraints and coherence
// fields as the catalog does, whatever number of dates it covers. A product
// or field the catalog does not have is reported against the requirement
// that names it.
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
//
// Example. Make a dependency complete for a day and read where its files are.
// A Resolver comes ready-made from app.App.Resolver:
//
//	dep, err := specifications.LoadDependency("gipsyx-final.yaml")
//	if err != nil {
//		return err
//	}
//	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
//	res, err := resolver.Resolve(ctx, dep, day, resolve.Options{Dir: "/data/gnss"})
//	for _, it := range res.Items {
//		fmt.Println(it.Status, it.Requirement.Product, it.Path)
//	}
//	if err != nil {
//		return err // a required product is missing; res says which
//	}
//	path, ok := res.Path("JPL_GNSS_POS")
//
// Options{LocalOnly: true} asks no server, and Options{DryRun: true} downloads
// nothing.
package resolve

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/provenance"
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
	// Status says how the requirement was satisfied, or why it was not.
	Status Status
	// Found is the file taken for the requirement. It is nil when no file
	// was taken: Missing, Unreachable, or Failed before one was found.
	Found *search.Result
	// Fetch is what downloading Found did, when it was downloaded: whether a
	// copy was already there, was transferred, or replaced a corrupt one,
	// and whether it was expanded. It is nil for a file used where it was
	// found, and for a dry run.
	Fetch *fetch.Outcome
	// Path is the file in local storage, set when Status is Local or
	// Fetched.
	Path string
	// Hash is the digest of the file at Path, "sha256:<hex>", as its
	// provenance sidecar records it. It is "" when there is no Path or no
	// sidecar; the file is not read to compute one.
	Hash string
	// Size is the size of the file at Path in bytes, or -1 when there is no
	// Path.
	Size int64
	// Err explains a Missing, Unreachable or Failed item.
	Err error
}

// URI is where the file was found: its path in local storage, or its
// location on a server. It is "" when no file was found.
func (it Item) URI() string {
	switch {
	case it.Found == nil:
		return ""
	case it.Found.Local():
		return it.Found.LocalPath()
	}
	return it.Found.URI()
}

// Source is the center the file was found at, or query.LocalSource.
func (it Item) Source() string {
	if it.Found == nil {
		return ""
	}
	return it.Found.Source
}

// Values holds the file's field values, such as AAA and TTT.
func (it Item) Values() map[string]string {
	if it.Found == nil {
		return nil
	}
	return it.Found.Values
}

// Bytes is how many bytes were downloaded for the item.
func (it Item) Bytes() int64 {
	if it.Fetch == nil {
		return 0
	}
	return it.Fetch.Bytes
}

// OK reports whether the requirement is satisfied.
func (it Item) OK() bool {
	return it.Status == Local || it.Status == Fetched || it.Status == Remote
}

// Result is the outcome of resolving one dependency for one date.
type Result struct {
	// Dependency is the name of the dependency that was resolved.
	Dependency string
	// Date is the day it was resolved for.
	Date time.Time
	// Items has one entry per requirement, in the dependency's order.
	Items []Item
	// Bundles has one entry per bundle, in the dependency's order.
	Bundles []Bundle
}

// Bundle is what one of a dependency's bundles resolved to.
type Bundle struct {
	// Name is the bundle's name in the dependency.
	Name string
	// Products are the bundle's members, in the dependency's order.
	Products []string
	// Family is the family every member was taken from. It is zero when no
	// family could be had whole.
	Family Family
	// Closest is, when Family is zero, the best-ranked family any member was
	// found in, and Lacks the required products it was not found with. Both
	// are zero when nothing was found, or when the bundle failed before
	// searching.
	Closest Family
	Lacks   []string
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
		s += k + "=" + strings.Join(d.Constraints[k], ",")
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
	b, err := r.bind(dep)
	if err != nil {
		return Result{Dependency: dep.Name, Date: date}, err
	}
	return r.resolve(ctx, b, date, o)
}

// rangeInFlight is how many dates of a range are resolved at once. Each date
// already resolves its requirements concurrently, and the servers' limits
// bound what reaches them, so this only keeps a long range from planning
// every date up front.
const rangeInFlight = 4

// ResolveRange resolves dep for each of dates and returns one Result per
// date, in order. The dependency is bound to the catalog once for all of
// them. The error joins the dates that are not complete; the Results are
// returned either way.
func (r *Resolver) ResolveRange(ctx context.Context, dep *specifications.Dependency, dates []time.Time, o Options) ([]Result, error) {
	b, err := r.bind(dep)
	if err != nil {
		return nil, err
	}
	results := make([]Result, len(dates))
	errs := make([]error, len(dates))
	var g errgroup.Group
	g.SetLimit(rangeInFlight)
	for i, date := range dates {
		g.Go(func() error {
			results[i], errs[i] = r.resolve(ctx, b, date, o)
			return nil
		})
	}
	_ = g.Wait()
	if ctx.Err() != nil {
		return results, context.Cause(ctx)
	}
	return results, errors.Join(errs...)
}

// resolve makes a bound dependency complete for one date.
func (r *Resolver) resolve(ctx context.Context, b *binding, date time.Time, o Options) (Result, error) {
	reqs := b.reqs
	res := Result{Dependency: b.dep.Name, Date: date, Items: make([]Item, len(reqs)), Bundles: make([]Bundle, len(b.bundles))}
	if o.Dir == "" && !o.DryRun {
		return res, fmt.Errorf("resolve: no local directory: set Options.Dir")
	}

	var g errgroup.Group
	for _, i := range b.unbundled {
		g.Go(func() error {
			res.Items[i] = r.resolveRequirement(ctx, reqs[i], b.prefs, date, o)
			return nil
		})
	}
	for k, bb := range b.bundles {
		g.Go(func() error {
			in := make([]bound, len(bb.members))
			for j, i := range bb.members {
				in[j] = reqs[i]
			}
			items, bundle := r.resolveBundle(ctx, bb, in, b.prefs, date, o)
			for j, it := range items {
				res.Items[bb.members[j]] = it
			}
			res.Bundles[k] = bundle
			return nil
		})
	}
	_ = g.Wait()
	for i := range res.Items {
		res.Items[i].describeFile()
	}
	if ctx.Err() != nil {
		return res, context.Cause(ctx)
	}
	return res, res.Err()
}

// describeFile fills in Hash and Size from the file at Path and its sidecar.
func (it *Item) describeFile() {
	it.Hash, it.Size = "", -1
	if it.Path == "" {
		return
	}
	info, err := os.Stat(it.Path)
	if err != nil {
		return
	}
	it.Size = info.Size()
	// A sidecar whose size disagrees with the file is from before the file
	// was replaced, so its hash is not the file's.
	if hash, size, ok := provenance.Recorded(it.Path); ok && (size < 0 || size == it.Size) {
		it.Hash = hash
	}
}

// resolveRequirement finds, and unless told otherwise fetches, one requirement.
func (r *Resolver) resolveRequirement(ctx context.Context, br bound, prefs []search.Preference, date time.Time, o Options) Item {
	req := br.req
	item := Item{Requirement: req}
	fail := func(err error) Item {
		item.Status, item.Err = Failed, err
		return item
	}
	if br.err != nil {
		return fail(br.err)
	}
	base := br.query(date)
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
	item := Item{Requirement: req, Found: &found}
	if found.Local() {
		item.Status, item.Path = Local, found.LocalPath()
		return item
	}
	if o.DryRun {
		item.Status = Remote
		return item
	}
	out := r.fetcher.One(ctx, found, o.Dir)
	item.Fetch = &out
	if !out.OK() {
		item.Status, item.Err = Failed, out.Err
		return item
	}
	item.Status, item.Path = Fetched, out.Path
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
