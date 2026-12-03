# Spec Registry and Ensure — Design

Date: 2026-11-04
Status: draft for review

## Summary

Callers build the specs a client uses. A `Registry` takes spec files, one
`Add*` method per kind: parameters, formats, products, centers, local
layouts and dependency sets. `Build` then checks every file against every
other and returns a read-only `*Catalog`. `NewClient` binds a catalog to
workspace roots. `Ensure` is one call that looks up a set for a date,
resolves it when it is missing, and returns where the files are.

With this in place, the GipsyX processing engine
(gnss-ppp-processing) ships its own spec bundle: the JPL_GNSS product,
format and center offerings, its file layout and its fetch sets. Its
product code becomes one `Ensure` call. GNSSomellier's built-in specs go
back to tracking gpm-specs upstream.

The shape follows the Python SDK, where `ProductRegistry` collects spec
files and `build()` derives the catalogs. It differs in four ways, listed
under Rationale.

## Motivation

The engine's interface with GNSSomellier leaks today:

1. **GipsyX specs live in GNSSomellier's built-in tree.** That is +97
   lines across five files, listed in `specs/UPSTREAM-PENDING.md`, plus
   `specs/dependencies/gipsyx-*.yaml`. Every consumer carries them, and they
   block tracking gpm-specs.
2. **The only way to supply other specs is `Config.SpecDir`, which
   replaces the whole tree.** A caller has to vendor all of meta, products
   and centers to add one product.
3. **The engine hard-codes the layout.** It builds
   `GIPSYX_GNSS_Products/<TTT>` itself, and a layout change in
   GNSSomellier would break it silently.
4. **The engine reimplements "make sure this date is there".** It runs
   Lookup, then Resolve, then polls on `ErrInProgress`, then runs Lookup
   again. Every consumer would repeat that.
5. **There is no split between retryable and permanent errors**
   (PRD R6). There is no read-only mode in the client. `Close` is never
   called, so host health is never saved.

## Design

### 1. Registry

```go
func NewRegistry() *Registry     // empty
func DefaultRegistry() *Registry // built-in specs added ($GNSSOMMELIER_SPECS when set, else embedded)

// One method per spec kind. Each has a path form and an fs.FS form.
func (r *Registry) AddParameters(path string) error
func (r *Registry) AddParametersFS(fsys fs.FS, name string) error
func (r *Registry) AddFormats(path string) error
func (r *Registry) AddFormatsFS(fsys fs.FS, name string) error
func (r *Registry) AddProducts(path string) error
func (r *Registry) AddProductsFS(fsys fs.FS, name string) error
func (r *Registry) AddCenter(path string) error
func (r *Registry) AddCenterFS(fsys fs.FS, name string) error
func (r *Registry) AddLayout(path string) error
func (r *Registry) AddLayoutFS(fsys fs.FS, name string) error
func (r *Registry) AddSet(path string) error
func (r *Registry) AddSetFS(fsys fs.FS, name string) error

// AddTreeFS adds a directory laid out like specs/: meta/*.yaml,
// products/format_spec.yaml, products/product_spec.yaml, centers/*.yaml,
// local/*.yaml, dependencies/*.yaml. Every part is optional, and files
// are added in sorted order.
func (r *Registry) AddTreeFS(fsys fs.FS) error

func (r *Registry) Build() (*Catalog, error)
```

**What `Add*` checks.** Each call decodes its file at once, so a parse
error names that file at that call. Decoding is strict: an unknown key is
an error, which extends the dependency loader's current rule to every
kind. An `Add*` call checks nothing that depends on another file.

**What `Build` checks.** It checks every file against the others and
reports every problem at once, with `errors.Join`. Each error carries its
source file and entry.

| Kind | Must be unique across all files | References that must resolve |
|---|---|---|
| Parameters | name | — |
| Formats | format / version / variant | filename template fields → parameters |
| Products | product ID | bindings → format variants |
| Centers | center ID; server ID and offering ID within a center (base plus extensions) | offering → product and server; pinned parameter names → parameters |
| Layouts | layout name; each product in at most one collection across all layouts | collection items → products; directory template fields → parameters |
| Sets | set name | dependency → product; constraint keys → parameters; constraint values match the parameter's pattern |

