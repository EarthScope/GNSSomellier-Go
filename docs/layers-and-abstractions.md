# GNSSomellier-Go — layers, abstractions and interfaces

Status: as built, 2026-12-02 (uncommitted). It replaces the earlier proposal, most of which the migration into `pkg/` carried out in a different shape. [concerns.md](concerns.md) lists who owns what and what is still open.

## 1. Principles

1. **Imports go down only.** The core stays pure. `internal/archtest` was meant to enforce it but was never committed, so the rule holds by convention ([ADR-0001](adr/0001-layers-by-folder.md)).
2. **`pkg/app` is the front door, not the only door.** Every package beneath it is importable and usable alone; `App` adds wiring and no logic.
3. **The network package owns everything about talking to a server**: limits, retries, listing reuse and health. The layers above decide what to ask for and in what order.
4. **Planning is pure.** A query becomes search targets without touching a server or a disk. The local cache is a directory path given as an argument, never state the planner holds.
5. **Local storage is a server.** A local cache directory is searched as a `File` server, so one finder and one ranking rule serve both local and remote lookups.
6. **Resolution is idempotent, and that is its only "already done?" logic.** No manifests, leases or stores.

## 2. Layers

```
rank 5  Interface      cmd/gnssommelier
rank 4  Defaults       pkg/defaults        (the built-in catalog, an App over it, the default health file)
rank 3  Composition    pkg/app             (App, fluent Query and Resolution)
rank 2  Services       pkg/services/       search   fetch   resolve
rank 1  Adapters       pkg/adapters/       network  provenance
rank 0  Model          pkg/model/          catalog  query  specifications  template
                       pkg/defaults/specs (data)
```

| Layer | Responsible for | Must not know about |
|---|---|---|
| Model | Decoding YAML into structs with source positions, rejecting unknown keys. Products, fields, centers, servers, offerings and layouts as compiled values. Planning a query into search targets. Classifying filenames. Where a product is stored locally | I/O of any kind |
| Adapters | One outside system each: servers and buckets, provenance files | Products, queries, dependencies |
| Services | Finding search targets, downloading a result, resolving a dependency | Process signals, CLI flags, environment variables |
| Composition | Building one configured graph from options; the fluent builders | Policy |
| Defaults | The built-in specifications as a catalog, an App over them, where server health is kept by default | Flags, output |
| Interface | Flags, output, exit codes, signals | Anything below `pkg/app` except its types |

## 3. Abstractions

### Model (rank 0)

- **`catalog.Catalog`**: the compiled specifications. Read-only and safe to share. `defaults.Catalog()` compiles the built-in ones once.
- **`catalog.Sources`**: decoded but uncompiled spec files, filled with `AddTreeFS` and compiled with `catalog.Compile`.
- **`catalog.Server`**: one endpoint a center declares, resolved and validated: an enumerated `Protocol` (`FTP`, `FTPS`, `HTTP`, `HTTPS`, `SFTP`, `S3`, `File`), `Host`, `Base`, credentials from the hostname URL, `Auth`, `MaxConns`, `Unlisted`. A plain value.
- **`catalog.Offering`**: one product variant served by one center from one server and directory.
- **`query.Query`**: what to look for: product, date, versions, variants, `Where` filters, centers.
- **`query.SearchTarget`**: one place a product may be. It carries the offering, a `Source` name, the server, the rendered directory, the filename pattern, the literal `Prefix`, the exact `Name` when there is one, and the bound values. `Key()` groups copies of one file.
- **`query.Planner`**: `Plan(Query) → []SearchTarget` on the servers, and `PlanLocal(Query, dir)` for a local cache directory. Pure.
- **`query.Classifier`**: `Classify(filename) → product and field values`. The reverse of planning.
- **`catalog.ParameterRegistry.Resolve(name, values...)`**: the one place readable names meet the catalog. The query-names spec (`query/query_spec.yaml`, loaded by `specifications.LoadQueryNames`) binds a readable name to a field (`prodquality` to `TTT`) and may name some of its values (`FINAL` for `FIN`); `CompileParameters` checks each binding against the fields; `Resolve` turns a name and values as a person gives them into the field and its codes, and rejects an unknown name, a value that does not fit the field's pattern, and a field the date computes. `app.Query.Where` and `Prefer`, a dependency's constraints, preferences and coherence fields, and the command's flags all pass through it. `query.Query.Where` below it holds codes only.
- **The local cache** has no type of its own. It is a directory path passed as an argument: `Planner.PlanLocal(query, dir)` plans the same files against it, `Fetcher.One(ctx, result, dir)` downloads into it, and `resolve.Options.Dir` names it for a resolution. `App` holds one such path, from `Options.BaseDir`.

