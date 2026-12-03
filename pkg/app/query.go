package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/fetch"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
)

// Query is a fluent builder for a product search. Start one with App.Query,
// narrow it with the chained methods, and run it with Search.
//
// A Query is a value: every method returns a new Query and leaves the
// receiver unchanged, so a partly built query can be kept and reused.
//
//	orbits := a.Query().ForProduct("ORBIT").Prefer("TTT", "FIN", "RAP", "ULT")
//	monday, err := orbits.On(mon).Search(ctx)
//	week, err := orbits.OnRange(mon, sun).Search(ctx)
type Query struct {
	app *App

	product    string
	start, end time.Time
	step       time.Duration
	where      map[string][]string
	sources    []string
	versions   []string
	variants   []string
	prefs      []search.Preference
	limit      int
	// err is the first mistake made while building the query. It is
	// reported when the query is run, so a chain never has to be broken to
	// check it.
	err error
}

// ForProduct sets the product to look for, by catalog ID, e.g. "ORBIT".
func (q Query) ForProduct(id string) Query {
	q.product = id
	return q
}

// On sets the processing date.
func (q Query) On(date time.Time) Query {
	q.start, q.end = date, date
	return q
}

// OnRange sets a range of dates, both ends included. The search runs for
// every date in it, one day apart unless Step says otherwise, and the results
// come back as one ranked list.
func (q Query) OnRange(start, end time.Time) Query {
	q.start, q.end = start, end
	return q
}

// Step sets the interval between the dates of an OnRange query. The default
// is one day.
func (q Query) Step(d time.Duration) Query {
	q.step = d
	return q
}

// Where hard-filters a parameter to the given values: a file must have one of
// them, and a center that serves none of them is not asked. Calls for
// different parameters combine; a second call for the same one replaces the
// first.
//
// The parameter and its values may be given by the catalog's codes or by the
// readable names the catalog declares for them, in any case; see
// catalog.ParameterRegistry.Resolve. A name or value the catalog does not
// have is reported when the query is run.
//
//	.Where("prodquality", "final").Where("SMP", "05M", "15M")   // prodquality is TTT
func (q Query) Where(name string, values ...string) Query {
	field, codes, ok := q.resolve(name, values)
	if !ok {
		return q
	}
	q.where = maps.Clone(q.where)
	if q.where == nil {
		q.where = map[string][]string{}
	}
	q.where[field] = codes
	return q
}

// resolve names a parameter and its values as the catalog does. On a mistake
// it records the first one in q.err and reports false.
func (q *Query) resolve(name string, values []string) (string, []string, bool) {
	if q.app == nil {
		return "", nil, false // reported when the query is run
	}
	field, codes, err := q.app.cat.Parameters().Resolve(name, values...)
	if err != nil {
		if q.err == nil {
			q.err = fmt.Errorf("app: %w", err)
		}
		return "", nil, false
	}
	return field, codes, true
}

// FromHostSources restricts the search to these centers, by ID. With none, every
// center that offers the product is asked.
func (q Query) FromHostSources(centers ...string) Query {
	q.sources = slices.Clone(centers)
	return q
}

// Versions restricts the search to these versions of the product's format.
func (q Query) Versions(versions ...string) Query {
	q.versions = slices.Clone(versions)
	return q
}

// Variants restricts the search to these variants of the product's format.
func (q Query) Variants(variants ...string) Query {
	q.variants = slices.Clone(variants)
	return q
}

// Prefer ranks results by a field without excluding any: files whose value
// comes earlier in order sort first, and files with a value not in order sort
// last. Calls accumulate, and an earlier call outranks a later one. The
// parameter and values are named as for Where.
//
//	.Prefer("TTT", "FIN", "RAP", "ULT").Prefer("AAA", "COD", "GFZ")
func (q Query) Prefer(name string, order ...string) Query {
	field, codes, ok := q.resolve(name, order)
	if !ok {
		return q
	}
	q.prefs = append(slices.Clone(q.prefs), search.Preference{Field: field, Order: codes})
	return q
}

// Limit caps how many files Download fetches: the n best. Zero, the default,
// fetches every file found.
func (q Query) Limit(n int) Query {
	q.limit = n
	return q
}

// Scope says where a query looks. It is an argument to Targets, Search and
// Download; without one a query looks Everywhere.
type Scope int