**Checks that span kinds.** For each set, every product it depends on
must (a) have a home in some layout, and (b) be offered by at least one
center. Otherwise the set could never resolve, and `Build` fails rather
than the first job.

**No overrides.** A second definition of anything listed in the table is
an error. A spec file can only add. This is stricter than Python, whose
merge overwrites with a warning, and stricter than Go today, where
parameters and format variants are kept in maps, so a later definition
silently replaces an earlier one.

**Center extensions.** A center file can add offerings to a center that
another file defines:

```yaml
# centers/jpl_gipsyx.yaml
extends: JPL
products:
  - id: jpl_gnss_final
    product_name: JPL_GNSS
    server_id: jpl_sideshow    # defined in the base JPL center file
    ...
```

The extension's offerings join center `JPL` and can name the base
center's servers. An extension may also declare servers of its own, and
the uniqueness rules above apply to them. One center file declares `id`;
any number of others declare `extends`. A file with both, or neither, is
an error. If the extended center doesn't exist, `Build` fails. Because the
offerings stay under one center and server, they keep its hostname,
connection limits and host-health record.

**The catalog.** `*Catalog` is read-only and safe for concurrent use.
After `Build`, the registry can take more files and build again; that
returns a new catalog and leaves the old one unchanged.

```go
func (c *Catalog) Set(name string) (*Set, error) // ErrUnknownSet
func (c *Catalog) Sets() []string
func (c *Catalog) Layouts() []string
```

The internal `catalog.Catalog` becomes one field of the public type. The
other fields hold the layouts and sets.

### 2. Set digest covers the layout

`Set.Digest` stays the manifest's validity key. It is currently the
sha256 of the set YAML. It becomes the sha256 of:

- the set YAML, plus
- for each product the set depends on, sorted: its ID, the directory
  template of the collection holding it, and that collection's
  `keep_compressed`.

The catalog computes it in `Build`. A manifest written under one layout
then reads as `ErrNotResolved` to a client with another layout, never as
wrong paths. A writer re-resolves into its own layout. `manifest.Schema`
goes up by one, so existing manifests are treated as unresolved once and
rewritten.

### 3. Client

```go
type Root struct {
    Alias   string   // defaults to "local"
    Base    string   // local path; downloads are staged here
    Layouts []string // layout names from the catalog; empty = all
}

type Options struct {
    Roots      []Root  // at most one in this version (see Out of scope)
    Store      string  // blob URL resolved products are published to; empty = Base is its own store
    ReadOnly   bool    // Ensure only looks up; Resolve returns ErrReadOnly
    Wait       time.Duration // how long Ensure waits on another caller's lease; zero = 10m
    HealthFile string
    HedgeDelay time.Duration
    StagingBytes int64
    Transport  TransportOptions
}

func NewClient(cat *Catalog, opts Options) (*Client, error)

// New stays as the from-defaults shortcut for the CLI and simple callers:
// DefaultRegistry().Build(), plus SpecDir handling, then NewClient.
func New(cfg Config) (*Client, error)
```

`NewClient` checks that:

- every named layout exists;
- no two layouts it binds claim the same product (`Build` already rules
  this out across the catalog; repeated here per root);
- roots don't overlap.

```go
type Products struct {
    Dir   string   // absolute; the one directory holding every file, else ""
    Files []string // absolute
    Items []Item   // Path absolute
}

func (c *Client) Ensure(ctx context.Context, set *Set, date time.Time) (*Products, error)
func (c *Client) Resolve(ctx context.Context, set *Set, date time.Time) error
func (c *Client) Lookup(set *Set, date time.Time, opts LookupOptions) (*Products, error)
func (c *Client) Close() error
```

`Lookup` changes its return type from `[]Item` to `*Products`. That's a
breaking change, made now while the only consumer is the engine.

