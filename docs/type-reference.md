# Type Reference — GNSSomellier-Go

Every exported type, interface, constant set and sentinel error in the module
`github.com/EarthScope/GNSSomellier-Go`, grouped by architectural layer.

A package's parent folder is its layer. Imports go to the same layer or a lower
one, never up. The import graph itself is in
[package-graph.md](package-graph.md); the reasons for the layering are in
[architecture.md](architecture.md).

| Layer | Folder | Packages |
|---|---|---|
| 0 — Model | `pkg/model/` | `specifications`, `template`, `catalog`, `query` |
| 0 — Data | `pkg/defaults/specs` | `specs` (embedded YAML only) |
| 1 — Adapters | `pkg/adapters/` | `network`, `provenance` |
| 2 — Services | `pkg/services/` | `search`, `fetch`, `resolve` |
| 3 — Composition | `pkg/app` | `app` |
| 4 — Defaults | `pkg/defaults` | `defaults` |

File paths in the tables are relative to the repository root. The same listing
can be printed from the code with `go doc -all ./pkg/...`.

Some words used throughout:

- A **field** (or **parameter**) is one named piece of a product filename, such
  as `AAA` (analysis center) or `TTT` (solution type).
- A **center** is a data center or analysis center that serves files; a
  **server** is one endpoint a center declares.
- An **offering** is one product variant served by one center from one server
  and directory.
- A **dependency** is a named list of the products some processing task needs
  together, written as a YAML file.

---

## Layer 0 — Model

Pure data and computation. Nothing in this layer lists a server, opens a
socket or checks that a file exists. The only file access is reading spec
files: the loaders in `specifications` read YAML through an `fs.FS`
(`LoadDependency` reads one file by path), and `catalog.Sources` calls them.

### `specifications` — decoded YAML

Plain structs that mirror the YAML files one-for-one. No resolution, no
template compilation, no cross-referencing. Unknown keys are rejected, and
named entries carry a `Pos` so later errors can cite a file and line.

#### Parameters and readable names

| Type | File | Kind | Key Fields |
|---|---|---|---|
| `Parameter` | `pkg/model/specifications/parameter.go` | struct | `Name`, `Pattern`, `Description`, `Derivation` (`"enum"` or `"computed"`), `Pos` |
| `ParameterSpec` | `pkg/model/specifications/parameter.go` | struct | `Parameters []Parameter`, `Source` — a whole parameter spec file |
| `FieldRef` | `pkg/model/specifications/parameter.go` | struct | `Name`, `Pattern`, `Description`, `Pos` — a format variant's reference to a declared parameter |
| `QueryName` | `pkg/model/specifications/query.go` | struct | `Name`, `Field`, `Desc`, `Values map[string]Str`, `Pos` — one readable name bound to one parameter |
| `QuerySpec` | `pkg/model/specifications/query.go` | struct | `Names []QueryName`, `Source` — a whole query-names file |

#### Formats

| Type | File | Kind | Key Fields |
|---|---|---|---|
| `FormatVariant` | `pkg/model/specifications/format.go` | struct | `Format`, `Version`, `Variant`, `Parameters []FieldRef`, `Filename`, `Pos` |
| `FormatVersion` | `pkg/model/specifications/format.go` | struct | `Name`, `Variants map[string]FormatVariant` |
| `Format` | `pkg/model/specifications/format.go` | struct | `Name`, `Versions map[string]FormatVersion` |
| `FormatSpec` | `pkg/model/specifications/format.go` | struct | `Formats map[string]Format`, `Source` — a whole format spec file |

#### Products

| Type | File | Kind | Key Fields |
|---|---|---|---|
| `ProductBinding` | `pkg/model/specifications/product.go` | struct | `Format`, `Version`, `Variant`, `Constraints map[string]Str`, `Templates`, `Pos` |
| `ProductEntry` | `pkg/model/specifications/product.go` | struct | `Desc`, `Bindings []ProductBinding` |
| `ProductSpec` | `pkg/model/specifications/product.go` | struct | `Name`, `Products map[string]ProductEntry`, `Source` |

#### Centers

| Type | File | Kind | Key Fields |
|---|---|---|---|
| `Server` | `pkg/model/specifications/server.go` | struct | `ID`, `Name`, `Hostname`, `Protocol`, `Auth`, `MaxConns`, `Listing *bool` (YAML `listing`), `Desc`, `Pos` |
| `Pin` | `pkg/model/specifications/analysiscenter.go` | struct | `Name`, `Value`, `Pattern` — a value (or pattern) an offering has for a field |
| `PathPattern` | `pkg/model/specifications/analysiscenter.go` | struct | `Pattern` — the `{pattern: ...}` wrapper for directories |
| `CenterProduct` | `pkg/model/specifications/analysiscenter.go` | struct | `ID`, `ProductID`, `ServerID`, `Available`, `Versions`, `Pins []Pin`, `Directory`, `Checksum`, `Pos`; method `IsAvailable()` |
| `CenterSpec` | `pkg/model/specifications/analysiscenter.go` | struct | `ID`, `Extends`, `Name`, `Desc`, `Website`, `Servers []Server`, `Products []CenterProduct`, `Source`, `Pos` |

