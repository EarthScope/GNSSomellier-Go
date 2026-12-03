# GNSSomellier-Go — concerns inventory

Snapshot of the working tree on `go-port-import` after the migration into `pkg/`, 2026-12-02 (uncommitted).
Layer ranks are the ones enforced by `internal/archtest/arch_test.go`.

## Concerns and owners

| # | Concern | Owner | Rank |
|---|---|---|---|
| 1 | Embedded spec data | `specs/embed.go` (meta, products, centers, local) | 0 |
| 2 | Templates: compile, render, regex, literal prefix, extract | `pkg/template` | 0 |
| 3 | Shared in-flight calls with a result cache | `internal/flight` | 0 |
| 4 | Strict YAML decoding, 1:1 structs, source positions | `pkg/specifications` | 1 |
| 5 | Loading a dependency (a named list of requirements) from YAML | `pkg/specifications/dependency.go` | 1 |
| 6 | Collecting spec files into `Sources` (`AddTreeFS`, per-kind `Add…FS`) | `pkg/catalog/sources.go` | 2 |
| 7 | Compiling specs: parameters, formats, products, centers, layouts | `pkg/catalog` (`Compile` and the `CompileX` stages) | 2 |
| 8 | Servers: enumerated protocol, host, base path, credentials, connection limit | `pkg/catalog/server.go` | 2 |
| 9 | Query planning (query → search targets, with prefix and exact name) | `pkg/query/planner.go` | 2 |
| 10 | Filename → product classification | `pkg/query/classify.go` | 2 |
| 11 | Named query parameters (`Date`, `Quality`) | `pkg/query/params.go` | 2 |
| 12 | The local cache: planning a query against a directory given as an argument | `pkg/query/planner.go` (`PlanLocal`) | 2 |
| 13 | Protocol backends (ftp/ftps/http/s3/file); FTP connection pool | `pkg/network/{ftp,http,blob,file}.go` | 3 |
| 14 | Per-server limits, retries, stall watchdog, listing reuse | `pkg/network/{server,limiter,watchdog}.go` | 3 |
| 15 | Server health, within a run and across runs | `pkg/network/health.go` | 3 |
| 16 | Per-file provenance sidecars (`_prov.json`) | `pkg/provenance` | 3 |
| 17 | Copy sets, mirror ordering, hedging, greedy abandonment, matching, ranking | `pkg/search` | 4 |
| 18 | Download: size/checksum verify, gunzip, staging, disk cap, dedupe | `pkg/fetch` | 4 |
| 19 | Dependency resolution: local first, preference cascade, fetch, item status | `pkg/resolve` | 4 |
| 20 | Default catalog, spec-directory loading, `GNSSOMMELIER_SPECS` | `pkg/app/defaults.go`, `pkg/app/app.go` | 5 |
| 21 | Composition (catalog, network client, planner, finder, fetcher, resolver, the cache directory path) | `pkg/app/app.go` | 5 |
| 22 | Fluent builders: `Query`, `Resolution`; the map of added dependencies | `pkg/app/{query,dependencies}.go` | 5 |
| 23 | CLI: search, download, resolve, centers, products, classify, catalog; exit codes; signals | `cmd/gnssommelier` | 6 |
| 24 | Layering rules | `internal/archtest` | 6 |

Gone since the previous snapshot: the root package (`Ensure`, `Lookup`, `Resolve`, `Retryable`), leases, manifests and set digests, blob-store publishing, the multi-root workspace, the search index (`internal/catalog`), the spec registry (`internal/registry`), the shutdown lifecycle with a grace period, and the dependency-spec compile stage.

## Outside-world boundaries

| Boundary | Touched by |
|---|---|
| Network (FTP, HTTP, S3) | `pkg/network` only, driven by `pkg/search` and `pkg/fetch` |
| Filesystem: product files, staging | `pkg/fetch` (writes), `pkg/network` file backend (reads), `pkg/query` `PlanLocal` (paths only) |
| Filesystem: durable metadata | `pkg/provenance` (sidecars), `pkg/network` (health file) |
| Filesystem: specifications | `pkg/app` (`SpecDir`, `GNSSOMMELIER_SPECS`), `pkg/specifications` (dependency files) |
| Cloud credentials | `gocloud.dev` default chain, inside `pkg/network/blob.go` |
| Signals | `cmd/gnssommelier` only |
| Environment variables | `pkg/app` (`GNSSOMMELIER_SPECS`), `cmd` (`GNSSOMMELIER_BASE_DIR`) |
| Caller | `pkg/app`; every package beneath it is also importable |

## Leaks closed by the migration

Numbers are from the previous snapshot.

- L1, L4. One `Catalog` type; no validator at the orchestration rank.
- L2. `Planner.PlanLocal` and `fetch` read the catalog's compiled layouts; layout directories are compiled once.
- L3. One name, "dependency", and one type, `specifications.Dependency`; an entry in it is a `Requirement`.
- L5. Local storage is a `catalog.Server` with the `File` protocol, built by `Planner.PlanLocal`, not a faked spec struct.
- L8. Protocol order ranks the `catalog.Protocol` enum, not strings.
- L9. Patience is gone: a timeout is never retried, and a search is always greedy.
- L10. One record of server health, in `pkg/network`, fed by every operation including downloads.
- L13. `fetch` downloads a `search.Result`, which carries its own public `query.SearchTarget`.
- L14. The declared protocol winning over the hostname's scheme is a catalog compile rule, not a transport quirk.
- L15–L20. The root package, its aliases, its two constructors and `examples/` are gone; `cmd` uses only `pkg/app`.

## Leaks still open

- **Library errors quote CLI flags.** `network.ErrServerDown` tells the reader to pass `-health-file ""`.
- **`fetch` knows layout policy.** It reads each product's directory and keep-compressed rule from the catalog's layouts, and writes provenance sidecars.
- **`pkg/` reaches into `internal/`.** `pkg/network` and `pkg/fetch` import `internal/flight`.
- **Quality names are code, not data.** `FINAL`→`FIN` and the rest are a map in `pkg/query/params.go`, and the field is fixed as `TTT`.
- **First declaration wins.** A server's credentials and bucket options come from whichever center's declaration reaches the network client first.
- **`provenance` has a second, Python-style manifest model** (`LoadManifest`/`SaveManifest`) with no callers.
- **`archtest` still ranks the module root**, which no longer has a package.
- **Five packages have no tests**: `pkg/app`, `query`, `search`, `fetch`, `resolve`. They are covered only by `dev/` scripts, most of which need a network.

## Data gaps (not layering issues)

- No remote center offers `RINEX_OBS`, `RINEX_NAV` or `RINEX_MET`; they appear only in `specs/local/local_config.yaml`. A RINEX search plans no remote targets.
- Station (`SSSS`), sampling, duration, RINEX version and constellation exist only as untyped `Where` constraints. Date and quality are the only named parameters; there is no session (hourly / 15-minute) model.
- No center declares an S3 bucket, so the S3 backend is exercised only by `dev/network_live.go`.
- The long-name products pin `V` to `0`, so the IGS real-time combinations (versions 2 and 3) cannot be found.
- Long-name filename templates end in `.*`, so a search target almost never has an exact name and a listing is always needed.
