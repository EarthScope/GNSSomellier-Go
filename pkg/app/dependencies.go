package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/resolve"
	"github.com/EarthScope/GNSSomellier-Go/pkg/specifications"
	"golang.org/x/sync/errgroup"
)

// AddDependency adds a dependency to the App: a named list of the products
// some processing needs together, loaded from a YAML file with
// specifications.LoadDependency. It is kept under its name, for Dependency to
// find. Adding a second dependency with the same name is an error.
//
//	dep, err := specifications.LoadDependency("gipsyx-final.yaml")
//	err = a.AddDependency(dep)
func (a *App) AddDependency(dep *specifications.Dependency) error {
	if dep == nil || dep.Name == "" {
		return errors.New("app: a dependency needs a name")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, dup := a.dependencies[dep.Name]; dup {
		return fmt.Errorf("app: dependency %q is already added", dep.Name)
	}
	a.dependencies[dep.Name] = dep
	return nil
}

// Dependencies returns the names of the dependencies added, sorted.
func (a *App) Dependencies() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Sorted(maps.Keys(a.dependencies))
}

// Resolution is a fluent builder for making a dependency complete for a
// date. Start one with App.Dependency, give it a date, and run it with
// Resolve.
//
//	res, err := a.Dependency("gipsyx-final").On(query.Date(date)).Resolve(ctx, resolve.Options{})
//	path, ok := res.Path("JPL_GNSS")
//
// Resolving is idempotent: files already in the local cache directory are
// found there and nothing is asked of any server, so it is the one call a job
// needs whether or not the date was resolved before. With
// resolve.Options{LocalOnly: true} it never contacts a server, and reports
// what is not there. The cache directory is the App's BaseDir unless
// resolve.Options.Dir names another.
//
// Like Query, a Resolution is a value; every method returns a new one.
type Resolution struct {
	app *App
	dep *specifications.Dependency

	start, end time.Time
	step       time.Duration
	// err is the first mistake made while building; Resolve reports it.
	err error
}

// Dependency starts a resolution of the dependency added under name. A name
// that was not added is reported by Resolve.
func (a *App) Dependency(name string) Resolution {
	a.mu.Lock()
	dep, ok := a.dependencies[name]
	a.mu.Unlock()
	if !ok {
		return Resolution{app: a, err: fmt.Errorf("app: unknown dependency %q (added: %v)", name, a.Dependencies())}
	}
	return Resolution{app: a, dep: dep}
}

// On sets what to resolve the dependency on, by named parameter only. It
// takes the processing date, with query.Date; the dependency's own
// constraints decide the rest, so query.Quality is an error here.
//
//	.On(query.Date(day))
func (d Resolution) On(params ...query.Param) Resolution {
	for _, p := range params {
		switch p := p.(type) {
		case query.Date:
			d.start, d.end = p.Time(), p.Time()
		case query.Quality:
			if d.err == nil {
				d.err = errors.New("app: a dependency's own constraints decide quality: On takes only query.Date here")
			}
		}
	}
	return d
}

// OnRange sets a range of dates, both ends included, one day apart unless
// Step says otherwise. Run it with ResolveRange.
func (d Resolution) OnRange(start, end time.Time) Resolution {
	d.start, d.end = start, end
	return d
}

// Step sets the interval between the dates of an OnRange. The default is one
// day.
func (d Resolution) Step(step time.Duration) Resolution {
	d.step = step
	return d
}

// Resolve makes the dependency complete for the date given to On, and returns
// where each of its products is. The error is nil only when every required
// product is satisfied; the Result says what happened to each either way.
func (d Resolution) Resolve(ctx context.Context, o resolve.Options) (resolve.Result, error) {
	dep, dates, err := d.prepare()
	if err != nil {
		return resolve.Result{}, err
	}
	if len(dates) != 1 {
		return resolve.Result{}, errors.New("app: Resolve takes one date: use On(query.Date(...)), or ResolveRange for a range")
	}
	return d.app.resolver.Resolve(ctx, dep, dates[0], d.options(o))
}

// rangeInFlight is how many dates of a range are resolved at once. Each date
// already resolves its dependencies concurrently, and the servers' limits
// bound what reaches them, so this only keeps a long range from planning
// every date up front.
const rangeInFlight = 4

// ResolveRange makes the dependency complete for every date given with OnRange (or
// On), and returns one Result per date, in date order. The error joins the
// dates that are not complete; the Results are returned either way.
func (d Resolution) ResolveRange(ctx context.Context, o resolve.Options) ([]resolve.Result, error) {
	dep, dates, err := d.prepare()
	if err != nil {
		return nil, err
	}
	results := make([]resolve.Result, len(dates))
	errs := make([]error, len(dates))
	var g errgroup.Group
	g.SetLimit(rangeInFlight)
	for i, date := range dates {
		g.Go(func() error {
			results[i], errs[i] = d.app.resolver.Resolve(ctx, dep, date, d.options(o))
			return nil
		})
	}
	_ = g.Wait()
	if ctx.Err() != nil {
		return results, context.Cause(ctx)
	}
	return results, errors.Join(errs...)
}

// options fills in the App's local cache directory when the caller named
// none.
func (d Resolution) options(o resolve.Options) resolve.Options {
	if o.Dir == "" {
		o.Dir = d.app.baseDir
	}
	return o
}

// prepare checks the builder and returns the dependency and the dates to
// resolve it for.
func (d Resolution) prepare() (*specifications.Dependency, []time.Time, error) {
	if d.app == nil {
		return nil, nil, errors.New("app: resolution was not started with App.Dependency")
	}
	if d.err != nil {
		return nil, nil, d.err
	}
	if d.start.IsZero() {
		return nil, nil, errors.New("app: no date: call On(query.Date(...)) or OnRange before Resolve")
	}
	if d.end.Before(d.start) {
		return nil, nil, fmt.Errorf("app: range start %s is after its end %s",
			d.start.Format(time.DateOnly), d.end.Format(time.DateOnly))
	}
	step := d.step
	if step <= 0 {
		step = 24 * time.Hour
	}
	var dates []time.Time
	for date := d.start; !date.After(d.end); date = date.Add(step) {
		dates = append(dates, date)
	}
	return d.dep, dates, nil
}
