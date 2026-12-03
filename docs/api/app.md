# pkg/app API

The high-level entry point: an `App` over a compiled catalog, a fluent `Query` for finding and downloading GNSS (Global Navigation Satellite System) products, and a fluent `Resolution` for making a dependency complete for a date.

This page lists what the package exports. The full reference, with every doc comment, is printed by `go doc`.

## Package app

- **Import path:** `github.com/EarthScope/GNSSomellier-Go/pkg/app`
- **Source:** `pkg/app`
- **Full reference:** `go doc -all ./pkg/app`

An `App` takes a compiled catalog, owns the network manager, and answers queries. It wires together the packages beneath it and adds no logic of its own: `catalog` (what the specs declare), `query` (where to look), `search` (looking), `network` (talking to servers), `fetch` (downloading into the local cache directory) and `resolve` (making a set of products complete). Each of those is usable without it. With `Options.BaseDir` set, a search looks in that directory first, and `Download` in place of `Search` fetches what is not already there.

```go
a, err := defaults.App(app.Options{BaseDir: "/data/gnss"})
if err != nil {
	log.Fatal(err)
}
defer a.Close()

report, err := a.Query().
	ForProduct("ORBIT").
	On(time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)).
	Where("prodquality", "FINAL").
	FromHostSources("COD").
	Search(ctx)
```

### App

| Name | Description |
|---|---|
| `type App` | A configured GNSS product finder. Construct one with `New` and `Close` it when done. Safe for concurrent use, `AddDependency` included. |
| `func New(cat *catalog.Catalog, o Options) (*App, error)` | Returns an App over `cat`. For the built-in specifications use `defaults.App`. |
| `(*App) Query() Query` | Starts a query. |
| `(*App) AddDependency(dep *specifications.Dependency) error` | Adds a dependency (a named list of the products some processing needs together) under its name. A second dependency with the same name is an error. |
| `(*App) Dependency(name string) Resolution` | Starts a resolution of the dependency added under `name`. An unknown name is reported by `Resolve`. |
| `(*App) Dependencies() []string` | The names of the dependencies added, sorted. |
| `(*App) BaseDir() string` | The local cache directory as an absolute path, or `""` when the App was created without one. |
| `(*App) Catalog() *catalog.Catalog` | The compiled specifications: every product, center, server and offering. |
| `(*App) Network() *network.Manager` | The client the App talks to servers with. |
| `(*App) Planner() *query.Planner` | The App's query planner. |
| `(*App) Finder() *search.Finder` | The App's finder. |
| `(*App) Fetcher() *fetch.Fetcher` | The App's downloader. |
| `(*App) Resolver() *resolve.Resolver` | The App's dependency resolver. |
| `(*App) Close() error` | Waits for operations in progress, releases connections, and saves the server health record. |

### Options

`Options` configures an App. The zero value uses every default.

| Field | Type | Description |
|---|---|---|
| `BaseDir` | `string` | The local cache directory. When set, a search looks there before asking any server, and `Download` and `Resolve` store what they fetch there. Empty means search only. |
| `StagingBytes` | `int64` | Caps the total size of downloads in progress at once. Zero selects `fetch.DefaultStagingBytes`. |
| `Network` | `network.Options` | Timeouts, retries, where server health is remembered between runs, and HTTPS credentials. When `Network.Credentials` is nil, `New` reads `network.DefaultNetrc()` (`$NETRC`, else `~/.netrc`); a malformed file makes `New` fail. |
| `HedgeDelay` | `time.Duration` | How long a server may go unanswered before the next mirror is asked alongside it. Zero selects `search.DefaultHedgeDelay`; a negative value never hedges. |

### Query

A `Query` is a value: every method returns a new `Query` and leaves the receiver unchanged, so a partly built query can be kept and reused.

| Method | Description |
|---|---|
| `ForProduct(id string) Query` | Sets the product to look for, by catalog ID, e.g. `"ORBIT"`. |
| `On(date time.Time) Query` | Sets the processing date. |
| `OnRange(start, end time.Time) Query` | Sets a range of dates, both ends included. Results come back as one ranked list. |
| `Step(d time.Duration) Query` | The interval between the dates of an `OnRange` query. The default is one day. |
| `Where(name string, values ...string) Query` | Hard-filters a parameter to the given values. Names and values may be catalog codes or the readable names the catalog declares, in any case. |
| `Prefer(name string, order ...string) Query` | Ranks results by a field without excluding any. Calls accumulate; an earlier call outranks a later one. |
| `FromHostSources(centers ...string) Query` | Restricts the search to these centers, by ID. With none, every center that offers the product is asked. |
| `Versions(versions ...string) Query` | Restricts the search to these versions of the product's format. |
| `Variants(variants ...string) Query` | Restricts the search to these variants of the product's format. |
| `Limit(n int) Query` | Caps how many files `Download` fetches: the `n` best. Zero fetches every file found. |
| `Targets(scope ...Scope) ([]query.SearchTarget, error)` | Plans the query without contacting any server: the directories it would list and the filename patterns it would match. |
| `Search(ctx context.Context, scope ...Scope) (search.Report, error)` | Runs the query and returns what it found, best first, beside any directories that could not be listed. |
| `Download(ctx context.Context, scope ...Scope) ([]fetch.Outcome, search.Report, error)` | Runs the query and fetches what it found into the local cache directory. Needs an App created with `Options.BaseDir`. |

### Scope

`Scope` says where a query looks. It is an optional argument to `Targets`, `Search` and `Download`.

| Constant | Description |
|---|---|
| `Everywhere` | The local cache directory first, then the servers. The default. Without a local cache directory it is the same as `RemoteOnly`. |
| `LocalOnly` | Only the local cache directory; no server is contacted. |
| `RemoteOnly` | Only the servers, ignoring the local cache directory. |

### Resolution

A `Resolution` makes a dependency complete for a date. Like `Query`, it is a value. Resolving is idempotent: files already in the local cache directory are found there and no server is asked.

| Method | Description |
|---|---|
| `On(date time.Time) Resolution` | Sets the date to resolve the dependency for. |
| `OnRange(start, end time.Time) Resolution` | Sets a range of dates, both ends included. Run it with `ResolveRange`. |
| `Step(step time.Duration) Resolution` | The interval between the dates of an `OnRange`. The default is one day. |
| `Resolve(ctx context.Context, o resolve.Options) (resolve.Result, error)` | Makes the dependency complete for the date given to `On`. The error is nil only when every required product is satisfied. |
| `ResolveRange(ctx context.Context, o resolve.Options) ([]resolve.Result, error)` | Makes the dependency complete for every date, returning one `Result` per date in date order. |

## Command-line interface

The Python project documents a `gpm-cli` package here. This module has no command-line tool in its source tree: there is no `cmd/` directory. The runnable programs are the examples under `examples/` and the two development scripts under `dev/` (`gipsyx_dependency.go`, `pride_dependency.go`), all of which call the packages listed on these pages.
