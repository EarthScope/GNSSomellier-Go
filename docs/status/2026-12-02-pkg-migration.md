# Where we are — 2026-12-02, after the migration into `pkg/`

Follows [2026-12-02-handoff.md](2026-12-02-handoff.md). **Nothing is committed.** The standing rules still hold: no commits, branches or worktrees unless asked, and on feature branches new behaviour is checked with dev scripts, not new tests.

## State

| Repo | Branch | State |
|---|---|---|
| `GNSSomellier-Go` | `go-port-import` | Builds; all remaining tests pass; CLI and dev scripts pass live |
| `USGS_GNSS/gnss-ppp-processing` | `ftd-feat-frgtqueconsumer-spot` | **Does not build.** It imports the root package, which is deleted |

## What changed

1. **`pkg/adapters/network` was redesigned.** The core is a per-server limiter; the connection pool is a detail of FTP and SFTP, on `jackc/puddle`. Retry is `failsafe-go`. The circuit breaker and `internal/health` were merged into one health record owned by the package. An S3 backend on `gocloud.dev/blob` was added. `Patience`, the dial-rate limit and the cache options are gone.
2. **`catalog.Server` exists**, with an enumerated `Protocol` and a per-server `max_connections` declared in the center specs.
3. **Everything else moved into `pkg/`**: `query` (planner, classifier, parameters), `search`, `fetch`, `resolve` and `app`. The workspace was dropped: the local cache is a directory path passed as an argument (`Planner.PlanLocal`, `Fetcher.One`, `resolve.Options.Dir`), and `App` holds one from `Options.BaseDir`.
0. **Folders are layers (2026-12-03).** The packages moved under three parent folders: `pkg/model` (catalog, query, specifications, template), `pkg/adapters` (network, provenance) and `pkg/services` (search, fetch, resolve). `pkg/app` stays at the top. Only import paths changed. `internal/archtest` now ranks a package by its folder.
0. **`pkg/defaults` (2026-12-03).** The built-in catalog, the embedded specs (`pkg/defaults/specs`) and a ready App moved out of `pkg/app` into a package above it: `defaults.App`, `Catalog`, `Sources`, `LoadCatalog`, `HealthFile`. `app.New(catalog, options)` is the one App constructor; `NewFromCatalog` and `Options.SpecDir` are gone.
0. **GipsyX is built in (2026-12-03).** The GipsyX spec files moved from `dev/specs/gipsyx` into `pkg/defaults/specs`, each in the folder for its kind with `gipsyx` in its name, plus a new `dependencies/` folder; they are compiled into the default catalog. `defaults.Dependencies()` returns `gipsyx-final` and `gipsyx-rapid`, `defaults.App` adds them, and `gnssommelier resolve` takes a built-in name as well as a file. The embedded `local/` directory is now `cache/`. Format specs have their own folder, `formats/`, and every `*.yaml` in a folder is loaded as that folder's kind. The single `JPL_GNSS` product was split into one product per file type (`JPL_GNSS_META`, `_EO`, `_PCM`, `_POS`, `_TDP`, `_WLPB`), so a dependency no longer constrains `GNSSEXT` and a result gives a path per product name.
4. **`pkg/app` is the entry point**, with a fluent `Query` and `Resolution` mirroring the Python `ProductQuery`. `On` takes the date; `Where` and `Prefer` take a parameter by its code or by a readable name the catalog declares (`prodquality` for `TTT`), resolved by `catalog.ParameterRegistry.Resolve` (2026-12-03; `pkg/model/query/params.go` is gone). The readable names are declared in their own spec, `pkg/defaults/specs/query/query_spec.yaml`, not in `meta_spec.yaml`.
5. **`Ensure` is gone.** Dependency resolution is idempotent through local-first lookup, with `resolve.Options{LocalOnly: true}` for a job that must not touch the network.
6. **Leases, manifests, store publishing and the dependency-spec compile stage were removed.** A dependency is a YAML file loaded with `specifications.LoadDependency` and added to the `App` with `AddDependency`, which keeps it in a map by name. One entry in it is a `Requirement`.
7. **Deleted:** the root package, twelve internal packages and `examples/`. `internal/` holds only `archtest` (2026-12-03: `flight` moved into `pkg/adapters/network` as the unexported `shared.go`, and `pkg/services/fetch` uses a per-file lock in its place).
8. **The CLI was rewritten** on `pkg/app`. `mirror` became `resolve <DEPENDENCY.yaml>`.
9. **Spec changes** (recorded in `pkg/defaults/specs/UPSTREAM-PENDING.md`): `max_connections: 4` on every server, COD on AIUB's S3 bucket, and real-time offerings at CDDIS.

The current layout and behaviour are in [`README.md`](../../README.md), `.blueprint/concerns.md` and `.blueprint/layers-and-abstractions.md`.

## Verification

```bash
gofmt -l pkg cmd dev && go vet ./... && go test ./...
```
```bash
go run dev/app_search.go && go run dev/app_download.go && go run dev/app_resolve.go
```