#### Local cache layouts

| Type | File | Kind | Key Fields |
|---|---|---|---|
| `CacheCollection` | `pkg/model/specifications/cache.go` | struct | `Directory`, `Temporal`, `Desc`, `Items`, `KeepCompressed`, `Pos` |
| `CacheSpec` | `pkg/model/specifications/cache.go` | struct | `Name`, `Desc`, `Collections map[string]CacheCollection`, `Source` |

#### Dependencies

| Type | File | Kind | Key Fields |
|---|---|---|---|
| `Preference` | `pkg/model/specifications/dependency.go` | struct | `Parameter`, `Sorting`, `Desc` — one slot in a ranking cascade |
| `Requirement` | `pkg/model/specifications/dependency.go` | struct | `Product` (YAML key `spec`), `Required`, `Desc`, `Constraints map[string]StrList`; method `IsRequired()` |
| `Bundle` | `pkg/model/specifications/dependency.go` | struct | `Name`, `Members`, `Coherence` — requirements that must come from one family |
| `Dependency` | `pkg/model/specifications/dependency.go` | struct | `Name`, `Desc`, `Package`, `Task`, `Preferences`, `Bundles`, `Requirements` (YAML key `dependencies`), `Source`, `Pos`, `Raw` |

A `Dependency` is used as decoded. There is no compiled form of it and no
lockfile type: the `resolve` package binds it to the catalog each time it is
resolved.

#### Helpers

| Type | File | Kind | Description |
|---|---|---|---|
| `Pos` | `pkg/model/specifications/pos.go` | struct | `File`, `Line`; `String()` renders `file:line` |
| `Str` | `pkg/model/specifications/specifications.go` | `string` | Accepts a quoted or bare YAML scalar and always yields a string |
| `StrList` | `pkg/model/specifications/specifications.go` | `[]string` | Accepts a YAML scalar, a sequence or null and always yields a slice |

#### Loaders and package-level values

| Name | File | Signature |
|---|---|---|
| `LoadParameters` | `pkg/model/specifications/parameter.go` | `(fsys fs.FS, src string) (*ParameterSpec, error)` |
| `LoadQueryNames` | `pkg/model/specifications/query.go` | `(fsys fs.FS, src string) (*QuerySpec, error)` |
| `LoadFormats` | `pkg/model/specifications/format.go` | `(fsys fs.FS, name string) (*FormatSpec, error)` |
| `LoadProducts` | `pkg/model/specifications/product.go` | `(fsys fs.FS, name string) (*ProductSpec, error)` |
| `LoadCenter` | `pkg/model/specifications/analysiscenter.go` | `(fsys fs.FS, name string) (*CenterSpec, error)` |
| `LoadCache` | `pkg/model/specifications/cache.go` | `(fsys fs.FS, name string) (*CacheSpec, error)` |
| `LoadDependency` | `pkg/model/specifications/dependency.go` | `(path string) (*Dependency, error)` |
| `LoadDependencyFS` | `pkg/model/specifications/dependency.go` | `(fsys fs.FS, name string) (*Dependency, error)` |
| `IsPattern` | `pkg/model/specifications/parameter.go` | `(v string) bool` — is a constraint value a regex and not a literal |
| `DefaultCoherence` | `pkg/model/specifications/dependency.go` | `var []string{"AAA", "TTT", "PPP"}` — the family of a bundle that names no fields |

### `template` — path templates

Compiles `{FIELD}`-style path templates once, then renders or matches them
many times.

| Type | File | Kind | Key Methods |
|---|---|---|---|
| `Template` | `pkg/model/template/template.go` | struct (immutable) | `Render(b)`, `Regex(b, pattern)`, `Prefix(b)`, `Fields()`, `Raw()`, `IsZero()` |
| `Binder` | `pkg/model/template/template.go` | interface | `Lookup(field string) (string, bool)` — resolves field names to values |
| `Values` | `pkg/model/template/template.go` | `map[string]string` | `Lookup` — the simplest `Binder` |

| Name | File | Signature |
|---|---|---|
| `Compile` | `pkg/model/template/template.go` | `(raw string) Template` |
| `Extract` | `pkg/model/template/template.go` | `(rx *regexp.Regexp, s string) map[string]string` |
| `CompressionSuffixes` | `pkg/model/template/template.go` | `var []string{".gz", ".Z", ".bz2", ".zip"}` |

### `catalog` — compiled specifications