**`Ensure`, step by step:**

1. Run `Lookup`. If it succeeds, return its result. No server is
   contacted.
2. If Lookup returned `ErrNotResolved` or `ErrIncomplete`: a `ReadOnly`
   client returns that error; otherwise call `Resolve`.
3. If `Resolve` returns `ErrInProgress`, another caller holds the lease.
   Back off: 2 s at first, doubling to a cap of 30 s, with jitter. Before
   each retry, run `Lookup` again and return as soon as the other
   caller's manifest is valid. Stop at `Wait` or when `ctx` ends, and
   return `ErrInProgress` or the context's cause.

   If the holder crashed, its lease expires and a later retry acquires it.
   Leases can't be waited on directly (`lease.Store.Acquire` returns
   `ErrHeld` immediately), which is why `Ensure` polls.
4. After a successful `Resolve`, run `Lookup` again and return its result.
   The manifest is the only source of the paths.

**`Products.Dir`** is the longest directory shared by every file, but only
when every file sits directly in it. For a set split across directories it
is `""`, and callers use `Files`. GipsyX sets always have one directory.

### 4. Errors

New sentinel: `ErrReadOnly`. It means `Resolve` was called on a
`ReadOnly` client, or on one without a `Base`.

```go
// Retryable reports whether a later call with the same arguments could
// succeed without anyone changing configuration.
func Retryable(err error) bool
```

| Error | `Retryable` |
|---|---|
| `ErrNotPublished`, `ErrUnreachable`, `ErrInProgress` | yes |
| `ErrNotResolved`, `ErrIncomplete` | yes; a read-only reader waits for the resolver |
| `ErrReadOnly`, `ErrUnknownSet`, catalog/config errors, storage and permission faults | no |
| `context.Canceled`, `context.DeadlineExceeded` | no; the caller ended it |

### 5. CLI

- `--spec-dir DIR` stays: it replaces the built-in specs, as now.
- A new repeatable `--specs DIR` adds a directory laid out like `specs/`
  through `AddTreeFS`, on top of the built-in specs or `--spec-dir`.
- `gnssommelier info` lists every source the catalog was built from.

### 6. Migration of the GipsyX specs

| From (GNSSomellier `specs/`) | To (engine `gnssommelier/` bundle) |
|---|---|
| `meta/meta_spec.yaml`: `GNSSEXT` | `meta/gipsyx.yaml` |
| `products/format_spec.yaml`: `JPL_GNSS_PRODUCTS` | `products/format_spec.yaml` |
| `products/product_spec.yaml`: `JPL_GNSS`, `JPL_GNSS_DONE` | `products/product_spec.yaml` |
| `centers/jpl_config.yaml`: 3 offerings | `centers/jpl_gipsyx.yaml` (`extends: JPL`) |
| `local/local_config.yaml`: `jpl_gnss` collection | `local/gipsyx.yaml` |
| `dependencies/gipsyx-final.yaml`, `gipsyx-rapid.yaml` | `dependencies/` |

The engine bundle lives at
`app/pkg/jobprocessing/task-engines/gipsyx-ppp-products/gnssommelier/`
and is embedded with `//go:embed`.

**What stays in GNSSomellier:**

- `keep_compressed` support in the layout schema. It is a feature, not
  GipsyX data. It stays in `UPSTREAM-PENDING.md` as a schema addition.
- A test-only copy of the GipsyX bundle under `internal/.../testdata/`, so
  the JPL GipsyX tests keep running (`internal/plan/jpl_gnss_test.go`,
  `internal/resolve/sets_test.go`, `internal/spec/dependencies_test.go`,
  the live S3 test).

`specs/dependencies/` goes away from the built-in tree. `New(Config)` with
no extra specs then has no sets, and `FetchSet("gipsyx-final")` returns
`ErrUnknownSet`. The package-level `FetchSet` and `Client.FetchSet` are
removed in favour of `Catalog.Set`. `examples/searchorbits` and
`example_test.go` move to the registry API.