The dev scripts contact CDDIS (FTPS), BKG and JPL (HTTPS) and a public S3 bucket.

## Open items

1. **`gnss-ppp-processing` must be ported** to `a.AddDependency(dep)` once, then `a.Dependency(name).On(d).Resolve(ctx, resolve.Options{})`. It relied on leases, the lease wait and `PRODUCT_STORE` publishing, none of which exist now; that coordination has to be designed elsewhere.
2. **Tests.** `pkg/app`, `query`, `search`, `fetch` and `resolve` have none. About 5,000 lines of tests went with the internal packages.
3. **Plain FTP is unverified live.** It was unreachable from the development machine, with `curl` as well.
4. **No remote center declares RINEX products.**
5. **Direct fetch by exact filename** is not implemented. A fully bound target now carries its file's name, so it has become possible.
6. **`~/.netrc` credentials** are not read.
7. **Bundles: done 2026-12-03.** A dependency's `bundles` key is decoded (`specifications.Bundle`) and `pkg/services/resolve/bundle.go` resolves a bundle's members from one family, after Python's `_resolve_bundle`. `dev/pride_dependency.go` now gets all five precise products from COD/FIN/MGX. Still open: `refresh_on_force` is not decoded, so the Python PRIDE files do not load as they are; and a copy set returns one copy of a file, so a member whose download fails has no mirror to fall back on before its family is given up.
8. **Three spec gaps**, recorded as `TODO` comments in the spec files: LEAP_SEC and SAT_PARAMS have only Wuhan's plain-FTP source (`centers/wuhan_config.yaml`), no center offers OROGRAPHY (`centers/vmf_config.yaml`), and OROGRAPHY_1X1 has no home in the local layout (`local/local_config.yaml`).
9. **`meta_spec.yaml` format** (optional, from the earlier note): accept a plain mapping per field as well as the list-of-one-key-maps form.

## Server findings (2026-01-01 ORBIT search, `dev/probe_servers.go`)

- **COD moved.** `ftp.aiub.unibe.ch` no longer resolves; the COD spec now points at AIUB's S3-compatible bucket (`s3://aiub` at `zhw-b.s3.cloud.switch.ch`).
- **Plain FTP is blocked on the development machine's network**: logins succeed and the data connection times out, with `curl` and against unrelated public servers too. FTPS, HTTPS and S3 work.
- **KASI's control port was unreachable.**
- **GFZ is served over SFTP**, added as a backend on `github.com/pkg/sftp`. FTP and SFTP now share one generic connection pool (`pkg/adapters/network/pool.go`). The host key is not verified.
- **TUG's orbit pattern matched nothing** in its CDDIS directory; the spec may not match what is there.
- **Search is no longer greedy.** With COD on a fast bucket, the greedy rule cut an all-centers search from 18 files to 1. `Finder.Find` now takes `greedy` as an argument: off for `Search`, on for `Resolve`.

## Spec sync (upstream `GNSS-PPP-ETL` @ 8758b87)

- **BKG and Wuhan** are upstream's files with `max_connections` re-added: a rolling broadcast-navigation offering at BKG, and `RTS` products at Wuhan.
- **COD** has upstream's offerings (finals under `CODE/{YYYY}/`, rapids under `CODE/`) on the local S3 server. Upstream's `listing_url` server key is not supported here.
- `pkg/defaults/specs/SOURCE` now names that commit; `pkg/defaults/specs/UPSTREAM-PENDING.md` lists what still differs.

Found while checking the sync:

- **Fixed: the end of a filename.** Go anchored the filename pattern at both ends, so a compressed file never matched a template with no trailing `.*` (`BRDC00WRD_R_…_MN.rnx.gz` against `….rnx`); Python's remote search is unanchored. And where a template did end in `.*`, it matched too much (`…_CLK.CLK_V2`). The rule is now one for every template: the name the template gives, optionally followed by `.gz`, `.Z`, `.bz2` or `.zip` (`template.CompressionSuffixes`). A trailing `.*` in a spec is read as that same rule.
- **Changed: `V` is pinned by dependencies, not products.** The product-level `V: "0"` pin is removed. A dependency constrains `V` when it wants one solution (see `dev/specs/dependencies/`). Three real-time offerings were added at CDDIS for the IGS combination, which is published as versions 2 and 3; `dev/rts_survey.go` shows what each reachable server holds.

## Bugs fixed along the way

- `jlaffaye/ftp` leaves a 5-second deadline on the control connection after every transfer; a pooled connection reused later failed its next command. The deadline is now cleared before each use.
- Calls queued on a server when it was marked down each repeated the full timeout. They now fail as soon as they are admitted.
- A destination that cannot be written (a full disk, say) was retried and counted against the server. It is now a local error.
- In a date-range search, listings served from the kept cache did not count as "the server answered", so later dates were abandoned.
- A file found locally triggered the greedy rule and left files that were not yet local unsearched.
