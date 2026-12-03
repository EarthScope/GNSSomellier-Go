# GNSSomellier-Go — concerns inventory

Snapshot of the working tree on `go-port-import` after the migration into `pkg/`, 2026-12-02 (uncommitted).
Layer ranks are the ones enforced by `internal/archtest/arch_test.go`, which ranks a package by its parent folder: `pkg/model` 0, `pkg/adapters` 1, `pkg/services` 2, `pkg/app` 3, `pkg/defaults` 4, `cmd` 5.

## Concerns and owners

| # | Concern | Owner | Rank |
|---|---|---|---|
| 1 | Embedded spec data | `pkg/defaults/specs/embed.go` (meta, products, centers, local) | 0 |
| 2 | Templates: compile, render, regex, literal prefix, extract | `pkg/model/template` | 0 |
| 3 | Sharing identical concurrent listings and keeping their results | `pkg/adapters/network/shared.go` (unexported) | 1 |
| 4 | Strict YAML decoding, 1:1 structs, source positions | `pkg/model/specifications` | 0 |
| 5 | Loading a dependency (a named list of requirements, with bundles) from YAML | `pkg/model/specifications/dependency.go` | 0 |
| 6 | Collecting spec files into `Sources` (`AddTreeFS`, per-kind `Add…FS`) | `pkg/model/catalog/sources.go` | 0 |
| 7 | Compiling specs: parameters, formats, products, centers, layouts | `pkg/model/catalog` (`Compile` and the `CompileX` stages) | 0 |
| 8 | Servers: enumerated protocol, host, base path, credentials, connection limit | `pkg/model/catalog/server.go` | 0 |
| 9 | Query planning (query → search targets, with prefix and exact name) | `pkg/model/query/planner.go` | 0 |
| 10 | Filename → product classification | `pkg/model/query/classify.go` | 0 |
| 11 | Readable names for parameters and their values (declared in their own spec, `query/query_spec.yaml`), and resolving them to fields and codes | `pkg/model/catalog/parameter.go` (`ParameterRegistry.Resolve`) | 0 |
| 12 | The local cache: planning a query against a directory given as an argument | `pkg/model/query/planner.go` (`PlanLocal`) | 0 |
| 13 | Protocol backends (ftp/ftps/sftp/http/s3/file); the connection pool FTP and SFTP share | `pkg/adapters/network/{ftp,sftp,http,blob,file,pool}.go` | 1 |
| 14 | Per-server limits, retries, stall watchdog, listing reuse | `pkg/adapters/network/{server,limiter,watchdog}.go` | 1 |
| 15 | Server health, within a run and across runs | `pkg/adapters/network/health.go` | 1 |
| 16 | Per-file provenance sidecars (`_prov.json`) | `pkg/adapters/provenance` | 1 |
| 17 | Copy sets, mirror ordering, hedging, greedy abandonment, matching, ranking | `pkg/services/search` | 2 |
| 18 | Download: size/checksum verify, gunzip, staging, disk cap, dedupe | `pkg/services/fetch` | 2 |
| 19 | Dependency resolution: local first, preference cascade, bundles (members from one coherent family), fetch, item status | `pkg/services/resolve` | 2 |
| 20 | Default catalog, a ready App, spec-directory loading, `GNSSOMMELIER_SPECS`, the default health file | `pkg/defaults` | 4 |
| 21 | Composition (catalog, network manager, planner, finder, fetcher, resolver, the cache directory path) | `pkg/app/app.go` | 3 |
| 22 | Fluent builders: `Query`, `Resolution`; the map of added dependencies | `pkg/app/{query,dependencies}.go` | 3 |
| 23 | CLI: search, download, resolve, centers, products, classify, catalog; exit codes; signals | `cmd/gnssommelier` | 5 |
| 24 | Layering rules | `internal/archtest` | 5 |

Gone since the previous snapshot: the root package (`Ensure`, `Lookup`, `Resolve`, `Retryable`), leases, manifests and set digests, blob-store publishing, the multi-root workspace, the search index (`internal/catalog`), the spec registry (`internal/registry`), the shutdown lifecycle with a grace period, and the dependency-spec compile stage.

## Outside-world boundaries

| Boundary | Touched by |
|---|---|
| Network (FTP, HTTP, S3) | `pkg/adapters/network` only, driven by `pkg/services/search` and `pkg/services/fetch` |
| Filesystem: product files, staging | `pkg/services/fetch` (writes), `pkg/adapters/network` file backend (reads), `pkg/model/query` `PlanLocal` (paths only) |
| Filesystem: durable metadata | `pkg/adapters/provenance` (sidecars), `pkg/adapters/network` (health file) |
| Filesystem: specifications | `pkg/defaults` (`GNSSOMMELIER_SPECS`, `LoadCatalog`), `pkg/model/specifications` (dependency files) |
| Cloud credentials | `gocloud.dev` default chain, inside `pkg/adapters/network/blob.go` |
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
- L9. Patience is gone: a timeout is never retried. Whether a find is greedy is an argument to `Finder.Find`: off for a search, on for dependency resolution.
- L10. One record of server health, in `pkg/adapters/network`, fed by every operation including downloads.
- L13. `fetch` downloads a `search.Result`, which carries its own public `query.SearchTarget`.
- L14. The declared protocol winning over the hostname's scheme is a catalog compile rule, not a transport quirk.
- L15–L20. The root package, its aliases, its two constructors and `examples/` are gone; `cmd` uses only `pkg/app`.

## Leaks still open

- **Library errors quote CLI flags.** `network.ErrServerDown` tells the reader to pass `-health-file ""`.
- **`fetch` knows layout policy.** It reads each product's directory and keep-compressed rule from the catalog's layouts, and writes provenance sidecars.
- **First declaration wins.** A server's credentials and bucket options come from whichever center's declaration reaches the network manager first.
- ~~**`provenance` has a second, Python-style manifest model** (`LoadManifest`/`SaveManifest`) with no callers.~~ Removed; provenance now owns checking, staging, committing and expanding files in local storage.
- ~~**Five packages have no tests**: `pkg/app`, `query`, `search`, `fetch`, `resolve`.~~ Every package now has tests that need no network ([ADR-0015](adr/0015-tests-need-no-network.md)).

## Data gaps (not layering issues)

- No remote center offers `RINEX_OBS`, `RINEX_NAV` or `RINEX_MET`; they appear only in `pkg/defaults/specs/cache/cache_config.yaml`. A RINEX search plans no remote targets.
- Station (`SSSS`), sampling, duration, RINEX version and constellation exist only as untyped `Where` constraints. Only `TTT` has a readable name (`prodquality`); the others can be given one in `query/query_spec.yaml`; there is no session (hourly / 15-minute) model.
- COD is the only center served from an S3 bucket (AIUB's, S3-compatible and not on AWS).
- The version digit `V` is not pinned by any product. A dependency pins it in its constraints when it wants one solution; a query that leaves it open gets every version, and a short filename prefix.
- Real-time (`RTS`) products are offered at CDDIS (the IGS combination, versions 2 and 3) and at Wuhan. Wuhan's, and whether the plain-FTP mirrors hold any, could not be checked from the development network.
- A fully bound search target now knows its file's name (`SearchTarget.Name`), but nothing fetches by name yet: a search still lists the directory.