Turns the decoded specs into live, immutable objects held in registries:
parameters first, then formats, products, centers and layouts, each compiled
against the registries before it.

#### The catalog and its inputs

| Type | File | Kind | Key Fields / Methods |
|---|---|---|---|
| `Sources` | `pkg/model/catalog/compile.go` | struct | `Parameters`, `Names`, `Formats`, `Products`, `Centers`, `Layouts`, `Files`; methods `AddTreeFS`, `AddParametersFS`, `AddNamesFS`, `AddFormatsFS`, `AddProductsFS`, `AddCenterFS`, `AddLayoutFS` |
| `Catalog` | `pkg/model/catalog/catalog.go` | struct (read-only) | `Products()`, `Product(id)`, `Centers()`, `LinkedCenters()`, `Center(id)`, `Offerings(center, product)`, `Parameters()`, `Formats()`, `Layouts()`, `CompileLayouts(specs)` |
| `Diagnostic` | `pkg/model/catalog/diagnostic.go` | struct | `Pos`, `Msg`; `String()` renders `<pos>: <msg>` |
| `Diagnostics` | `pkg/model/catalog/diagnostic.go` | `[]Diagnostic` | `Err()` — one error listing every entry, sorted by file and line |

#### Compiled entries

| Type | File | Kind | Key Fields / Methods |
|---|---|---|---|
| `Parameter` | `pkg/model/catalog/parameter.go` | struct (immutable) | `Name()`, `Pattern()`, `Description()`, `Match(v)`, `Computed()`, `Compute(t)` |
| `ComputeFn` | `pkg/model/catalog/compute.go` | `func(time.Time) string` | Derives a field value from a processing date |
| `Format` | `pkg/model/catalog/format.go` | struct (immutable) | `Name()`, `Version()`, `Variant()`, `Parameters()`, `Parameter(name)`, `Filename()`, `Pos()` |
| `Product` | `pkg/model/catalog/product.go` | struct, embeds `Format` | `ID()`, `Key()`, `Binding()`, `Description()`, `Filename()`, `Parameters()`, `Parameter(name)`, `Pattern(field)`, `Pins()` |
| `Offering` | `pkg/model/catalog/center.go` | struct, embeds `Product` | `ID()`, `Center()`, `Server()`, `Directory()`, `Checksum()`, `Pinned()`, `Values(field)`, `Combinations()`, `Pattern(field)`, `Parameters()`, `Parameter(name)`, `Pos()` |
| `Center` | `pkg/model/catalog/center.go` | struct (immutable) | `ID()`, `Name()`, `Description()`, `Website()`, `Servers()`, `Offerings()` |
| `Server` | `pkg/model/catalog/server.go` | struct (plain value) | `ID`, `Name`, `Desc`, `Protocol`, `Host`, `Base`, `Query`, `User`, `Password`, `Auth`, `MaxConns`, `Unlisted`, `Pos`; method `URL()` |
| `Protocol` | `pkg/model/catalog/server.go` | `uint8` enum | `ProtocolUnknown`, `FTP`, `FTPS`, `HTTP`, `HTTPS`, `SFTP`, `S3`, `File`; method `String()` |
| `Layout` | `pkg/model/catalog/layout.go` | struct (immutable) | `Name()`, `Collections()`, `Home(productID)`, `Spec()` |
| `Home` | `pkg/model/catalog/layout.go` | struct | `Layout`, `Collection`, `Directory`, `KeepCompressed`; methods `Dir(values)`, `Stored(filename)` — where one product is stored locally |

#### Registries

| Type | File | Kind | Key Methods |
|---|---|---|---|
| `Registry[T]` | `pkg/model/catalog/registry.go` | generic struct | `Add(name, v, at)`, `Get(name)`, `Len()`, `Names()` — a symbol table that remembers where each name was first declared |
| `View[T]` | `pkg/model/catalog/registry.go` | generic struct | `Get(name)`, `Len()`, `Names()` — a read-only view of a `Registry` |
| `ParameterRegistry` | `pkg/model/catalog/parameter.go` | struct, embeds `View[Parameter]` | `Resolve(name, values...)`, `Bind(t)` |
| `Products` | `pkg/model/catalog/product.go` | struct | `Get(id)`, `Len()`, `Names()` — each entry holds a product's variants in binding order |
| `Layouts` | `pkg/model/catalog/layout.go` | struct, embeds `View[Layout]` | `Home(productID)` |

`ParameterRegistry.Resolve` is the one place readable names meet the catalog.
It turns a name and values as a person gives them (`"prodquality"`, `"final"`)
into the field and its codes (`"TTT"`, `"FIN"`). The readable names are
declared in `pkg/defaults/specs/query/query_spec.yaml`.

#### Functions and constants

