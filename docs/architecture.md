# GNSSomellier-Go: Layers & Abstractions

> Architecture blueprint for the packages under `pkg/` in the module `github.com/EarthScope/GNSSomellier-Go`

A few terms used throughout:

- A **product** is a kind of GNSS (Global Navigation Satellite System) data file, such as `ORBIT` or `CLOCK`.
- A **center** is a data center that serves products, such as `CDDIS`. Each center declares one or more **servers**.
- A **specification** (spec) is a YAML file that declares parameters, filename formats, products, centers or local storage layouts.
- The **catalog** is every specification compiled into one read-only value.
- The **local cache directory** is a directory on disk where downloaded products are kept, for example `/data/gnss`.
- A **dependency** is a named list of the products some processing task needs together.

---

## Application Boundaries

| Boundary | Direction | Packages | Operations |
|---|---|---|---|
| **Network** (FTP/FTPS, SFTP) | Outbound | `pkg/adapters/network` (`network.Manager`) | List directories, stat and download files |
| **Network** (HTTP/HTTPS) | Outbound | `pkg/adapters/network` (`network.Manager`) | List directories (HTML index pages), stat and download files |
| **Network** (S3) | Outbound | `pkg/adapters/network` (`network.Manager`) | List a bucket by prefix, stat and download objects |
| **Filesystem** (built-in specs) | Read | `pkg/defaults/specs` (`specs.FS`), `pkg/model/specifications` | Decode the embedded YAML specs; or a directory of specs in their place |
| **Filesystem** (dependency files) | Read | `pkg/model/specifications` | `LoadDependency(path)` reads one dependency YAML file |
| **Filesystem** (local cache directory) | Read | `pkg/adapters/network` (the `File` protocol) | List the cache directory as if it were a server |
| **Filesystem** (local cache directory) | Write | `pkg/adapters/provenance` | Stage, verify and rename files into place; write provenance sidecars |
| **Filesystem** (server health record) | Read/Write | `pkg/adapters/network` | Remember between runs which servers failed to answer |
| **User input** | Inbound | `pkg/app` (`app.Query`, `app.Resolution`) | Date, product name, filters, preferences |

The local cache is always a local directory. `app.New` rejects an `Options.BaseDir` that contains `://`. S3 is only a protocol for reading from a center.

The source tree has no command-line program. The inbound boundary is the Go API in `pkg/app`, which the runnable programs under `examples/` and the two scripts under `dev/` (`dev/gipsyx_dependency.go`, `dev/pride_dependency.go`) call through `defaults.App`.

---

## Layer Definitions

```text
┌──────────────────────────────────────────────────────────────┐
│  Layer 4: DEFAULTS                                           │
│  defaults.App, defaults.Catalog, defaults.Sources,           │
│  defaults.Dependencies, defaults.HealthFile                  │
│  (pkg/defaults)                                              │
├──────────────────────────────────────────────────────────────┤
│  Layer 3: COMPOSITION                                        │
│  App, Query, Resolution: the user-facing entry point         │
│  (pkg/app)                                                   │
├──────────────────────────────────────────────────────────────┤
│  Layer 2: SERVICES                                           │
│  search.Finder, fetch.Fetcher, resolve.Resolver              │
│  (pkg/services/search, fetch, resolve)                       │
├──────────────────────────────────────────────────────────────┤
│  Layer 1: ADAPTERS                                           │
│  network.Manager: servers, buckets, directories              │
│  provenance: staged writes, sidecars, trust checks           │
│  (pkg/adapters/network, provenance)                          │
├──────────────────────────────────────────────────────────────┤
│  Layer 0: MODEL                                              │
│  specifications: YAML decoded into structs                   │
│  template: compiled "{FIELD}" path templates                 │
│  catalog: Catalog, Product, Offering, Server, Layouts        │
│  query: Planner, Query, SearchTarget, Classifier             │
│  (pkg/model/specifications, template, catalog, query)        │
│  Data: the embedded YAML specs (pkg/defaults/specs)          │
└──────────────────────────────────────────────────────────────┘
```

