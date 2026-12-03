# gnssommelier (Go)

Finds GNSS products on analysis-center servers and object stores, downloads
them into a local directory, and makes a set of products complete for a date.
It is a Go port of `gnss-product-management` and `gpm-cli`; see
[`docs/go-migration.md`](docs/go-migration.md) for the original rationale and
benchmarks.

`pride-ppp` is out of scope.

## Build

```bash
go test ./... && go build -o gnssommelier ./cmd/gnssommelier
```

Requires Go 1.25; `go.mod` pins the go1.25.9 toolchain. Runtime dependencies:

| Module | Used for |
|---|---|
| `gopkg.in/yaml.v3` | decoding specifications |
| `github.com/jlaffaye/ftp` | FTP and FTPS |
| `github.com/pkg/sftp`, `golang.org/x/crypto` | SFTP |
| `github.com/jackc/puddle/v2` | the FTP and SFTP connection pool |
| `github.com/failsafe-go/failsafe-go` | retry with backoff |
| `golang.org/x/net` | parsing HTTP index pages |
| `golang.org/x/sync` | concurrency limits |
| `gocloud.dev` | S3 buckets |

`go.uber.org/goleak` is used by tests only.

## Library use

`pkg/app` is the entry point. An `App` loads the specifications, owns the
network manager, and answers two kinds of question, each built fluently.

**Find or download one product:**

```go
a, err := defaults.App(app.Options{BaseDir: "/data/gnss"})
defer a.Close()

report, err := a.Query().
    ForProduct("ORBIT").
    On(date).
    Where("prodquality", "FINAL").       // the same as Where("TTT", "FIN")
    Sources("COD", "ESA").
    Prefer("AAA", "COD", "GFZ").
    Search(ctx)                      // or .Download(ctx)
```

**Make a dependency complete for a date:**

```go
dep, err := specifications.LoadDependency("my-products.yaml")
err = a.AddDependency(dep)           // kept in the App under its name

res, err := a.Dependency("my-products").    // "gipsyx-final" is built in
    On(date).
    Resolve(ctx, resolve.Options{})  // or resolve.Options{LocalOnly: true}

path, ok := res.Path("JPL_GNSS_POS")    // one path per product name
```

Things to know:

- **Parameters go by code or by readable name.** `Where` and `Prefer` take a
  field's code (`TTT`) or the readable name the catalog declares for it
  (`prodquality`), and values the same way (`FIN` or `FINAL`), in any case. The
  readable names are data, in their own spec,
  `pkg/defaults/specs/query/query_spec.yaml`: each entry binds a name to a
  field and may name some of its values, so adding one is an edit there. An unknown name,
  a value that does not fit the field's pattern, and a field the date sets
  (`YYYY`) are errors. A dependency file's constraints and preferences and
  the command's `-where` and `-prefer` flags accept the same names.
- **Builders are values.** Every method returns a new builder, so a partly
  built query can be kept and reused. A mistake made while building is
  reported when the query runs.
- **`OnRange(start, end)`** covers a range of dates. `Query.Search` returns
  one ranked list; `ResolveRange` on a dependency returns one result per
  date.
- **`Where(field, values...)`** hard-filters; **`Prefer(field, order...)`**
  ranks without excluding.
- **With `Options.BaseDir` set, local comes first.** A search looks in that
  cache directory before asking any server, and a file found there is not
  asked for remotely. Where to look is an argument to the method:
  `Search(ctx, app.LocalOnly)` never contacts a server, and
  `Search(ctx, app.RemoteOnly)` ignores the directory. `Download` and
  `Targets` take the same argument.
- **Resolving is idempotent.** Each requirement is looked for locally first,
  so resolving a date that is already complete lists local directories and
  contacts no server. That is the whole "is it already done?" check: there
  are no manifests, leases or stores.
- **A dependency pins what a product leaves open.** The version digit `V`
  in a long product name is not fixed by any product, because some products
  are published in several versions (the IGS real-time combination as 2 and
  3). A requirement that wants one says so in its constraints, for example
  `{AAA: IGS, TTT: RTS, V: "3"}`; see `dev/specs/dependencies/`.
- **A dependency is a YAML file, used as loaded.** It is a named list of
  requirements (a product plus constraints) with an order of preference. It
  is not part of the catalog and is not compiled: `App.AddDependency` keeps
  it in a map by name, and a product or field it names that the catalog does
  not have fails that one requirement when it is resolved.

`pkg/defaults` is the quick way in. `defaults.App(options)` is an App over
the built-in specifications; `defaults.Catalog()` is that catalog, compiled
once; `defaults.Sources()` returns the specifications uncompiled, for a
caller that adds its own spec tree before `catalog.Compile`; and
`defaults.Dependencies()` returns the built-in dependencies, which
`defaults.App` adds for you; and `defaults.HealthFile()` is where the command
remembers server health. An App
itself has one constructor, `app.New(catalog, options)`, and knows nothing of
the built-in specifications.