### Adapters (rank 1)

- **`network.Manager`**: `List(ctx, server, dir, prefix)`, `Stat`, `Fetch`, `Down`, `AnsweredSince`, `Stats`, `Close`. Addressed with `catalog.Server` values.
- **`backend`** (unexported): one per protocol, safe for concurrent use. The FTP and SFTP backends hold connections, in one shared generic `connPool`; the others have none.
- **`limiter`** (unexported): the per-server concurrency limit, with one permit held back for listings. It is the core of the package; the connection pool is a detail of the two protocols with stateful connections.
- **`network.Rewinder`**: a download destination that can be reset, which is what allows a transfer to be retried.

### Services (rank 2)

- **`search.Finder`**: `Find(ctx, targets, preferences, greedy) → Report`. With `greedy` false it waits for every server; with it true it stops waiting on servers that have never answered once a file is found. Groups targets into copy sets, walks each with hedging, matches filenames, ranks.
- **`search.Result`**: one file found, with its `SearchTarget`, `Source`, server, path and values. `Local()` says whether it is on disk.
- **`search.Report`**: results, failures, and `Absent()` to tell "nothing there" from "could not tell".
- **`search.Preference`**: ranks by a field without excluding.
- **`fetch.Fetcher`**: `One` and `All` download results into the local directory and return an `Outcome` each.
- **`resolve.Resolver`**: `Resolve(ctx, dependency, date, Options) → Result`, one `Item` per requirement. `Options` has `LocalOnly` and `DryRun`. Requirements in a bundle are resolved together: every candidate is searched for (not greedily), grouped by the coherence fields, and the best family by preference that has every required member is taken. A bundle resolves whole or not at all.

### Composition (rank 3)

- **`app.App`**: built with `app.New(catalog, Options)`, or `defaults.App(Options)` for the built-in specifications. Exposes `Catalog`, `Network`, `Planner`, `Finder`, `Fetcher`, `Resolver`, `BaseDir`.
- **`app.Query`**: `ForProduct`, `On`, `OnRange`, `Step`, `Where`, `Sources`, `Versions`, `Variants`, `Prefer`, `Limit`; then `Targets`, `Search` or `Download`, each taking an optional `app.Scope` (`Everywhere`, `LocalOnly`, `RemoteOnly`).
- **`specifications.Dependency`**: a named list of `Requirement`s (a product plus constraints) with preferences and `Bundle`s (member products and the coherence fields they must share; default `AAA`, `TTT`, `PPP`), loaded from YAML. `App.AddDependency` keeps it in a map by name.
- **`app.Resolution`**: started with `App.Dependency(name)`; `On`, `OnRange`, `Step`; then `Resolve` or `ResolveRange`.

## 4. Public interface