**Engine after the change.** The `gipsyx` package exposes a constructor
for the catalog its specs need. The composition root builds the client:

```go
reg := gnssommelier.DefaultRegistry()
if err := reg.AddTreeFS(gipsyx.ProductSpecs()); err != nil { ... }
cat, err := reg.Build()
client, err := gnssommelier.NewClient(cat, gnssommelier.Options{
    Roots:    []gnssommelier.Root{{Base: os.Getenv("PRODUCT_CACHE_DIR")}},
    Store:    os.Getenv("PRODUCT_STORE"),
    ReadOnly: !productResolve, // PRODUCT_RESOLVE, default true
})
defer client.Close()
```

In the engine, `GetCachedProducts` becomes `set := cat.Set(name)`, then
`p, err := client.Ensure(ctx, set, date)`, returning `p.Dir`.
`GetProductDir` calls `Lookup` and returns `p.Dir`. `GetProducts` returns
`p.Files`. These are removed: `resolveProducts`, `lookupProducts`,
`productLayoutDir`, `resolveWait`/`resolvePoll`, the `ProductRoot` and
`ResolveProducts` fields.

`job_engine_core` uses `gnssommelier.Retryable` to choose between leaving
the message for redelivery and failing the job.

## Rationale: where this departs from Python

- **Layouts and sets are in the registry.** Python keeps them in a
  separate `WorkSpace` and passes them per call. Keeping them in the
  registry lets `Build` prove every set can be resolved.
- **Anything defined twice is an error.** Python overwrites with a
  warning.
- **The catalog is fixed once built.** Python's registry stays mutable
  after `build()`.
- **Center files can extend another center.** This lets a bundle add
  offerings on an existing server. Python has no equivalent.

## Testing

- **Registry, per kind:** a malformed file and an unknown key fail at
  `Add*`, naming the file.
- **`Build`:** one table-driven test per row of the validation table, for
  a duplicate and for a dangling reference. Also:
  - several faults in one build all reported, and each names its file;
  - a set whose product has no layout fails;
  - a set whose product no center offers fails.
- **Center extension:** offerings join the base center and can use its
  servers. A file with both `id` and `extends` fails, as does one that
  extends a missing center.
- **Default parity:** `DefaultRegistry().Build()` gives the same target
  counts as today's `bundle.Load` (320 / 259 / 135 in
  `docs/go-migration.md`), so the GipsyX removal doesn't affect anything
  else.
- **Digest:** changing a product's collection directory or
  `keep_compressed` changes `Set.Digest`. A manifest written under the
  old layout fails `Lookup` with `ErrNotResolved`.
- **`Ensure`** (fake store and synctest, like the greedy tests):
  - a hit makes no server calls;
  - a miss resolves;
  - `ReadOnly` with a miss returns `ErrNotResolved`;
  - a held lease, released after 40 s, returns once the holder's manifest
    lands;
  - a lease held past `Wait` returns `ErrInProgress`;
  - an expired lease is taken over.
- **`Retryable`:** every sentinel, wrapped and bare.
- **Engine:** the two TRCP jobs and the ALPP job from the local stack run
  again with the bundle-based client and give the same solutions.

## Out of scope

- **More than one root per client.** The internal workspace supports it,
  but `Resolve` uses one sink alias. `Options.Roots` is a slice so this can
  be added later; this version rejects `len(Roots) > 1`.
- **A public `Search`/`Find`.** No consumer needs it yet.
- **Writing spec bundles into the store** so that readers load them from
  there. The layout-aware digest catches mismatches without it.
- **Ultra (hourly-overwritten) GipsyX products.**
- **Publishing GNSSomellier** and dropping the engine's `replace`
  directive.

## Open questions

None outstanding. Settled in discussion:

- dependency sets go in the registry;
- layouts go in the registry;
- `Build` validates everything;
- `Ensure` backs off and re-checks Lookup;
- `ReadOnly` lives in the client;
- `Retryable` decides redelivery.