| Name | File | Signature |
|---|---|---|
| `Compile` | `pkg/model/catalog/compile.go` | `(src Sources) (*Catalog, error)` — runs every stage in dependency order |
| `CompileParameters` | `pkg/model/catalog/parameter.go` | `(specs []*specifications.ParameterSpec, names []*specifications.QuerySpec) (ParameterRegistry, Diagnostics)` |
| `CompileFormats` | `pkg/model/catalog/format.go` | `(specs []*specifications.FormatSpec, params ParameterRegistry) (*Registry[Format], Diagnostics)` |
| `CompileProducts` | `pkg/model/catalog/product.go` | `(specs []*specifications.ProductSpec, formats *Registry[Format], params ParameterRegistry) (Products, Diagnostics)` |
| `CompileCenters` | `pkg/model/catalog/center.go` | `(specs []*specifications.CenterSpec, products Products, params ParameterRegistry) (*Registry[Center], Diagnostics)` |
| `CompileLayouts` | `pkg/model/catalog/layout.go` | `(specs []*specifications.CacheSpec, products Products, params ParameterRegistry) (Layouts, Diagnostics)` |
| `NewRegistry` | `pkg/model/catalog/registry.go` | `[T any](kind string) *Registry[T]` |
| `ParseProtocol` | `pkg/model/catalog/server.go` | `(s string) (Protocol, bool)` |
| `Errorf` | `pkg/model/catalog/diagnostic.go` | `(at specifications.Pos, format string, args ...any) Diagnostic` |
| `DefaultMaxConns` | `pkg/model/catalog/server.go` | `const 4` — the connection limit of a server whose spec declares none |

### `query` — planning and classifying

Turns a question about a product into the places to look for it, and a
filename back into its product. Both are pure computation over a compiled
catalog.

| Type | File | Kind | Key Fields / Methods |
|---|---|---|---|
| `Query` | `pkg/model/query/planner.go` | struct | `Product`, `Date`, `Versions`, `Variants`, `Where map[string][]string` (field codes only), `Centers` |
| `SearchTarget` | `pkg/model/query/planner.go` | struct | `Offering`, `Source`, `Server`, `Dir`, `File *regexp.Regexp`, `Prefix`, `Name`, `Values Bindings`; method `Key()` |
| `Planner` | `pkg/model/query/planner.go` | struct | `Plan(q)`, `PlanLocal(q, dir)` |
| `Bindings` | `pkg/model/query/bindings.go` | struct | `Get(field)`, `Lookup(field)`, `Fields()`, `Map()`, `Own()` — the field values bound for one target |
| `Classifier` | `pkg/model/query/classify.go` | struct | `Classify(filename, constraints)` |
| `Match` | `pkg/model/query/classify.go` | struct | `Product catalog.Product`, `Values map[string]string` |

| Name | File | Signature |
|---|---|---|
| `NewPlanner` | `pkg/model/query/planner.go` | `(cat *catalog.Catalog) *Planner` |
| `NewClassifier` | `pkg/model/query/classify.go` | `(cat *catalog.Catalog) (*Classifier, error)` |
| `LocalSource` | `pkg/model/query/planner.go` | `const "local"` — the `Source` of a target or result in a local cache directory |

### `specs` — embedded data

| Name | File | Type | Description |
|---|---|---|---|
| `FS` | `pkg/defaults/specs/embed.go` | `embed.FS` | Holds `meta/`, `query/`, `formats/`, `products/`, `centers/`, `cache/` and `dependencies/` |

The package declares no types. It imports nothing beyond `embed`.

### Relationships

```text
specifications (decoded YAML)            catalog (compiled, immutable)
 ParameterSpec + QuerySpec ──CompileParameters──► ParameterRegistry
 FormatSpec                ──CompileFormats────► Registry[Format]
 ProductSpec               ──CompileProducts───► Products
 CenterSpec                ──CompileCenters────► Registry[Center]
 CacheSpec                 ──CompileLayouts────► Layouts

Sources ──Compile──► Catalog
                      ├── owns ParameterRegistry
                      ├── owns Registry[Format]
                      ├── owns Products
                      ├── owns Registry[Center]
                      └── owns Layouts

Format ──embedded-in──► Product ──embedded-in──► Offering
Center
 ├── has Server[]
 └── has Offering[]  (each names one Server)
Layouts ──Home(productID)──► Home

template.Binder (interface)
 ├── template.Values   implements Binder
 └── query.Bindings    implements Binder

Planner
 ├── reads Catalog
 ├── Plan(Query)           ──► SearchTarget[]  (on the centers' servers)
 └── PlanLocal(Query, dir) ──► SearchTarget[]  (in a local directory, as a File server)

Classifier
 ├── reads Catalog
 └── Classify(filename) ──► Match
```

---

## Layer 1 — Adapters

One outside system each: servers and buckets, and provenance files on local
disk. Neither package knows about queries or dependencies.