```go
// Specifications
func defaults.Catalog() (*catalog.Catalog, error)
func defaults.Sources() (catalog.Sources, error)
func defaults.LoadCatalog(dir string) (*catalog.Catalog, error)
func defaults.App(o app.Options) (*app.App, error)
func defaults.Dependencies() ([]*specifications.Dependency, error)   // gipsyx-final, gipsyx-rapid
func defaults.HealthFile() string
func (s *catalog.Sources) AddTreeFS(fsys fs.FS, label string) error
func catalog.Compile(src catalog.Sources) (*catalog.Catalog, error)
func specifications.LoadDependency(path string) (*specifications.Dependency, error)

// App
func app.New(cat *catalog.Catalog, o app.Options) (*app.App, error)
func (a *App) Close() error

// One product
func (a *App) Query() app.Query
func (q Query) On(date time.Time) Query
func (q Query) Where(name string, values ...string) Query   // codes or readable names
func (ps catalog.ParameterRegistry) Resolve(name string, values ...string) (field string, codes []string, err error)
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
var network.ErrNotFound, network.ErrDenied, network.ErrServerDown, network.ErrTimeout, network.ErrStalled
var search.ErrAbandoned, search.ErrUnlistable
var resolve.ErrNotLocal, resolve.ErrMissing, resolve.ErrUnreachable
```

The three verbs for one product:

```go
q := a.Query().ForProduct("ORBIT").On(d).Where("prodquality", "FINAL").Sources("CDDIS")
targets, _ := q.Targets()        // where it would look
report, _ := q.Search(ctx)       // what exists
outcomes, _, _ := q.Download(ctx)
```

## 5. Dependency direction check

- A package's parent folder is its layer: `pkg/model`, `pkg/adapters`, `pkg/services`. `archtest` ranks by that folder, so a new package is placed by where it is put. Within a folder packages may import each other (in `pkg/model`: `catalog` and `query` use `specifications` and `template`).
- No package under `pkg/model` imports `net`, `os/exec`, `os/signal` or `pkg/adapters/network`; `archtest` checks it.
- `pkg/services/search` takes a `search.Lister` (List, Stat, Down, AnsweredSince). It came back once a fake was written: the search tests script one to check hedging, abandonment and down-skipping, which a `File` server cannot exercise because file servers keep no health record. `network.Manager` is the other implementation. `pkg/services/fetch` and `pkg/app` still take the concrete `*network.Manager`; fetch's tests run it against a `File` server in a temporary directory.
- `pkg/services/resolve` composes `query.Planner`, `search.Finder` and `fetch.Fetcher`, and holds no state of its own.
- `pkg/services/fetch` imports `pkg/services/search` for `Result`, which is a public type with a public target, so a result built by hand can be fetched.
- Nothing in `pkg/` imports from `internal/`, which holds only `archtest`. Sharing and keeping listings is an unexported part of `pkg/adapters/network` (`shared.go`); `pkg/services/fetch` keeps two callers off one file with a lock per destination, and relies on its own on-disk check to make the second one a cache hit.

## 6. What this does not settle

- **Coordination between processes.** Leases, per-date manifests and store publishing were removed on purpose and are to be handled elsewhere. Two processes resolving the same date may both download a file.
- **A record of what satisfied a dependency.** Each resolve re-derives it from what is on disk; only per-file provenance is written.
- **RINEX.** No remote center offers RINEX products yet, and stations and sessions have no named parameters.
- **Direct fetch.** `SearchTarget.Name` gives the file's name when every field is bound (the file is that name, or that name plus a compression suffix). Only a server declared `listing: false` uses it: the search asks for that name instead of listing. Every other server is still listed.
- **Credentials.** FTP, FTPS and SFTP servers are anonymous unless their hostname URL carries a user and password. HTTPS requests without one are sent the netrc entry for the host they go to (`app.New` reads `$NETRC` or `~/.netrc`); there is no netrc for the other protocols, and no other credentials file.
- **The Python client.** The fluent surface mirrors `ProductQuery`, but `Sources` takes center IDs only, and the JSON shapes the CLI prints are not fixed jointly.
- **Tests.** Every package has tests that need no network; live checks against the real servers are the scripts in `dev/` ([ADR-0015](adr/0015-tests-need-no-network.md)).