const (
	// Everywhere looks in the App's local cache directory first, then on the
	// servers. A file found locally is not asked for remotely. Without a
	// local cache directory it is the same as RemoteOnly.
	Everywhere Scope = iota
	// LocalOnly looks only in the local cache directory, answering "is it
	// already on disk?" without contacting any server.
	LocalOnly
	// RemoteOnly asks only the servers, ignoring the local cache directory.
	RemoteOnly
)

// scopeOf returns the scope a caller passed, or Everywhere.
func scopeOf(scope []Scope) (Scope, error) {
	switch len(scope) {
	case 0:
		return Everywhere, nil
	case 1:
		return scope[0], nil
	}
	return 0, errors.New("app: give at most one scope")
}

// Targets plans the query without contacting any server: the directories it
// would list and the filename patterns it would match, for every date. The
// local cache targets come first, and a search tries them first.
func (q Query) Targets(scope ...Scope) ([]query.SearchTarget, error) {
	where, err := scopeOf(scope)
	if err != nil {
		return nil, err
	}
	requests, err := q.requests()
	if err != nil {
		return nil, err
	}
	dir := q.app.baseDir
	if where == LocalOnly && dir == "" {
		return nil, errors.New("app: no local cache directory: create the App with Options.BaseDir")
	}

	var local, remote []query.SearchTarget
	for _, r := range requests {
		if where != RemoteOnly && dir != "" {
			ts, err := q.app.planner.PlanLocal(r, dir)
			if err != nil {
				return nil, err
			}
			local = append(local, ts...)
		}
		if where != LocalOnly {
			ts, err := q.app.planner.Plan(r)
			if err != nil {
				return nil, err
			}
			remote = append(remote, ts...)
		}
	}
	return append(local, remote...), nil
}

// requests checks the builder and returns one planner query per date.
func (q Query) requests() ([]query.Query, error) {
	if q.app == nil {
		return nil, errors.New("app: query was not started with App.Query")
	}
	if q.err != nil {
		return nil, q.err
	}
	if q.product == "" {
		return nil, errors.New("app: no product: call ForProduct before Search")
	}
	if q.start.IsZero() {
		return nil, errors.New("app: no date: call On or OnRange before Search")
	}
	if q.end.Before(q.start) {
		return nil, fmt.Errorf("app: range start %s is after its end %s",
			q.start.Format(time.DateOnly), q.end.Format(time.DateOnly))
	}
	step := q.step
	if step <= 0 {
		step = 24 * time.Hour
	}
	var out []query.Query
	for date := q.start; !date.After(q.end); date = date.Add(step) {
		out = append(out, query.Query{
			Product:  q.product,
			Date:     date,
			Versions: q.versions,
			Variants: q.variants,
			Where:    q.where,
			Centers:  q.sources,
		})
	}
	return out, nil
}

// Search runs the query and returns what it found, best first, beside any
// directories that could not be listed. It waits for every server, so a slow
// or unreachable one costs its timeout. Pass LocalOnly or RemoteOnly to look
// in one place only:
//
//	report, err := q.Search(ctx)                // local cache, then servers
//	report, err := q.Search(ctx, app.LocalOnly) // no network
func (q Query) Search(ctx context.Context, scope ...Scope) (search.Report, error) {
	targets, err := q.Targets(scope...)
	if err != nil {
		return search.Report{}, err
	}
	// Not greedy: a search reports everything, so it waits for every server.
	return q.app.finder.Find(ctx, targets, q.prefs, false)
}

// Download runs the query and fetches what it found into the App's local
// cache directory, returning one outcome per file in ranked order. A file
// already there is not fetched again. It needs an App created with
// Options.BaseDir.
//
// The report is returned too, so a caller can tell "nothing to download" from
// "some servers could not be asked".
func (q Query) Download(ctx context.Context, scope ...Scope) ([]fetch.Outcome, search.Report, error) {
	if q.app == nil {
		return nil, search.Report{}, errors.New("app: query was not started with App.Query")
	}
	if q.app.baseDir == "" {
		return nil, search.Report{}, errors.New("app: nowhere to download to: create the App with Options.BaseDir")
	}
	rep, err := q.Search(ctx, scope...)
	if err != nil {
		return nil, rep, err
	}
	results := rep.Results
	if q.limit > 0 && len(results) > q.limit {
		results = results[:q.limit]
	}
	outcomes, err := q.app.fetcher.All(ctx, results, q.app.baseDir)
	return outcomes, rep, err
}