### `network` — servers and object stores

Reads files and directory listings over FTP, FTPS, SFTP, HTTP(S), S3, and from
directories declared as servers. One `Manager` is shared by a whole program.
Per server it keeps a connection limit, a health record and the listings
already fetched.

| Type | File | Kind | Key Fields / Methods |
|---|---|---|---|
| `Manager` | `pkg/adapters/network/manager.go` | struct | `List(ctx, srv, dir, prefix)`, `Stat(ctx, srv, file)`, `Fetch(ctx, srv, file, w)`, `Down(srv)`, `AnsweredSince(srv, t)`, `Stats()`, `Close()` |
| `Options` | `pkg/adapters/network/network.go` | struct | `DialTimeout`, `MetaTimeout`, `StallTimeout`, `MetaAttempts`, `TransferAttempts`, `BackoffBase`, `BackoffMax`, `HealthFile`, `Credentials` |
| `Entry` | `pkg/adapters/network/network.go` | struct | `Name`, `Size`, `IsDir`, `ModTime` — one item in a directory listing |
| `ServerStats` | `pkg/adapters/network/manager.go` | struct | `Addr`, `Dials`, `DialFailures`, `Expired`, `Aborts`, `Listings`, `Retries`, `Stalls`, `Wait`, `Bytes`, `Down` |
| `Rewinder` | `pkg/adapters/network/network.go` | interface | `io.Writer` plus `Rewind() error` — a transfer destination that can be reset, which is what lets `Fetch` retry |
| `Credential` | `pkg/adapters/network/credentials.go` | struct | `User`, `Password`, `Token` — a login for one host; `Token` is sent as a bearer token and wins |
| `Credentials` | `pkg/adapters/network/credentials.go` | `func(host string) (Credential, bool)` | The login for a host, named without its port. Consulted for HTTPS requests that carry none of their own, including redirects |

| Name | File | Signature |
|---|---|---|
| `New` | `pkg/adapters/network/manager.go` | `(o Options) *Manager` |
| `Static` | `pkg/adapters/network/credentials.go` | `(m map[string]Credential) Credentials` |
| `Netrc` | `pkg/adapters/network/credentials.go` | `(path string) (Credentials, error)` — `machine` entries, and a `default` entry for every other host |
| `DefaultNetrc` | `pkg/adapters/network/credentials.go` | `() (Credentials, error)` — `$NETRC`, else `~/.netrc`; no file gives nil and no error |

The per-protocol backends, the per-server limiter and the FTP/SFTP connection
pool are unexported.

### `provenance` — trusted local files

Decides whether a file already in the local cache may be used, and is the
only way a new file gets there: staged beside its destination, verified,
renamed into place, and recorded in a sidecar file named `<file>_prov.json`.

| Type | File | Kind | Key Fields / Methods |
|---|---|---|---|
| `Staged` | `pkg/adapters/provenance/provenance.go` | struct | `Write(p)`, `Rewind()`, `Commit(size, checksum, rec)`, `Discard()` — a file being written beside its destination. It hashes bytes as they are written, so `Commit` does not read the file again |
| `Record` | `pkg/adapters/provenance/provenance.go` | struct | `Product`, `URL` — what a sidecar says about where a file came from |
| `State` | `pkg/adapters/provenance/provenance.go` | `int` enum | `Absent`, `Kept`, `Evicted`; method `String()` |

| Name | File | Signature |
|---|---|---|
| `Stage` | `pkg/adapters/provenance/provenance.go` | `(dest string) (*Staged, error)` |
| `Check` | `pkg/adapters/provenance/provenance.go` | `(path, checksum string) (State, error)` |
| `Recorded` | `pkg/adapters/provenance/provenance.go` | `(path string) (hash string, size int64, ok bool)` — what the sidecar records, without reading the file; size is -1 when it records none |
| `Expand` | `pkg/adapters/provenance/provenance.go` | `(archive, plain string, rec Record) error` — gunzips, staged |
| `IsSidecar` | `pkg/adapters/provenance/provenance.go` | `(name string) bool` |
| `SidecarSuffix` | `pkg/adapters/provenance/provenance.go` | `const "_prov.json"` |

### Relationships

```text
Manager
 ├── addressed with catalog.Server values
 ├── keeps one entry per protocol and host (limit, health, kept listings)
 ├── List / Stat ──► Entry
 ├── Fetch ──► writes into an io.Writer (retried only when it is a Rewinder)
 └── Stats ──► ServerStats[]

network.Rewinder (interface)
 └── *provenance.Staged   implements Rewinder (Write + Rewind)

Stage(dest) ──► Staged ──Commit──► file at dest + sidecar (Record)
Check(path, checksum) ──► State (Absent | Kept | Evicted)
```

---

## Layer 2 — Services

