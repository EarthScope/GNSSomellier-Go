# GNSSomellier-Go — layers, abstractions and interfaces

Status: as built, 2026-12-02 (uncommitted). It replaces the earlier proposal, most of which the migration into `pkg/` carried out in a different shape. `.blueprint/concerns.md` lists who owns what and what is still open.

## 1. Principles

1. **Imports go down only.** The core stays pure, and only the command handles signals. `internal/archtest` enforces it.
2. **`pkg/app` is the front door, not the only door.** Every package beneath it is importable and usable alone; `App` adds wiring and no logic.
3. **The network package owns everything about talking to a server**: limits, retries, listing reuse and health. The layers above decide what to ask for and in what order.
4. **Planning is pure.** A query becomes search targets without touching a server or a disk. The local cache is a directory path given as an argument, never state the planner holds.
5. **Local storage is a server.** A local cache directory is searched as a `File` server, so one finder and one ranking rule serve both local and remote lookups.
6. **Resolution is idempotent, and that is its only "already done?" logic.** No manifests, leases or stores.

## 2. Layers

```
rank 6  Interface      cmd/gnssommelier
rank 5  Composition    pkg/app            (App, fluent Query and Resolution, default catalog)
rank 4  Services       pkg/search   pkg/fetch   pkg/resolve
rank 3  Adapters       pkg/network  pkg/provenance
rank 2  Model          pkg/catalog  pkg/query
rank 1  Specification  pkg/specifications
rank 0  Primitives     specs (data)  pkg/template  internal/flight
```

| Layer | Responsible for | Must not know about |
|---|---|---|
| Specification | Decoding YAML into structs with source positions, rejecting unknown keys | Validation across files, dates, the network |
| Model | Products, fields, centers, servers, offerings and layouts as compiled values. Planning a query into search targets. Classifying filenames. Where a product is stored locally | I/O of any kind |
| Adapters | One outside system each: servers and buckets, provenance files | Products, queries, dependencies |
| Services | Finding search targets, downloading a result, resolving a dependency | Process signals, CLI flags, environment variables |
| Composition | Building one configured graph from options; the fluent builders | Policy |
| Interface | Flags, output, exit codes, signals | Anything below `pkg/app` except its types |

## 3. Abstractions

### Model (rank 2)

- **`catalog.Catalog`**: the compiled specifications. Read-only and safe to share. `app.DefaultCatalog()` compiles the built-in ones once.
- **`catalog.Sources`**: decoded but uncompiled spec files, filled with `AddTreeFS` and compiled with `catalog.Compile`.
- **`catalog.Server`**: one endpoint a center declares, resolved and validated: an enumerated `Protocol` (`FTP`, `FTPS`, `HTTP`, `HTTPS`, `SFTP`, `S3`, `File`), `Host`, `Base`, credentials from the hostname URL, `Auth`, `MaxConns`. A plain value.
- **`catalog.Offering`**: one product variant served by one center from one server and directory.
- **`query.Query`**: what to look for: product, date, versions, variants, `Where` filters, centers.
- **`query.SearchTarget`**: one place a product may be. It carries the offering, a `Source` name, the server, the rendered directory, the filename pattern, the literal `Prefix`, the exact `Name` when there is one, and the bound values. `Key()` groups copies of one file.
- **`query.Planner`**: `Plan(Query) → []SearchTarget` on the servers, and `PlanLocal(Query, dir)` for a local cache directory. Pure.
- **`query.Classifier`**: `Classify(filename) → product and field values`. The reverse of planning.
- **`query.Param`**: a named parameter for the fluent builders. `query.Date` and `query.Quality` are the two.
- **The local cache** has no type of its own. It is a directory path passed as an argument: `Planner.PlanLocal(query, dir)` plans the same files against it, `Fetcher.One(ctx, result, dir)` downloads into it, and `resolve.Options.Dir` names it for a resolution. `App` holds one such path, from `Options.BaseDir`.

### Adapters (rank 3)

- **`network.Client`**: `List(ctx, server, dir, prefix)`, `Stat`, `Fetch`, `Down`, `AnsweredSince`, `Stats`, `Close`. Addressed with `catalog.Server` values.
- **`backend`** (unexported): one per protocol, safe for concurrent use. Only the FTP backend holds a connection pool.
- **`limiter`** (unexported): the per-server concurrency limit, with one permit held back for listings. It is the core of the package; the connection pool is an FTP detail.
- **`network.Rewinder`**: a download destination that can be reset, which is what allows a transfer to be retried.

### Services (rank 4)

- **`search.Lister`**: what a search needs from the network (`List`, `Down`, `AnsweredSince`). `*network.Client` satisfies it; a test can script it.
- **`search.Finder`**: `Find(ctx, targets, preferences) → Report`. Groups targets into copy sets, walks each with hedging, matches filenames, ranks.
- **`search.Result`**: one file found, with its `SearchTarget`, `Source`, server, path and values. `Local()` says whether it is on disk.
- **`search.Report`**: results, failures, and `Absent()` to tell "nothing there" from "could not tell".
- **`search.Preference`**: ranks by a field without excluding.
- **`fetch.Fetcher`**: `One` and `All` download results into the local directory and return an `Outcome` each.
- **`resolve.Resolver`**: `Resolve(ctx, spec, date, Options) → Result`, one `Item` per dependency. `Options` has `LocalOnly` and `DryRun`.