Each package under `pkg/` is usable without `App`; see [Layout](#layout).

## Specifications

The YAML specs are a vendored copy of gpm-specs in `pkg/defaults/specs/`, embedded in the
binary, so no checkout of the Python packages is needed.

Some files there are not from upstream, and the sync leaves them alone:

- Every file with `gipsyx` in its name: the JPL native GipsyX parameter,
  format, products, offerings at JPL and cache layout, each in the folder
  for its kind (`meta/gipsyx_meta.yaml`, `formats/gipsyx_format_spec.yaml`,
  `products/gipsyx_product_spec.yaml`, `centers/jpl_gipsyx.yaml`,
  `cache/gipsyx_cache.yaml`). Each JPL file type is a product of its
  own: `JPL_GNSS_META`, `JPL_GNSS_EO`, `JPL_GNSS_PCM`, `JPL_GNSS_POS`,
  `JPL_GNSS_TDP` and `JPL_GNSS_WLPB`, plus `JPL_GNSS_DONE`, the marker JPL
  publishes when a day's Rapid set is complete.
- `dependencies/`: the built-in dependencies, `gipsyx-final` and
  `gipsyx-rapid`. `defaults.App` adds them, so `a.Dependency("gipsyx-final")`
  and `gnssommelier resolve gipsyx-final` work with no files.
- `query/`: the readable parameter names.

Upstream's `local/` directory is `cache/` here, and format specs have a
folder of their own, `formats/`, where upstream keeps them in `products/`. Every `*.yaml` file in a folder is read
as the kind of spec that folder holds, so a spec tree can split any kind over
several files, and a file in the wrong folder is an error.

- `$GNSSOMMELIER_SPECS` (read by `defaults.App` and the command) or
  `-spec-dir` names a directory laid out like `pkg/defaults/specs/` that
  replaces them whole, the GipsyX files included. A directory with no `query/` has no readable
  names, so `prodquality` is unknown there and only field codes work. In code, `defaults.LoadCatalog(dir)` compiles one.
- `-specs DIR` (repeatable) adds a tree on top, for a consumer's own
  products, centers and layouts. It may only add definitions, never redefine
  one.
- `scripts/sync-specs.sh <gpm-specs-configs-dir>` refreshes the vendored copy
  and records its upstream commit in `pkg/defaults/specs/SOURCE`. It replaces the files,
  so the local changes listed in
  [`pkg/defaults/specs/UPSTREAM-PENDING.md`](pkg/defaults/specs/UPSTREAM-PENDING.md) must be re-applied
  afterwards.

Two things in the specs drive the network behaviour:

- **Each server declares `max_connections`**, the most connections held open
  to it at once (4 when absent). There is no global per-host flag.
- **A server's `protocol` is one of** `ftp`, `ftps`, `http`, `https`, `s3`,
  `sftp` or `file`. An unknown one is a compile error with file and line.

## Commands

```
search     find products across analysis centers
download   find products and fetch them into a local directory
resolve    make a dependency complete for a date or range
centers    list configured analysis centers
products   list known product types
classify   parse a product filename into its metadata
catalog    show catalog statistics
```

`gnssommelier <command> -h` lists flags.

### Examples

```bash
# What do the specs declare?
gnssommelier catalog
gnssommelier centers

# Final orbits for one day, preferring CODE then Wuhan
gnssommelier search ORBIT -date 2025-01-15 -where prodquality=FINAL -prefer AAA=COD,WUM

# A date range, restricted to two centers, as JSON
gnssommelier search CLOCK -date 2025-01-01 -to 2025-01-07 \
    -center COD -center GFZ -json

# Is it already on disk? No network at all.
gnssommelier search ORBIT -date 2025-01-15 -base-dir /data/gnss -local-only

# Fetch the best match into a local directory
gnssommelier download ORBIT -date 2025-01-15 -where prodquality=FINAL -limit 1 -base-dir /data/gnss

# What is this file?
gnssommelier classify WUM0MGXRAP_20250150000_01D_05M_ORB.SP3

# Everything a processing task needs for a day
gnssommelier resolve gipsyx-final -date 2025-01-15 -base-dir /data/gnss

# Where would it come from? Downloads nothing.
gnssommelier resolve my-products.yaml -date 2025-01-15 -dry-run
```

### `resolve`

A dependency is a YAML file with `name`, `preferences` and `dependencies`
(its list of requirements). For each requirement `resolve` looks in
`-base-dir` first, then
searches the centers in a cascade over the first preference's values (stopping
at the first that has the product), then downloads the best match. Running it
again finds everything locally and contacts no server.

A dependency may also have `bundles`, each naming member products that must
come from one family:

```yaml
bundles:
  - name: precise-products
    members: [ORBIT, CLOCK, ERP, BIA, ATTOBX]
    coherence: [AAA, TTT, PPP]   # the default
```

The members of a bundle are resolved together. Every candidate for each is
searched for on every server, the candidates are grouped by their coherence
values, and the first family by preference that has every required member is
taken. If a required member of it cannot be downloaded, the next family is
tried. A bundle resolves whole or not at all: when no family is complete,
every member reports why, even those some source has. A family already
complete in `-base-dir` is used without asking a server.

Nothing coordinates between processes. Two running at once on the same date
may both download a file; each download is staged and renamed into place, so
neither sees a partial file.

### Flags worth knowing

| Flag | Notes |
|---|---|
| `-base-dir` | Local directory for products. Without it, search is remote-only, and `download` and `resolve` refuse to run (except `resolve -dry-run`). Also read from `$GNSSOMMELIER_BASE_DIR`. |
| `-where K=V` | Hard filter. Repeatable. `-where TTT=FIN,RAP` means either. A readable name works too: `-where prodquality=FINAL`. |
| `-prefer F=V1,V2` | Ranks without excluding. Repeatable; earlier flags outrank later ones. |
| `-center ID` | Restrict to a center. Repeatable. Does not disable the local lookup; use `-remote-only` for that. |
| `-local-only` / `-remote-only` | Look only locally / ignore the local directory. |
| `-limit N` | Use at most the N best results. |
| `-stall-timeout` | Abandon a download after this long with no data. There is deliberately no total download timeout. |
| `-hedge-delay` | Ask the next mirror of a file if one has not answered after this long (default 2s). The first to match wins. Negative never hedges. |
| `-health-file` | Where unreachable servers are remembered between runs (default `hosts.json` under the user cache directory). Empty keeps nothing. |

### Exit codes

| Exit | Meaning |
|---|---|
| 0 | Found, downloaded, or complete |
| 1 | Nothing found, or required products missing; every source answered |
| 2 | Some sources could not be reached, or a transfer failed; worth retrying |
| 3 | Bad arguments, specifications or local storage |
| 130 | Interrupted |

## How it behaves

- **Limits.** Every server has a limiter sized to its `max_connections`. Any
  number of concurrent calls is safe; the excess queues. One permit is held
  back for listings, so a listing never waits behind a server's worth of
  downloads. Servers that name the same machine (same protocol and host)
  share one limiter, and the lowest declared limit wins.
- **Connections.** FTP and SFTP hold connections of their own, in a pool the
  same size as the limiter. Sequential work stays on one connection, and a
  connection idle for 45 seconds is discarded. HTTP leaves pooling to
  `net/http`, and S3 to its SDK.
- **Timeouts.** A listing or stat has a deadline. A download has a stall
  timer instead, so a slow but moving transfer is fine and a silent one ends
  after `-stall-timeout`. FTP commands ignore context, so cancellation closes
  the connection's sockets.
- **Retries.** A timeout is never retried: a server that timed out once
  rarely answers the next attempt. Other transient failures are retried with
  exponential backoff, and the permit is released while waiting. A failed
  download restarts from the beginning. "Not found" is never retried, and
  "unreachable" is never reported as "not found".
- **Health.** A server that fails to answer twice in a run with no success
  is skipped for the rest of it, and one whose latest outcome in an earlier
  run was a failure is skipped for 6 hours. Only "did not answer" counts: a
  refused login, an HTTP error status or a missing file means it answered.
  The record is saved to `-health-file` on close, and a missing, corrupt or
  unwritable file never fails a run.
- **Listings.** Identical concurrent listings share one request, and a
  successful listing is kept for the life of the client. A caller that gives
  up does not cancel the request for the others. An S3 listing is filtered
  by filename prefix on the server.
- **Mirrors.** Targets with the same product and filename pattern are copies
  of one file. A local copy is tried first, then servers by protocol, one at
  a time until one matches. A miss or failure moves to the next copy at
  once; a copy silent for `-hedge-delay` is joined by the next, and the first
  match wins.
- **Search waits; resolve is greedy.** A search waits for every server, so
  it reports everything available and a slow or unreachable server costs its
  timeout. Resolving a dependency wants one good file per requirement, so
  once a file has been found on a server it stops waiting on servers that
  have never answered and reports those copies as not waited for. A file
  found locally does not trigger this. The members of a bundle are the
  exception: choosing a family needs every candidate, so a bundle waits for
  every server, as a search does.
- **Filenames.** A file matches when its name is what the product's
  template gives, optionally followed by `.gz`, `.Z`, `.bz2` or `.zip`.
  Nothing else may follow, so `X.CLK` and `X.CLK.gz` match and `X.CLK_V2`
  does not. A trailing `.*` in a spec's filename template means the same.