Finding search targets, downloading a result, and resolving a dependency.

### `search` — looking

Lists the planned directories, matches filenames, and returns ranked results.
Targets that look for the same file on different servers form a copy set;
each set stops at the first copy with a match.

| Type | File | Kind | Key Fields / Methods |
|---|---|---|---|
| `Finder` | `pkg/services/search/search.go` | struct | `Find(ctx, targets, prefs, greedy)` |
| `Options` | `pkg/services/search/search.go` | struct | `HedgeDelay` |
| `Lister` | `pkg/services/search/search.go` | interface | `List(ctx, srv, dir, prefix)`, `Stat(ctx, srv, file)`, `Down(srv)`, `AnsweredSince(srv, t)` — what a `Finder` needs from the network; `Stat` is used only for an unlisted server |
| `Report` | `pkg/services/search/search.go` | struct | `Results []Result`, `Failures []Failure`, `Listed`; method `Absent()` |
| `Result` | `pkg/services/search/search.go` | struct | `Target`, `Product`, `Source`, `Server`, `Dir`, `Filename`, `Size`, `Values`, `Checksum`; methods `URI()`, `Path()`, `Local()`, `LocalPath()`, `AnalysisCenter()`, `Timeliness()` |
| `Failure` | `pkg/services/search/search.go` | struct, an `error` | `Source`, `Server`, `Dir`, `Err`; methods `Error()`, `Unwrap()` — a directory that could not be listed |
| `Preference` | `pkg/services/search/rank.go` | struct | `Field`, `Order`; method `Position(value)` — ranks by a field without excluding |

| Name | File | Signature |
|---|---|---|
| `New` | `pkg/services/search/search.go` | `(net Lister, o Options) *Finder` |
| `Rank` | `pkg/services/search/rank.go` | `(rs []Result, prefs []Preference)` — sorts in place |
| `DefaultHedgeDelay` | `pkg/services/search/search.go` | `const 2 * time.Second` |

### `fetch` — downloading

Downloads results into a local directory given with each call, laid out as
the catalog's layouts declare.

| Type | File | Kind | Key Fields / Methods |
|---|---|---|---|
| `Fetcher` | `pkg/services/fetch/fetch.go` | struct | `One(ctx, r, dir)`, `All(ctx, rs, dir)` |
| `Outcome` | `pkg/services/fetch/fetch.go` | struct | `Result`, `Status`, `Path`, `Bytes`, `Decompressed`, `Err`; method `OK()` |
| `Status` | `pkg/services/fetch/fetch.go` | `string` enum | `Cached`, `Downloaded`, `Evicted`, `Skipped`, `Failed` |

| Name | File | Signature |
|---|---|---|
| `New` | `pkg/services/fetch/fetch.go` | `(net *network.Manager, layouts catalog.Layouts, stagingBytes int64) *Fetcher` |
| `DefaultStagingBytes` | `pkg/services/fetch/fetch.go` | `const int64 = 2 << 30` — the total size of transfers staged at once |

### `resolve` — making a dependency complete

Finds every product a dependency names for a date and brings the missing ones
into the local cache directory. Each requirement is looked for locally first,
so resolving twice asks no server the second time.

| Type | File | Kind | Key Fields / Methods |
|---|---|---|---|
| `Resolver` | `pkg/services/resolve/resolve.go` | struct | `Resolve(ctx, dep, date, o)`, `ResolveRange(ctx, dep, dates, o)` |
| `Options` | `pkg/services/resolve/resolve.go` | struct | `Dir`, `LocalOnly`, `DryRun` |
| `Result` | `pkg/services/resolve/resolve.go` | struct | `Dependency`, `Date`, `Items []Item`, `Bundles []Bundle`; methods `Complete()`, `Err()`, `Path(product)`, `Paths()` |
| `Item` | `pkg/services/resolve/resolve.go` | struct | `Requirement`, `Status`, `Found *search.Result`, `Fetch *fetch.Outcome`, `Path`, `Hash`, `Size`, `Err`; methods `OK()`, `Source()`, `URI()`, `Values()`, `Bytes()`. `Hash` (`sha256:<hex>`) comes from the provenance sidecar, never from reading the file, and is empty when the sidecar's size disagrees with the file; `Size` is -1 when there is no `Path` |
| `Status` | `pkg/services/resolve/resolve.go` | `string` enum | `Local`, `Fetched`, `Remote`, `Missing`, `Unreachable`, `Failed` |
| `Bundle` | `pkg/services/resolve/resolve.go` | struct | `Name`, `Products`, `Family`, `Closest`, `Lacks` — what one of a dependency's bundles resolved to |
| `Family` | `pkg/services/resolve/family.go` | struct | `Fields`, `Values`; methods `IsZero()`, `Value(field)`, `Pin(q)`, `String()` — one assignment of values to a bundle's coherence fields, such as `COD/FIN/OPS` |
| `Member` | `pkg/services/resolve/family.go` | struct | `Product`, `Required`, `Candidates []search.Result` |
| `Choice` | `pkg/services/resolve/family.go` | struct | `Families()`, `Candidates(i, f)`, `Closest()` — a bundle's candidates grouped by family, ranked |