| Layer | Responsible for | Must not know about |
|---|---|---|
| 0: Model | Decoding YAML into structs. Products, fields, centers, servers, offerings and layouts as compiled values. Planning a query into search targets. Classifying filenames | Servers, connections, downloads |
| 1: Adapters | One outside system each: servers and buckets (`network`), files entering local storage (`provenance`) | Products, queries, dependencies |
| 2: Services | Finding search targets, downloading a result, resolving a dependency | How the pieces are wired together; the built-in specifications |
| 3: Composition | Building one configured graph from `app.Options`; the fluent builders | The built-in specifications |
| 4: Defaults | The built-in specifications as a catalog, an `App` over them, where server health is kept by default | Anything specific to one caller |

### Dependency Rule

A package's parent folder is its layer. A package may import packages in layers **below** it and packages in its **own folder**. It never imports upward.

```text
Layer 4 → Layer 3 → Layer 2 → Layer 1 → Layer 0
```

The rule is a convention: nothing in the repository enforces it. It can be checked with:

```bash
go list -f '{{.ImportPath}} {{join .Imports " "}}' ./pkg/...
```

The imports between the module's own packages, as that command reports them:

| Package | Imports from this module |
|---|---|
| `pkg/model/specifications` | none |
| `pkg/model/template` | none |
| `pkg/model/catalog` | `model/specifications`, `model/template` |
| `pkg/model/query` | `model/catalog`, `model/template` |
| `pkg/adapters/network` | `model/catalog` |
| `pkg/adapters/provenance` | none |
| `pkg/services/search` | `adapters/network`, `adapters/provenance`, `model/catalog`, `model/query` |
| `pkg/services/fetch` | `adapters/network`, `adapters/provenance`, `model/catalog`, `model/template`, `services/search` |
| `pkg/services/resolve` | `model/catalog`, `model/query`, `model/specifications`, `services/fetch`, `services/search` |
| `pkg/app` | `adapters/network`, `model/catalog`, `model/query`, `model/specifications`, `services/fetch`, `services/resolve`, `services/search` |
| `pkg/defaults` | `app`, `defaults/specs`, `model/catalog`, `model/specifications` |
| `pkg/defaults/specs` | none (only the standard library's `embed`) |

A layer may import any layer below it, not only the next one (`pkg/app` imports `pkg/model` directly). Packages in one folder may also import each other (`fetch` uses `search.Result`; `resolve` uses both).

The decisions behind this layout are recorded in `docs/adr/`, starting with `docs/adr/0001-layers-by-folder.md`.

---

## Layer 0: Model (Specifications, Templates, Catalog, Planning)

**Responsibility:** Define the domain vocabulary, turn the YAML specifications into a compiled catalog, and plan where a product would be found. No server is contacted and no product file is read or written.

The model is split into four packages. `specifications` and `template` are the base; `catalog` builds on both; `query` builds on `catalog`.

### `pkg/model/specifications`: YAML decoded into structs

Decoding and nothing else: no resolution, no template compilation, no cross-referencing. Each struct mirrors its YAML file, and each named entry records the file and line it came from (`Pos`), so a mistake in a spec is reported with its position.

| Abstraction | Source file | Description |
|---|---|---|
| `ParameterSpec`, `Parameter` | `parameter.go` | The fields filenames are made of: name, regex pattern, description |
| `QuerySpec`, `QueryName` | `query.go` | Readable names for parameters and their values (`prodquality` for `TTT`) |
| `FormatSpec`, `Format`, `FormatVersion`, `FormatVariant`, `FieldRef` | `format.go`, `parameter.go` | Filename shapes: a format has versions, a version has variants, a variant has an ordered parameter list and a filename template |
| `ProductSpec`, `ProductEntry`, `ProductBinding` | `product.go` | A named product and the format variants that can satisfy it, with constraints that pin or narrow fields |
| `CenterSpec`, `Server`, `CenterProduct`, `Pin`, `PathPattern` | `analysiscenter.go`, `server.go` | One center file: its servers and its product offerings, each with a directory template and the field values it serves |
| `CacheSpec`, `CacheCollection` | `cache.go` | A local storage layout: groups of products under one directory template |
| `Dependency`, `Requirement`, `Preference`, `Bundle` | `dependency.go` | A named list of required products, the order of preference between sources, and groups that must come from one family |
| `Pos` | `pos.go` | Where a named entry was declared: file and line |

Each kind has a loader that reads from an `fs.FS`, so the same code serves the embedded specs and a directory on disk: `LoadParameters`, `LoadQueryNames`, `LoadFormats`, `LoadProducts`, `LoadCenter`, `LoadCache`, `LoadDependencyFS`. `LoadDependency(path)` is the one loader that takes a path on disk.

### `pkg/model/template`: compiled path templates

| Abstraction | Description |
|---|---|
| `Template` | A `"{FIELD}"`-style template compiled once by `Compile(raw)`. `Render` substitutes values; `Regex` builds an anchored matcher with a named capture group per unbound field; `Prefix` gives the literal text every match starts with |
| `Binder` | The one-method interface a template reads field values through: `Lookup(field) (string, bool)` |
| `Values` | The simplest `Binder`: a `map[string]string` |
| `Extract(rx, s)` | Recovers field values from a name using a regex built by `Regex` |
| `CompressionSuffixes` | The suffixes a served file may carry on top of its template's name: `.gz`, `.Z`, `.bz2`, `.zip` |

### `pkg/model/catalog`: specs compiled into a catalog

**Transforms** the decoded specs into live, immutable values held in registries. This is where specs *become* usable products.

| Abstraction | Source file | Input → Output |
|---|---|---|
| `Sources` | `compile.go`, `sources.go` | Spec files (`AddTreeFS`, `AddCenterFS`, ...) → every decoded spec, in declaration order |
| `Compile(src)` | `compile.go` | `Sources` → `*Catalog`, or one error listing every fault with file and line |
| `Catalog` | `catalog.go` | The compiled spec set: `Products`, `Product`, `Centers`, `Center`, `Offerings`, `Parameters`, `Formats`, `Layouts` |
| `Parameter`, `ParameterRegistry`, `ComputeFn` | `parameter.go`, `compute.go` | A field with its pattern and, for date-derived fields, its compute function. `Resolve` turns a readable name into a field and codes; `Bind` evaluates every computed field for a date |
| `Format` | `format.go` | One format variant: ordered parameters and a filename `template.Template` |
| `Product`, `Products` | `product.go` | One product bound to one format variant, with its constraints and filename override applied |
| `Center` | `center.go` | A center with its extension files merged in: its servers and offerings |
| `Server`, `Protocol` | `server.go` | One endpoint, resolved and validated. `Protocol` is one of `FTP`, `FTPS`, `HTTP`, `HTTPS`, `SFTP`, `S3`, `File` |
| `Offering` | `center.go` | One product variant served by one center from one server and directory |
| `Layout`, `Layouts`, `Home` | `layout.go` | Where each product is stored locally: `Home.Dir` gives the directory, `Home.Stored` the stored filename |
| `Registry[T]`, `View[T]` | `registry.go` | A generic symbol table that remembers where each name was first declared, and its read-only view |
| `Diagnostic`, `Diagnostics` | `diagnostic.go` | A compile fault tied to a position in a spec file |

#### Compile Chain

`Compile` runs the stages in dependency order. A stage runs only when every stage it compiles against reported no fault, so one call reports every fault it can find without reporting noise.

```text
ParameterSpec[] ─┐
QuerySpec[]     ─┴─► Parameters ──┬──► Formats ──┐
                                  │              ├──► Products ──┬──► Centers (Offerings)
FormatSpec[] ─────────────────────┘              │               │        ↑ CenterSpec[]
ProductSpec[] ───────────────────────────────────┘               └──► Layouts
                                                                          ↑ CacheSpec[]
```

Each stage is also exported on its own: `CompileParameters`, `CompileFormats`, `CompileProducts`, `CompileCenters`, `CompileLayouts`.

Dependencies are not part of the catalog. `AddTreeFS` does not read a `dependencies/` folder, and nothing compiles a dependency: it is used as written and bound to the catalog each time it is resolved (`docs/adr/0006-dependencies-bound-not-compiled.md`).

### `pkg/model/query`: planning

| Abstraction | Source file | Description |
|---|---|---|
| `Query` | `planner.go` | What to look for: `Product`, `Date`, `Versions`, `Variants`, `Where` (field codes), `Centers` |
| `Planner` | `planner.go` | `Plan(Query)` gives the targets on the centers' servers; `PlanLocal(Query, dir)` gives the targets for the same files in a local cache directory |
| `SearchTarget` | `planner.go` | One place a product may be: `Offering`, `Source`, `Server`, `Dir`, a `File` regex, the literal `Prefix`, the exact `Name` when every field is bound, and the bound `Values` |
| `Bindings` | `bindings.go` | The field values bound for one target: the date-derived ones shared by every target of a query, plus the target's own |
| `Classifier`, `Match` | `classify.go` | The reverse of planning: `Classify(filename, constraints)` gives the product variant and field values of a filename |
| `LocalSource` | `planner.go` | The `Source` of a target or result that is in a local cache directory: `"local"` |

`PlanLocal` describes the cache directory as a `catalog.Server` whose protocol is `File`. The same finder and the same ranking therefore answer both "is it already on disk?" and "which center has it?" (`docs/adr/0004-local-storage-is-a-server.md`).

### Interfaces

- `catalog.Compile(src Sources) (*Catalog, error)`
- `(*Sources).AddTreeFS(fsys fs.FS, label string) error`
- `(ParameterRegistry).Resolve(name string, values ...string) (field string, codes []string, err error)`
- `query.NewPlanner(cat *catalog.Catalog) *Planner`
- `(*Planner).Plan(q Query) ([]SearchTarget, error)`
- `(*Planner).PlanLocal(q Query, dir string) ([]SearchTarget, error)`
- `query.NewClassifier(cat *catalog.Catalog) (*Classifier, error)`

### Key Rule

A `Catalog` is **read-only after `Compile`** and safe to share between goroutines. Planning is pure computation over it: `PlanLocal` reads nothing, and its `dir` need not exist. The only I/O in the model is reading spec files; no package under `pkg/model` opens a network connection or imports `pkg/adapters`.

---

## Layer 1: Adapters (Servers and Local Storage)

**Responsibility:** Talk to one outside system each. Adapters know nothing about products, queries or dependencies: `network` is addressed with `catalog.Server` values and paths, `provenance` with file paths.

### `pkg/adapters/network`

One `Manager` is shared by everything in a program that talks to a server. It keeps one entry per machine (protocol and host), made the first time the machine is asked about and kept until `Close`.

| Abstraction | Source file | Responsibility |
|---|---|---|
| `Manager` | `manager.go` | `List`, `Stat`, `Fetch`, `Down`, `AnsweredSince`, `Stats`, `Close` |
| `Options` | `network.go` | Timeouts (`DialTimeout`, `MetaTimeout`, `StallTimeout`), attempts, backoff, `HealthFile`, and `Credentials` |
| `Credential`, `Credentials` | `credentials.go` | Logins for HTTPS hosts, keyed by host without port. `Netrc(path)`, `DefaultNetrc()` (`$NETRC`, else `~/.netrc`) and `Static(map)` build them |
| `Entry` | `network.go` | One item in a directory listing: `Name`, `Size`, `IsDir`, `ModTime` |
| `Rewinder` | `network.go` | A download destination that can be reset to empty, which is what allows a failed transfer to be retried |
| `ServerStats` | `manager.go` | A snapshot of one server's activity: dials, listings, retries, stalls, wait time, bytes |
| `backend` (unexported) | `server.go` | One per protocol: `ftpBackend`, `sftpBackend`, `httpBackend`, `blobBackend` (S3), `fileBackend` (a directory) |
| `limiter` (unexported) | `limiter.go` | The per-server concurrency limit (`Server.MaxConns`), with one permit held back from transfers so a listing never queues behind downloads |
| `connPool` (unexported) | `pool.go` | The connections FTP and SFTP hold; HTTP and S3 leave pooling to their client libraries |
| `health` (unexported) | `health.go` | Which servers failed to answer, within a run and, when `Options.HealthFile` is set, between runs |

Errors: `ErrNotFound`, `ErrDenied`, `ErrUnsupported`, `ErrServerDown`, `ErrClosed`, `ErrTimeout`, `ErrStalled`.

Everything about talking to a server lives here: connection limits, retries, sharing and keeping listings, and health. A server that repeatedly fails to answer is marked down and its operations fail at once with `ErrServerDown`; a timeout is not retried (`docs/adr/0010-server-health-and-retries.md`). "Not found" and a refusal (`ErrDenied`) are never retried and say nothing against the server's health.

Each `Manager` has its own HTTP client with a cookie jar. Every HTTPS request that carries no `Authorization` header is sent the credential `Options.Credentials` gives for the host it goes to, including a host it is redirected to; this is how NASA Earthdata sign-in works. Credentials in a server's hostname URL win, and plain HTTP requests are never sent one. A redirect to another host that answers with a web page is a sign-in form, and is reported as `ErrDenied` rather than read as a listing or saved. FTP, FTPS and SFTP log in only with the hostname URL's credentials, or anonymously; S3 uses its client's default chain.

### `pkg/adapters/provenance`

Keeps the files in local storage trustworthy. It is the only way a new file gets there.

| Abstraction | Responsibility |
|---|---|
| `Stage(dest)`, `Staged` | A file written beside its destination. Bytes are hashed as they are written, so `Commit(size, checksum, rec)` verifies it, renames it into place and writes its sidecar without reading it again; `Rewind` empties it and resets the hash for a retry; `Discard` removes it |
| `Check(path, checksum)`, `State` | Decides whether a file already there may be used: `Absent`, `Kept` or `Evicted` |
| `Expand(archive, plain, rec)` | Gunzips an archive into its plain file, staged, then removes the archive |
| `Record` | What a sidecar says about a file: `Product` and `URL` |
| `SidecarSuffix`, `IsSidecar` | The sidecar is `<file>_prov.json`; `IsSidecar` tells a provenance record from a product |
| `Recorded(path)` | The hash and size a sidecar records, without reading the file |

A sidecar is a small JSON file written beside each product that records where the file came from and its hash. A file with no sidecar is usable; a file that contradicts its sidecar, or the checksum its center declares, is removed.

### Interfaces

- `network.New(o Options) *Manager`
- `(*Manager).List(ctx, srv catalog.Server, dir, prefix string) ([]Entry, error)`
- `(*Manager).Fetch(ctx, srv catalog.Server, file string, w io.Writer) (int64, error)`
- `provenance.Stage(dest string) (*Staged, error)`
- `provenance.Check(path, checksum string) (State, error)`

### Key Rule

An adapter owns its outside system completely and exposes only plain values. The layers above decide *what* to ask for and in what order; they do not open connections, retry, or write product files themselves.

---

## Layer 2: Services (Search, Fetch, Resolve)

**Responsibility:** Combine the model with the adapters to do the three jobs of the module: find files, download them, and make a dependency complete.

### Packages & Key Abstractions

| Abstraction | Package | Responsibility |
|---|---|---|
| `Finder` | `pkg/services/search` | `Find(ctx, targets, prefs, greedy)`: list the planned directories, match filenames, rank the results |
| `Lister` | `pkg/services/search` | What a `Finder` needs from the network: `List`, `Stat`, `Down`, `AnsweredSince`. `network.Manager` satisfies it. `Stat` is used for a server declared `listing: false`, which is asked for the file by exact name |
| `Result` | `pkg/services/search` | One file found: its `Target`, `Product`, `Source`, `Server`, `Dir`, `Filename`, `Size`, `Values`, `Checksum` |
| `Report` | `pkg/services/search` | `Results`, `Failures` and `Listed`; `Absent()` tells "nothing there" from "could not tell" |
| `Preference`, `Rank` | `pkg/services/search` | Rank by a field without excluding. The order is: local files first, then each preference, then protocol, then source and filename |
| `Fetcher` | `pkg/services/fetch` | `One` and `All` download results into a local directory, laid out as the catalog's layouts declare |
| `Outcome`, `Status` | `pkg/services/fetch` | What one fetch did: `Cached`, `Downloaded`, `Evicted`, `Skipped` or `Failed` |
| `Resolver` | `pkg/services/resolve` | `Resolve` and `ResolveRange`: make a dependency complete for a date or for several |
| `Result`, `Item`, `Status` | `pkg/services/resolve` | One `Item` per requirement: `Local`, `Fetched`, `Remote`, `Missing`, `Unreachable` or `Failed` |
| `Choice`, `Family`, `Member`, `Bundle` | `pkg/services/resolve` | `Choose` groups a bundle's candidates into families and ranks them, without I/O |

Errors: `search.ErrAbandoned`, `search.ErrUnlistable`; `resolve.ErrNotLocal`, `resolve.ErrMissing`, `resolve.ErrUnreachable`.

### Data Flow

```text
User input (date, product, filters, preferences)
        │
        ▼
   query.Planner                               (Layer 0)
   ├── Look up the product's variants (Catalog)
   ├── Compute date fields (ParameterRegistry.Bind)
   ├── Narrow by the query's Where filters
   ├── Expand each offering's combinations of values
   ├── Local targets  (PlanLocal: the cache directory as a File server)
   └── Remote targets (Plan: one per offering and combination of values)
        │
        ▼
   []query.SearchTarget   (directory + filename pattern)
        │
        ▼
   search.Finder
   ├── Group targets for the same file into copy sets (SearchTarget.Key)
   ├── Walk each set one copy at a time; hedge a slow copy
   ├── List directories (Lister: network.Manager)
   ├── Match filename patterns, skipping sidecars
   └── Rank (local first, then preferences)
        │
        ▼
   search.Report   (Results, Failures)
        │
        ▼
   fetch.Fetcher
   ├── Where the file goes (catalog.Layouts.Home)
   ├── Is a usable copy already there? (provenance.Check)
   ├── Reserve staging space, download (network.Manager.Fetch)
   └── Verify, rename into place, write sidecar, expand .gz (provenance)
        │
        ▼
   []fetch.Outcome   (Status, Path)
```

A **copy set** is the group of targets that look for the same file on different servers. Each set stops at the first copy with a match, so a product served by several mirrors costs one listing when the first mirror has it. A copy that has not answered within the hedge delay (`search.DefaultHedgeDelay`, 2 seconds) has the next copy started alongside it.

`resolve.Resolver` composes the three. Requirements are resolved concurrently; each goes through these steps in order:

1. Local storage: a file already there satisfies it.
2. The preference cascade: the dependency's first preference is tried one value at a time, stopping at the first that finds anything, then the search without it.
3. The best match is downloaded.

Requirements grouped into a **bundle** are resolved together so that they come from one **family**: files that agree on the bundle's coherence fields (by default `AAA`, `TTT`, `PPP`). A bundle resolves whole or not at all.

### Local Cache

The local cache has no type of its own. It is a directory path passed as an argument: `Planner.PlanLocal(q, dir)` plans against it, `Fetcher.One(ctx, result, dir)` downloads into it, and `resolve.Options.Dir` names it for a resolution.

Resolution is idempotent, and that is the whole of its "is it already done?" logic. A dependency that is already complete is confirmed by listing local directories, and no server is asked. There are no lockfiles or manifests, and nothing coordinates two processes: both may download the same file, and because each download is staged and renamed into place, neither sees a partial file (`docs/adr/0005-idempotent-local-first-resolution.md`).

### Interfaces

- `search.New(net Lister, o Options) *Finder`
- `(*Finder).Find(ctx, targets []query.SearchTarget, prefs []Preference, greedy bool) (Report, error)`
- `fetch.New(net *network.Manager, layouts catalog.Layouts, stagingBytes int64) *Fetcher`
- `(*Fetcher).One(ctx, r search.Result, dir string) Outcome`
- `(*Fetcher).All(ctx, rs []search.Result, dir string) ([]Outcome, error)`
- `resolve.New(cat *catalog.Catalog, planner *query.Planner, finder *search.Finder, fetcher *fetch.Fetcher) *Resolver`
- `(*Resolver).Resolve(ctx, dep *specifications.Dependency, date time.Time, o Options) (Result, error)`
- `(*Resolver).ResolveRange(ctx, dep *specifications.Dependency, dates []time.Time, o Options) ([]Result, error)`

`search.Lister` is the only interface between a service and an adapter. An interface is added only when a second implementation exists: `network.Manager` is one `Lister`, and the scripted fake in `pkg/services/search/search_test.go` is the other. `fetch` takes the concrete `*network.Manager` and calls `provenance` directly (`docs/adr/0012-interfaces-need-two-adapters.md`).

### Key Rule

Services coordinate between the model and the adapters. They **do not define** the domain vocabulary, they consume it, and they hold no record of past work: every answer is derived again from the catalog, the servers and what is on disk.

---

## Layer 3: Composition (Entry Point)

**Responsibility:** Wire the layers below into one configured graph and put a fluent interface in front of it. `App` adds wiring and no logic of its own.

### Key Abstractions

| Abstraction | Source file | Responsibility |
|---|---|---|
| `App` | `pkg/app/app.go` | Built by `New(cat, Options)`. Owns the `network.Manager`; exposes `Catalog`, `Network`, `Planner`, `Finder`, `Fetcher`, `Resolver`, `BaseDir` |
| `Options` | `pkg/app/app.go` | `BaseDir`, `StagingBytes`, `Network`, `HedgeDelay`. The zero value uses every default |
| `Query` | `pkg/app/query.go` | Fluent builder: `ForProduct`, `On`, `OnRange`, `Step`, `Where`, `FromHostSources`, `Versions`, `Variants`, `Prefer`, `Limit`; then `Targets`, `Search` or `Download` |
| `Scope` | `pkg/app/query.go` | Where a query looks: `Everywhere` (the default), `LocalOnly`, `RemoteOnly` |
| `Resolution` | `pkg/app/dependencies.go` | Fluent builder for a dependency: `On`, `OnRange`, `Step`; then `Resolve` or `ResolveRange` |

`Query` and `Resolution` are values: every method returns a new one and leaves the receiver unchanged, so a partly built query can be kept and reused.

`Where` and `Prefer` accept a parameter by its code or by a readable name, in any case; both pass through `catalog.ParameterRegistry.Resolve`, so `Where("prodquality", "FINAL")` and `Where("TTT", "FIN")` mean the same thing. `query.Query.Where`, below `pkg/app`, holds codes only (`docs/adr/0003-readable-names-in-one-place.md`).

### Interfaces

```go
ctx := context.Background()
date := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

// Construct from the built-in specifications
a, err := defaults.App(app.Options{BaseDir: "/data/gnss"})
if err != nil {
	return err
}
defer a.Close()

// Fluent query builder
q := a.Query().
	ForProduct("ORBIT").
	On(date).
	Where("prodquality", "FINAL").
	FromHostSources("CDDIS").
	Prefer("analysiscenter", "COD", "GFZ")

targets, err := q.Targets()                  // plan only: no server is contacted
report, err := q.Search(ctx)                 // what exists
outcomes, _, err := q.Limit(1).Download(ctx) // fetch the best match

// Date-range query
week, err := a.Query().
	ForProduct("ORBIT").
	OnRange(date, date.AddDate(0, 0, 6)).
	Where("TTT", "FIN").
	Search(ctx, app.RemoteOnly)

// Full dependency resolution
res, err := a.Dependency("gipsyx-final").On(date).Resolve(ctx, resolve.Options{})
if err != nil {
	return err // a required product is missing; res says which
}
fmt.Println(res.Paths())
```

For advanced use, compile a catalog of your own and construct the `App` from it:

```go
// The built-in specifications plus a tree of your own
src, err := defaults.Sources()
if err != nil {
	return err
}
if err := src.AddTreeFS(os.DirFS("my-specs"), "my-specs"); err != nil {
	return err
}
cat, err := catalog.Compile(src)
if err != nil {
	return err // lists every fault, with file and line
}

a, err := app.New(cat, app.Options{
	BaseDir: "/data/gnss",
	Network: network.Options{HealthFile: defaults.HealthFile()},
})
if err != nil {
	return err
}
defer a.Close()

dep, err := specifications.LoadDependency("my-products.yaml")
if err != nil {
	return err
}
err = a.AddDependency(dep)
```

`pkg/app` is the front door, not the only door. Every package beneath it is usable alone, wired the same way `app.New` wires it:

```go
net := network.New(network.Options{})
defer net.Close()

planner := query.NewPlanner(cat)
finder := search.New(net, search.Options{})
fetcher := fetch.New(net, cat.Layouts(), 0)
resolver := resolve.New(cat, planner, finder, fetcher)
```

### Key Rule

Standard user code should go through `App`, `Query` and `Resolution`. `Search` waits for every server, so its report is everything the query can find. A resolution wants one answer for each requirement and stops waiting on servers that have never answered once a file is found; the members of a bundle are the exception, and are searched for everywhere so that whole families can be compared (`docs/adr/0009-mirrors-as-copy-sets.md`).

---

## Layer 4: Defaults (Built-in Specifications)

**Responsibility:** Provide the built-in specifications as a catalog and an `App` over them, with nothing to configure. It is the only package that knows the built-in specifications exist; the packages below take what they need as arguments.

### Key Abstractions

| Abstraction | Responsibility |
|---|---|
| `defaults.App(o)` | An `App` over the built-in catalog, with the built-in dependencies already added |
| `defaults.Catalog()` | The catalog compiled from the embedded specs. Compiled once and shared |
| `defaults.Sources()` | The embedded specs decoded but not compiled, for adding specs of your own before `catalog.Compile` |
| `defaults.LoadCatalog(dir)` | A catalog compiled from a directory laid out like the embedded tree, replacing the built-in specs whole |
| `defaults.Dependencies()` | The built-in dependencies: `gipsyx-final`, `gipsyx-rapid`, `pride-pppar`, `pride-pppar-final`, `pride-pppar-realtime` |
| `defaults.HealthFile()` | Where the server health record is kept by default: `hosts.json` under `gnssommelier` in the user cache directory. An `App` uses it only when it is passed as `app.Options.Network.HealthFile` |
| `defaults.SpecsEnv` | The environment variable `GNSSOMMELIER_SPECS`. When set, `defaults.App` uses the specs in that directory in place of the built-in ones, and adds no dependencies |
| `specs.FS` (`pkg/defaults/specs`) | The embedded YAML tree: `meta/`, `query/`, `formats/`, `products/`, `centers/`, `cache/`, `dependencies/`. Data only |

There is no user configuration file. Configuration is `app.Options`, the specs, and the one environment variable above.

### Key Rule

A program that brings its own catalog does not need this package: it calls `app.New` with that catalog. Tuning values stay with the package that uses them (`catalog.DefaultMaxConns`, `search.DefaultHedgeDelay`, `fetch.DefaultStagingBytes`, the timeouts in `network.Options`), since the packages below cannot import this one.

---

## Abstraction Inventory by Layer

```text
Layer 0 (Model)

specifications               catalog                      query
──────────────               ───────                      ─────
ParameterSpec, Parameter     Sources                      Query
QuerySpec, QueryName         Compile()                    Planner
FormatSpec, Format           Catalog                      SearchTarget
FormatVersion                Parameter                    Bindings
FormatVariant, FieldRef      ParameterRegistry            Classifier
ProductSpec, ProductEntry    ComputeFn                    Match
ProductBinding               Format                       LocalSource
CenterSpec, CenterProduct    Product, Products
Server, Pin, PathPattern     Center                       template
CacheSpec, CacheCollection   Server, Protocol             ────────
Dependency, Requirement      Offering                     Template
Preference, Bundle           Layout, Layouts, Home        Binder
Pos, Str, StrList            Registry[T], View[T]         Values
DefaultCoherence             Diagnostic, Diagnostics      Extract()
                             DefaultMaxConns              CompressionSuffixes

Layer 1 (Adapters)

network                      provenance
───────                      ──────────
Manager                      Stage(), Staged
Options                      Check(), State
Entry                        Expand()
Rewinder                     Record
ServerStats                  SidecarSuffix, IsSidecar()
backend, limiter (unexported)

Layer 2 (Services)

search                       fetch                        resolve
──────                       ─────                        ───────
Finder                       Fetcher                      Resolver
Lister                       Outcome                      Options
Options                      Status                       Result, Item, Status
Result                       DefaultStagingBytes          Bundle
Report, Failure                                           Choose(), Choice
Preference, Rank()                                        Family, Member
DefaultHedgeDelay

Layer 3 (Composition)        Layer 4 (Defaults)
─────────────────────        ──────────────────
app.App                      defaults.App()
app.Options                  defaults.Catalog()
app.Query                    defaults.Sources()
app.Scope                    defaults.LoadCatalog()
app.Resolution               defaults.Dependencies()
                             defaults.HealthFile()
                             defaults.SpecsEnv
                             specs.FS
```

Each of these is described in [type-reference.md](type-reference.md), and the imports between the packages are drawn in [package-graph.md](package-graph.md).

---

## Summary

| Layer | Purpose | Depends On | Boundary |
|---|---|---|---|
| 0: Model | Decode specs, compile the catalog, plan queries, classify filenames | Nothing | Filesystem (spec reads) |
| 1: Adapters | Talk to servers; put verified files into local storage | Layer 0 (`catalog.Server`) | Network, Filesystem |
| 2: Services | Search, fetch, resolve dependencies | Layers 0, 1 | None of its own: all I/O goes through Layer 1 |
| 3: Composition | Wiring, fluent `Query` and `Resolution` | Layers 0, 1, 2 | User input |
| 4: Defaults | Built-in catalog, dependencies and an `App` over them | Layers 0, 3 | Filesystem (embedded specs, `GNSSOMMELIER_SPECS`) |