- **Downloads.** A transfer lands in a temporary file and is renamed into
  place only after its size and any declared checksum verify. `.gz` files
  are expanded unless the layout keeps them compressed. Each file gets a
  provenance record beside it. Total staging is capped, so concurrent
  downloads cannot fill the disk.
- **Layering** is enforced by `internal/archtest`, by folder: `pkg/model` is
  pure and cannot reach the network, `pkg/adapters` is the only place that
  talks to a server, `pkg/services` orchestrates the two, and nothing imports
  upward.

## Layout

```
path                        role                                         Python counterpart
cmd/gnssommelier            CLI                                          gpm-cli
pkg/defaults/specs          vendored, embedded spec YAML                 gpm-specs
pkg/model/template          compiled {FIELD} templates: render, match    PathTemplate, utilities
pkg/model/specifications    parse-only spec types, with source           specifications/
                            positions; loads dependencies
pkg/model/catalog           spec compiler: parameters, formats,          environments: ProductRegistry
                            products, centers, servers, layouts;
                            readable parameter names -> field codes
pkg/model/query             Planner: query -> search targets, on the     factories/search_planner,
                            servers or in a local cache directory;       environments/workspace
                            Classifier: filename -> product
pkg/adapters/network        FTP/FTPS/SFTP/HTTP(S)/S3/file; per-server    factories/connection_pool
                            limits, retry, health across runs
pkg/adapters/provenance     per-file provenance records                  lockfile/
pkg/services/search         find search targets on servers: copy         factories/remote_transport,
                            sets, hedging, matching, ranking             ranking
pkg/services/fetch          staged, verified download into a local       pipelines/download
                            directory
pkg/services/resolve        make a dependency complete for a date        pipelines/resolve
pkg/app                     App, fluent Query and Resolution, the        client/
                            added dependencies
pkg/defaults                the built-in catalog and an App over it      defaults/
internal/archtest           layering rules, as tests
dev                         development scripts, and the example
                            dependencies they use
```

Each package depends only on those above it. `pkg/app` adds no logic of its
own: it wires the others together.

## Interoperability

Provenance sidecars use the `_prov.json` suffix. Their JSON records remain
wire-compatible with `gnss_product_management.lockfile`, but the Python
implementation's default lookup expects `_lock.json` and will not discover
these sidecars automatically.

## Tests and development scripts

```bash
go test -race ./...
GNSSOMMELIER_LIVE=1 go test -run TestLive -v ./pkg/adapters/network/   # real CDDIS, IGN and JPL
```

`pkg/model/catalog`, `pkg/adapters/network`, `pkg/model/specifications` and
`pkg/model/template` have tests, and `pkg/model/catalog` compiles the real bundled
specs, so a spec change that breaks compilation fails the build. The other
packages under `pkg/` have none yet. They are exercised by the scripts in
`dev/`, run from the repository root:

| Script | Checks | Network |
|---|---|---|
| `go run dev/app_search.go` | the fluent query: plan, search, range, named parameters, errors | CDDIS, BKG |
| `go run dev/app_download.go` | download, local-first search, cached re-download | CDDIS |
| `go run dev/app_resolve.go` | dependency resolution: local-only, dry run, idempotence, range | JPL |
| `go run dev/network_live.go` | the network manager: FTPS, FTP, HTTPS, S3, limits, health | several |
| `go run dev/longname_survey.go` | version digits and suffixes in real listings | CDDIS, BKG |
| `go run dev/search_orbits.go` | every center searched for ORBIT on a date, with timing | all |
| `go run dev/probe_servers.go` | each server listed on its own, with its failure if any | all |
| `go run dev/gipsyx_dependency.go` | a built-in GipsyX dependency resolved into a cache, then the cache queried for the product paths | JPL |
| `go run dev/pride_dependency.go` | the PRIDE-PPPAR final dependency, with its bundle, resolved for a date | all |
| `go run dev/rts_survey.go` | which servers hold real-time (RTS) files, and how they are named | CDDIS, BKG, COD, GFZ, JPL |

All of them are read-only on the servers and write only to temporary
directories.

## Not implemented

- **SFTP host-key verification.** An SFTP server's host key is accepted
  without checking, as the Python client does. The archives are public and
  nothing is uploaded.
- **An object store as the local directory.** `BaseDir` must be a local
  path. S3 is supported as a server to read from; COD is served that way.
- **Coordination between processes**: leases, per-date manifests and
  publishing to a store. These were removed with the old `Ensure` path.
- **Resuming a partial download**, and fetching a file by its exact path
  without listing its directory.
- **Credentials from `~/.netrc`.** A server is anonymous unless its hostname
  URL carries a user and password, as GFZ's does.
- The TOML user config and the `probe` subcommand.

More background in
[`docs/go-migration.md`](docs/go-migration.md#what-is-not-built).