| Name | File | Signature |
|---|---|---|
| `New` | `pkg/services/resolve/resolve.go` | `(cat *catalog.Catalog, planner *query.Planner, finder *search.Finder, fetcher *fetch.Fetcher) *Resolver` |
| `Choose` | `pkg/services/resolve/family.go` | `(fields []string, prefs []search.Preference, members []Member) Choice` — does no I/O |

### Relationships

```text
search.Lister (interface)
 └── *network.Manager   implements Lister

Finder
 ├── uses Lister
 ├── reads query.SearchTarget[] → Find() → Report
 │     ├── Result[]   (ranked by Rank and Preference[])
 │     └── Failure[]  (directories that could not be listed)
 └── skips sidecar files (provenance.IsSidecar)

Fetcher
 ├── uses network.Manager
 ├── uses catalog.Layouts  (where a product is stored: Home)
 ├── uses provenance       (Check, Stage, Expand)
 └── reads search.Result → One() / All() → Outcome

Resolver
 ├── uses catalog.Catalog
 ├── uses query.Planner
 ├── uses search.Finder
 ├── uses fetch.Fetcher
 ├── reads specifications.Dependency + date + Options
 ├── calls Choose (Member[] → Choice → Family) for each bundle
 └── produces Result
       ├── Item[]    (one per requirement)
       └── Bundle[]  (one per bundle)
```

---

## Layer 3 — Composition

The high-level entry point consumed by application code. An `App` wires the
packages beneath it together and adds no logic of its own; each of them is
usable without it.

| Type | File | Kind | Key Fields / Methods |
|---|---|---|---|
| `App` | `pkg/app/app.go` | struct | `Query()`, `AddDependency(dep)`, `Dependencies()`, `Dependency(name)`, `Close()`; accessors `Catalog()`, `Network()`, `Planner()`, `Finder()`, `Fetcher()`, `Resolver()`, `BaseDir()` |
| `Options` | `pkg/app/app.go` | struct | `BaseDir`, `StagingBytes`, `Network network.Options`, `HedgeDelay` |
| `Query` | `pkg/app/query.go` | struct (fluent, a value) | Builders `ForProduct`, `On`, `OnRange`, `Step`, `Where`, `FromHostSources`, `Versions`, `Variants`, `Prefer`, `Limit`; runners `Targets`, `Search`, `Download` |
| `Scope` | `pkg/app/query.go` | `int` enum | `Everywhere`, `LocalOnly`, `RemoteOnly` — where a query looks |
| `Resolution` | `pkg/app/dependencies.go` | struct (fluent, a value) | Builders `On`, `OnRange`, `Step`; runners `Resolve`, `ResolveRange` |

| Name | File | Signature |
|---|---|---|
| `New` | `pkg/app/app.go` | `(cat *catalog.Catalog, o Options) (*App, error)` |

Search results are returned as `search.Report` values, downloads as
`fetch.Outcome` values, and resolutions as `resolve.Result` values (see
Layer 2).

### Relationships

```text
App
 ├── owns catalog.Catalog   (given to New)
 ├── owns network.Manager
 ├── owns query.Planner
 ├── owns search.Finder
 ├── owns fetch.Fetcher
 ├── owns resolve.Resolver
 ├── holds BaseDir (the local cache directory, a path)
 ├── holds specifications.Dependency by name (AddDependency)
 ├── creates Query       (fluent builder)
 └── creates Resolution  (fluent builder)

Query (fluent builder)
 ├── resolves names through catalog.ParameterRegistry.Resolve
 ├── Targets()  ──► query.SearchTarget[]
 ├── Search()   ──► search.Report
 └── Download() ──► fetch.Outcome[], search.Report

Resolution (fluent builder)
 ├── Resolve()      ──► resolve.Result
 └── ResolveRange() ──► resolve.Result[]
```

---

## Layer 4 — Defaults

The built-in specifications compiled into a catalog, and an `App` over them.
The package declares no types; a program that brings its own catalog does not
need it.

