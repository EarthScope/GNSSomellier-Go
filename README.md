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
| `github.com/jackc/puddle/v2` | the FTP connection pool |
| `github.com/failsafe-go/failsafe-go` | retry with backoff |
| `golang.org/x/net` | parsing HTTP index pages |
| `golang.org/x/sync` | concurrency limits |
| `gocloud.dev` | S3 buckets |

`go.uber.org/goleak` is used by tests only.

## Library use

`pkg/app` is the entry point. An `App` loads the specifications, owns the
network client, and answers two kinds of question, each built fluently.

**Find or download one product:**

```go
a, err := app.New(app.Options{BaseDir: "/data/gnss"})
defer a.Close()

report, err := a.Query().
    ForProduct("ORBIT").
    On(query.Date(date)).
    On(query.Quality("FINAL")).
    Sources("COD", "ESA").
    Prefer("AAA", "COD", "GFZ").
    Search(ctx)                      // or .Download(ctx)
```

**Make a dependency complete for a date:**

```go
dep, err := specifications.LoadDependency("gipsyx-final.yaml")
err = a.AddDependency(dep)           // kept in the App under its name

res, err := a.Dependency("gipsyx-final").
    On(query.Date(date)).
    Resolve(ctx, resolve.Options{})  // or resolve.Options{LocalOnly: true}

path, ok := res.Path("JPL_GNSS")
```

Things to know:

- **`On` takes named parameters only.** `query.Date` and `query.Quality` are
  typed values; a bare `time.Time` or string does not compile.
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
- **A dependency is a YAML file, used as loaded.** It is a named list of
  requirements (a product plus constraints) with an order of preference. It
  is not part of the catalog and is not compiled: `App.AddDependency` keeps
  it in a map by name, and a product or field it names that the catalog does
  not have fails that one requirement when it is resolved.

`app.DefaultCatalog()` returns the catalog compiled from the built-in
specifications. `app.DefaultSources()` returns them uncompiled, for a caller
that adds its own spec tree before `catalog.Compile` and
`app.NewFromCatalog`.