### Composition (rank 5)

- **`app.App`**: built with `app.New(Options)` or `app.NewFromCatalog`. Exposes `Catalog`, `Network`, `Planner`, `Finder`, `Fetcher`, `Resolver`, `BaseDir`.
- **`app.Query`**: `ForProduct`, `On`, `OnRange`, `Step`, `Where`, `Sources`, `Versions`, `Variants`, `Prefer`, `Limit`; then `Targets`, `Search` or `Download`, each taking an optional `app.Scope` (`Everywhere`, `LocalOnly`, `RemoteOnly`).
- **`specifications.Dependency`**: a named list of `Requirement`s (a product plus constraints) with preferences, loaded from YAML. `App.AddDependency` keeps it in a map by name.
- **`app.Resolution`**: started with `App.Dependency(name)`; `On`, `OnRange`, `Step`; then `Resolve` or `ResolveRange`.

## 4. Public interface

```go
// Specifications
func app.DefaultCatalog() (*catalog.Catalog, error)
func app.DefaultSources() (catalog.Sources, error)
func app.LoadCatalog(dir string) (*catalog.Catalog, error)
func (s *catalog.Sources) AddTreeFS(fsys fs.FS, label string) error
func catalog.Compile(src catalog.Sources) (*catalog.Catalog, error)
func specifications.LoadDependency(path string) (*specifications.Dependency, error)

// App
func app.New(o app.Options) (*app.App, error)
func app.NewFromCatalog(cat *catalog.Catalog, o app.Options) (*app.App, error)
func (a *App) Close() error

// One product
func (a *App) Query() app.Query
func (q Query) On(params ...query.Param) Query        // query.Date, query.Quality
func (q Query) Targets(scope ...app.Scope) ([]query.SearchTarget, error) // plan only
func (q Query) Search(ctx, scope ...app.Scope) (search.Report, error)
func (q Query) Download(ctx, scope ...app.Scope) ([]fetch.Outcome, search.Report, error)
const app.Everywhere, app.LocalOnly, app.RemoteOnly

// A dependency
func (a *App) AddDependency(dep *specifications.Dependency) error
func (a *App) Dependencies() []string                  // names added
func (a *App) Dependency(name string) app.Resolution
func (r Resolution) Resolve(ctx, resolve.Options) (resolve.Result, error)
func (r Resolution) ResolveRange(ctx, resolve.Options) ([]resolve.Result, error)

// Errors
var network.ErrNotFound, network.ErrServerDown, network.ErrTimeout, network.ErrStalled
var search.ErrAbandoned
var resolve.ErrNotLocal, resolve.ErrMissing, resolve.ErrUnreachable
```

The three verbs for one product:

```go
q := a.Query().ForProduct("ORBIT").On(query.Date(d)).On(query.Quality("FINAL")).Sources("CDDIS")
targets, _ := q.Targets()        // where it would look
report, _ := q.Search(ctx)       // what exists
outcomes, _, _ := q.Download(ctx)
```

## 5. Dependency direction check

- The model layer imports only specifications and primitives. No package in ranks 0–2 imports `net`, `os/exec`, `os/signal` or `pkg/network`; `archtest` checks it.
- `pkg/search` depends on the network through the `Lister` interface. `pkg/fetch` and `pkg/app` take the concrete `*network.Client`.
- `pkg/resolve` composes `query.Planner`, `search.Finder` and `fetch.Fetcher`, and holds no state of its own.
- `pkg/fetch` imports `pkg/search` for `Result`, which is a public type with a public target, so a result built by hand can be fetched.
- `pkg/network` and `pkg/fetch` import `internal/flight`. That is the one edge from `pkg/` into `internal/`.

## 6. What this does not settle

- **Coordination between processes.** Leases, per-date manifests and store publishing were removed on purpose and are to be handled elsewhere. Two processes resolving the same date may both download a file.
- **A record of what satisfied a dependency.** Each resolve re-derives it from what is on disk; only per-file provenance is written.
- **RINEX.** No remote center offers RINEX products yet, and stations and sessions have no named parameters.
- **Direct fetch.** `SearchTarget.Name` exists for fetching a file without listing its directory, but nothing uses it, and the `.*` suffix on long-name templates means it is almost never set.
- **Credentials.** A server is anonymous unless its hostname URL carries a user and password; `~/.netrc` is not read.
- **The Python client.** The fluent surface mirrors `ProductQuery`, but `Sources` takes center IDs only, and the JSON shapes the CLI prints are not fixed jointly.
- **Tests.** The service and composition layers have none; see `.blueprint/concerns.md`.