| Name | File | Signature | Description |
|---|---|---|---|
| `App` | `pkg/defaults/defaults.go` | `(o app.Options) (*app.App, error)` | An `App` over the built-in catalog with the built-in dependencies added; over the directory in `$GNSSOMMELIER_SPECS` instead, with no dependencies added, when that is set |
| `Catalog` | `pkg/defaults/defaults.go` | `() (*catalog.Catalog, error)` | The catalog compiled from the built-in specifications |
| `Sources` | `pkg/defaults/defaults.go` | `() (catalog.Sources, error)` | The built-in specifications, decoded but not compiled, for adding specs before compiling |
| `LoadCatalog` | `pkg/defaults/defaults.go` | `(dir string) (*catalog.Catalog, error)` | Compiles the specifications in `dir`, replacing the built-in ones whole |
| `Dependencies` | `pkg/defaults/defaults.go` | `() ([]*specifications.Dependency, error)` | The built-in dependencies, sorted by file name |
| `HealthFile` | `pkg/defaults/defaults.go` | `() string` | Default place to remember unreachable servers: `gnssommelier/hosts.json` in the user cache directory, or `""` when the platform has none |
| `SpecsEnv` | `pkg/defaults/defaults.go` | `const "GNSSOMMELIER_SPECS"` | Names the environment variable `App` reads |

---

## Package-Level Shared Values

| Name | File | Type | Description |
|---|---|---|---|
| `defaults.Catalog()` | `pkg/defaults/defaults.go` | `*catalog.Catalog` | Compiled once and shared; a `Catalog` is read-only |
| `specs.FS` | `pkg/defaults/specs/embed.go` | `embed.FS` | The embedded YAML specifications |

`defaults.App`, `defaults.Sources` and `defaults.Dependencies` return fresh
values on every call. There is no shared default `App`.

---

## Sentinel Errors

Test for these with `errors.Is`.

| Error | File | Meaning |
|---|---|---|
| `network.ErrNotFound` | `pkg/adapters/network/network.go` | The server says the path does not exist. Never retried |
| `network.ErrDenied` | `pkg/adapters/network/network.go` | The server refused the credentials it was given, or asked for some: HTTP 401 or 403, FTP 530 on login, an SSH login refused, an SFTP or S3 permission error, or a redirect to another host that answers with a web page (a sign-in form). Never retried, and not held against the server's health |
| `network.ErrUnsupported` | `pkg/adapters/network/network.go` | A protocol with no backend |
| `network.ErrServerDown` | `pkg/adapters/network/network.go` | The server is being skipped because it failed to answer |
| `network.ErrClosed` | `pkg/adapters/network/network.go` | Use of a `Manager` after `Close` |
| `network.ErrTimeout` | `pkg/adapters/network/network.go` | A connection or metadata operation exceeded its deadline. Not retried |
| `network.ErrStalled` | `pkg/adapters/network/network.go` | A transfer made no progress for `Options.StallTimeout` |
| `search.ErrAbandoned` | `pkg/services/search/search.go` | A copy was not waited for: a result had already been found |
| `search.ErrUnlistable` | `pkg/services/search/search.go` | A copy on a server declared `listing: false`, for a file whose name the query leaves open (`SearchTarget.Name` empty) |
| `resolve.ErrNotLocal` | `pkg/services/resolve/resolve.go` | A requirement is not in local storage, from a resolution told to look nowhere else |
| `resolve.ErrMissing` | `pkg/services/resolve/resolve.go` | Every server asked answered, and none had the file |
| `resolve.ErrUnreachable` | `pkg/services/resolve/resolve.go` | Not found, and some servers could not be asked |

---

## Full Dependency Graph (simplified)

```text
┌─────────────────────────────────────────────────────────────────┐
│  Defaults (Layer 4)                                             │
│  defaults.App ──► app.New(defaults.Catalog(), Options)          │
│  specs.FS ──► Sources ──► Catalog                               │
└──────┬──────────────────────────────────────────────────────────┘
       │ uses
┌──────▼──────────────────────────────────────────────────────────┐
│  Composition (Layer 3)                                          │
│  App ──► Query ──► search.Report, fetch.Outcome[]               │
│      └──► Resolution ──► resolve.Result                         │
└──────┬──────────────────────────────────────────────────────────┘
       │ uses
┌──────▼──────────────────────────────────────────────────────────┐
│  Services (Layer 2)                                             │
│  resolve.Resolver ──► search.Finder, fetch.Fetcher              │
│  search.Rank / search.Preference, resolve.Choose                │
└──────┬──────────────────────────────────────────────────────────┘
       │ uses
┌──────▼──────────────────────────────────────────────────────────┐
│  Adapters (Layer 1)                                             │
│  network.Manager ──► List / Stat / Fetch                        │
│  provenance.Check / Stage / Expand                              │
└──────┬──────────────────────────────────────────────────────────┘
       │ uses
┌──────▼──────────────────────────────────────────────────────────┐
│  Model (Layer 0)                                                │
│  query.Planner, query.SearchTarget, query.Classifier            │
│  catalog.Catalog, Product, Offering, Center, Server, Layouts    │
│  specifications.*Spec, Dependency                               │
│  template.Template, Binder                                      │
└─────────────────────────────────────────────────────────────────┘
```
