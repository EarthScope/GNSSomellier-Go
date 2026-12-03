// Package app is the high-level entry point: an App loads the specifications,
// owns the network client, and answers queries built with a fluent Query.
//
//	a, err := app.New(app.Options{})
//	defer a.Close()
//
//	report, err := a.Query().
//		ForProduct("ORBIT").
//		On(query.Date(date)).
//		On(query.Quality("FINAL")).
//		Sources("COD", "ESA").
//		Search(ctx)
//
// With Options.BaseDir set, a search looks in that directory first, and
// Download in place of Search fetches what is not already there.
//
// An App wires together the packages beneath it and adds no logic of its own:
// catalog (what the specs declare), query (where to look), search (looking),
// network (talking to servers), fetch (downloading into the local directory)
// and resolve (making a set of products complete). Each is usable without it.
package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/fetch"
	"github.com/EarthScope/GNSSomellier-Go/pkg/network"
	"github.com/EarthScope/GNSSomellier-Go/pkg/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/resolve"
	"github.com/EarthScope/GNSSomellier-Go/pkg/search"
	"github.com/EarthScope/GNSSomellier-Go/pkg/specifications"
)

// Options configures an App. The zero value uses the built-in specifications
// and every default.
type Options struct {
	// BaseDir is the local cache directory. When set, a search looks there
	// before asking any server, and Download and Resolve store what they
	// fetch there, laid out as the catalog's layouts declare. Empty means
	// search only.
	BaseDir string
	// StagingBytes caps the total size of downloads in progress at once.
	// Zero selects fetch.DefaultStagingBytes.
	StagingBytes int64
	// SpecDir is a directory of specifications to use in place of the
	// built-in ones. Empty uses $GNSSOMMELIER_SPECS when it is set, and the
	// built-in specifications otherwise.
	SpecDir string
	// Network configures timeouts, retries and where server health is
	// remembered between runs.
	Network network.Options
	// HedgeDelay is how long a server may go unanswered before the next
	// mirror is asked alongside it. Zero selects search.DefaultHedgeDelay; a
	// negative value never hedges.
	HedgeDelay time.Duration
}

// App is a configured GNSS product finder. Construct one with New and Close
// it when done. It is safe for concurrent use, AddDependency included.
type App struct {
	cat     *catalog.Catalog
	net     *network.Client
	planner *query.Planner
	finder  *search.Finder
	// baseDir is the local cache directory, absolute; "" when there is none.
	baseDir  string
	fetcher  *fetch.Fetcher
	resolver *resolve.Resolver

	// dependencies holds what AddDependency added, by name.
	mu           sync.Mutex
	dependencies map[string]*specifications.Dependency
}

// New loads the specifications and returns an App over them.
func New(o Options) (*App, error) {
	cat, err := loadCatalog(o.SpecDir)
	if err != nil {
		return nil, err
	}
	return NewFromCatalog(cat, o)
}

// NewFromCatalog returns an App over a catalog the caller compiled.
// Options.SpecDir is ignored.
func NewFromCatalog(cat *catalog.Catalog, o Options) (*App, error) {
	baseDir := ""
	if o.BaseDir != "" {
		if strings.Contains(o.BaseDir, "://") {
			return nil, fmt.Errorf("app: BaseDir %q is not a local directory", o.BaseDir)
		}
		var err error
		if baseDir, err = filepath.Abs(o.BaseDir); err != nil {
			return nil, err
		}
	}
	net := network.New(o.Network)
	a := &App{
		cat:          cat,
		net:          net,
		planner:      query.NewPlanner(cat),
		finder:       search.New(net, search.Options{HedgeDelay: o.HedgeDelay}),
		baseDir:      baseDir,
		dependencies: map[string]*specifications.Dependency{},
		fetcher:      fetch.New(net, cat.Layouts(), o.StagingBytes),
	}
	a.resolver = resolve.New(cat, a.planner, a.finder, a.fetcher)
	return a, nil
}

// loadCatalog picks the specifications: the named directory, else the one
// $GNSSOMMELIER_SPECS names, else the built-in ones.
func loadCatalog(specDir string) (*catalog.Catalog, error) {
	if specDir == "" {
		specDir = os.Getenv(SpecsEnv)
	}
	if specDir == "" {
		return DefaultCatalog()
	}
	return LoadCatalog(specDir)
}

// Catalog returns the compiled specifications: every product, center, server
// and offering.
func (a *App) Catalog() *catalog.Catalog { return a.cat }

// Network returns the client the App talks to servers with, for fetching a
// result or reading its statistics.
func (a *App) Network() *network.Client { return a.net }

// Planner returns the App's query planner.
func (a *App) Planner() *query.Planner { return a.planner }

// Finder returns the App's finder.
func (a *App) Finder() *search.Finder { return a.finder }

// BaseDir returns the local cache directory as an absolute path, or "" when
// the App was created without one.
func (a *App) BaseDir() string { return a.baseDir }

// Fetcher returns the App's downloader.
func (a *App) Fetcher() *fetch.Fetcher { return a.fetcher }

// Resolver returns the App's dependency-spec resolver.
func (a *App) Resolver() *resolve.Resolver { return a.resolver }

// Query starts a query. See Query.
func (a *App) Query() Query { return Query{app: a} }

// Close waits for operations in progress, releases connections, and saves the
// server health record.
func (a *App) Close() error { return a.net.Close() }