Each package under `pkg/` is usable without `App`; see [Layout](#layout).

## Specifications

The YAML specs are a vendored copy of gpm-specs in `specs/`, embedded in the
binary, so no checkout of the Python packages is needed.

- `$GNSSOMMELIER_SPECS`, `-spec-dir` or `app.Options.SpecDir` names a
  directory laid out like `specs/` that replaces them whole.
- `-specs DIR` (repeatable) adds a tree on top, for a consumer's own
  products, centers and layouts. It may only add definitions, never redefine
  one.
- `scripts/sync-specs.sh <gpm-specs-configs-dir>` refreshes the vendored copy
  and records its upstream commit in `specs/SOURCE`. It replaces the files,
  so the local changes listed in
  [`specs/UPSTREAM-PENDING.md`](specs/UPSTREAM-PENDING.md) must be re-applied
  afterwards.

Two things in the specs drive the network behaviour:

- **Each server declares `max_connections`**, the most connections held open
  to it at once (4 when absent). There is no global per-host flag.
- **A server's `protocol` is one of** `ftp`, `ftps`, `http`, `https`, `s3`,
  `sftp` or `file`. An unknown one is a compile error with file and line.
  `sftp` compiles but has no backend yet.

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
gnssommelier search ORBIT -date 2025-01-15 -quality FINAL -prefer AAA=COD,WUM

# A date range, restricted to two centers, as JSON
gnssommelier search CLOCK -date 2025-01-01 -to 2025-01-07 \
    -center COD -center GFZ -json

# Is it already on disk? No network at all.
gnssommelier search ORBIT -date 2025-01-15 -base-dir /data/gnss -local-only

# Fetch the best match into a local directory
gnssommelier download ORBIT -date 2025-01-15 -quality FINAL -limit 1 -base-dir /data/gnss

# What is this file?
gnssommelier classify WUM0MGXRAP_20250150000_01D_05M_ORB.SP3

# Everything a processing task needs for a day
gnssommelier resolve gipsyx-final.yaml -date 2025-01-15 -base-dir /data/gnss

# Where would it come from? Downloads nothing.
gnssommelier resolve gipsyx-final.yaml -date 2025-01-15 -dry-run
```

### `resolve`

A dependency is a YAML file with `name`, `preferences` and `dependencies`
(its list of requirements). For each requirement `resolve` looks in
`-base-dir` first, then
searches the centers in a cascade over the first preference's values (stopping
at the first that has the product), then downloads the best match. Running it
again finds everything locally and contacts no server.

Nothing coordinates between processes. Two running at once on the same date
may both download a file; each download is staged and renamed into place, so
neither sees a partial file.

### Flags worth knowing

| Flag | Notes |
|---|---|
| `-base-dir` | Local directory for products. Without it, search is remote-only, and `download` and `resolve` refuse to run (except `resolve -dry-run`). Also read from `$GNSSOMMELIER_BASE_DIR`. |
| `-quality` | `FINAL`, `RAPID` or `ULTRA`; the `TTT` field under a readable name. |
| `-where K=V` | Hard filter. Repeatable. `-where TTT=FIN,RAP` means either. |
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
- **Connections.** Only FTP holds connections of its own, in a pool the same
  size as the limiter. Sequential work stays on one connection, and a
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
- **Greedy search.** Once a file has been found on a server, the search
  stops waiting on servers that have never answered and reports those copies
  as not waited for. A file found locally does not trigger this.
- **Downloads.** A transfer lands in a temporary file and is renamed into
  place only after its size and any declared checksum verify. `.gz` files
  are expanded unless the layout keeps them compressed. Each file gets a
  provenance record beside it. Total staging is capped, so concurrent
  downloads cannot fill the disk.
- **Layering** is enforced by `internal/archtest`: core packages cannot reach
  the network, and nothing imports upward.

## Layout

```
path                  role                                         Python counterpart
cmd/gnssommelier      CLI                                          gpm-cli
specs                 vendored, embedded spec YAML                 gpm-specs
pkg/template          compiled {FIELD} templates: render, match    PathTemplate, utilities
pkg/specifications    parse-only spec types, with source           specifications/
                      positions; loads dependencies
pkg/catalog           spec compiler: parameters, formats,          environments: ProductRegistry
                      products, centers, servers, layouts
pkg/query             Planner: query -> search targets, on the     factories/search_planner,
                      servers or in a local cache directory;       environments/workspace
                      Classifier: filename -> product;
                      Date and Quality parameters
pkg/network           FTP/FTPS/HTTP(S)/S3/file; per-server         factories/connection_pool
                      limits, retry, health across runs
pkg/provenance        per-file provenance records                  lockfile/
pkg/search            find search targets on servers: copy         factories/remote_transport,
                      sets, hedging, matching, ranking             ranking
pkg/fetch             staged, verified download into a local       pipelines/download
                      directory
pkg/resolve           make a dependency complete for a date        pipelines/resolve
pkg/app               App, fluent Query and Resolution, the        client/, defaults/
                      added dependencies, default catalog
internal/flight       shared in-flight calls with a result cache
internal/archtest     layering rules, as tests
dev                   development scripts and the GipsyX spec
                      bundle they use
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
GNSSOMMELIER_LIVE=1 go test -run TestLive -v ./pkg/network/   # real CDDIS, IGN and JPL
```

`pkg/catalog`, `pkg/network`, `pkg/specifications`, `pkg/template` and
`internal/flight` have tests, and `pkg/catalog` compiles the real bundled
specs, so a spec change that breaks compilation fails the build. The other
packages under `pkg/` have none yet. They are exercised by the scripts in
`dev/`, run from the repository root:

| Script | Checks | Network |
|---|---|---|
| `go run dev/app_search.go` | the fluent query: plan, search, range, named parameters, errors | CDDIS, BKG |
| `go run dev/app_download.go` | download, local-first search, cached re-download | CDDIS |
| `go run dev/app_resolve.go` | dependency resolution: local-only, dry run, idempotence, range | JPL |
| `go run dev/network_live.go` | the network client: FTPS, FTP, HTTPS, S3, limits, health | several |
| `go run dev/longname_survey.go` | version digits and suffixes in real listings | CDDIS, BKG |

All of them are read-only on the servers and write only to temporary
directories.

## Not implemented

- **SFTP.** GFZ's server is declared but unreachable.
- **An object store as the local directory.** `BaseDir` must be a local
  path. S3 is supported as a server to read from, but no built-in center
  declares a bucket.
- **Coordination between processes**: leases, per-date manifests and
  publishing to a store. These were removed with the old `Ensure` path.
- **Resuming a partial download**, and fetching a file by its exact path
  without listing its directory.
- **Credentials from `~/.netrc`.** A server is anonymous unless its hostname
  URL carries a user and password.
- The TOML user config and the `probe` subcommand.

More background in
[`docs/go-migration.md`](docs/go-migration.md#what-is-not-built).
