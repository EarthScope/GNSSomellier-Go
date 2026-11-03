# gnssommelier (Go)

A Go port sketch of `gnss-product-management` + `gpm-cli`. See
[`docs/go-migration.md`](docs/go-migration.md) for the design rationale,
benchmarks, and what is deliberately missing.

`pride-ppp` is out of scope.

## Build

```bash
go test ./... && go build -o gnssommelier ./cmd/gnssommelier
```

Requires Go 1.25; `go.mod` pins the go1.25.9 toolchain (see
[Concurrency and cancellation](#concurrency-and-cancellation) for why). Runtime
dependencies: `gopkg.in/yaml.v3`, `golang.org/x/sync`, `golang.org/x/time`,
`github.com/jlaffaye/ftp`; `go.uber.org/goleak` for tests.

## Specifications

The YAML specs are a vendored copy of gpm-specs in `specs/`, embedded in the
binary, so no checkout of the Python packages is needed. Point
`$GNSSOMMELIER_SPECS` or `-spec-dir` at a directory laid out like `specs/` to
override them. `scripts/sync-specs.sh <gpm-specs-configs-dir>` refreshes the
copy and records its upstream commit in `specs/SOURCE`. `gnssommelier catalog`
shows which set was loaded.

## Commands

```
search     find products across analysis centers
download   find products and fetch them into a workspace
mirror     keep a fetch set complete for a date or range (the scheduled job)
centers    list configured analysis centers
products   list known product types
classify   parse a product filename into its metadata
catalog    show resolved catalog statistics
```

`gnssommelier <command> -h` lists flags.

### Examples

```bash
# What did resolution produce, and from where?
gnssommelier catalog

# Final orbits for one day, preferring CODE then Wuhan
gnssommelier search ORBIT -date 2025-01-15 -where TTT=FIN -prefer AAA=COD,WUM

# A date range, restricted to two centers, as JSON
gnssommelier search CLOCK -date 2025-01-01 -to 2025-01-07 \
    -center COD -center GFZ -json

# Is it already on disk? No network at all.
gnssommelier search ORBIT -date 2025-01-15 -base-dir /data/gnss -local-only

# Fetch the best match into a workspace
gnssommelier download ORBIT -date 2025-01-15 -where TTT=FIN -base-dir /data/gnss

# What is this file?
gnssommelier classify WUM0MGXRAP_20250150000_01D_05M_ORB.SP3

# The scheduled job: keep a fetch set complete for yesterday
gnssommelier mirror -set igs-rapid.yaml -base-dir /data/gnss -lag 1

# Backfill a year; start several identical copies and they share the range
gnssommelier mirror -set igs-final.yaml -base-dir /data/gnss \
    -start 2024-01-01 -end 2024-12-31 -max-runtime 50m
```

### `mirror`

A fetch set is a YAML file in the dependency-spec shape (`name`,
`preferences`, `dependencies`). For each date `mirror` checks the date's
manifest and stops there if it is still valid. Otherwise it resolves each
dependency: workspace first, then a cascade over the first preference's values
(stopping at the first that has the product), then a download. When every
required product is present it writes the manifest. A repeat run over finished
dates contacts no server.

Dates are worked in GPS-week blocks, each claimed with a lease under
`<base-dir>/leases`. Identical tasks over the same range divide it between them;
a task that is killed holds its block for at most `-lease-ttl`.

| Exit | Meaning |
|---|---|
| 0 | Every date complete, held by another task, or left by a clean shutdown |
| 1 | Required products not published yet (every source answered) |
| 2 | Sources unreachable or transfers failed; worth retrying |
| 3 | Configuration, lease or storage error |
| 4 | `-max-runtime` reached with dates left unattempted |

One JSON log record, `"mirror finished"`, summarises each run: date statuses,
bytes transferred, and per-host dials, reuses, retries, stalls and
circuit-breaker state.

### Flags worth knowing

| Flag | Notes |
|---|---|
| `-base-dir` | Workspace root. Without it, search is remote-only and download refuses to run. Also read from `$GNSSOMMELIER_BASE_DIR`. |
| `-where K=V` | Hard filter. Repeatable. `-where TTT=FIN,RAP` means either. |
| `-prefer F=V1,V2` | Ranks without excluding. Repeatable; earlier flags outrank later ones. |
| `-center ID` | Restrict remote centers. Repeatable. Does not disable local lookup — use `-remote-only` for that. |
| `-per-host` | Connections per server. Keep at 2–4 for CDDIS, which throttles anonymous FTPS; 6–8 is fine for COD, WUM, GFZ. |
| `-stall-timeout` | Abandon a download after this long with no data. There is deliberately no total download timeout. |
| `-cache-ttl` | Directory listing cache lifetime. `mirror` keeps listings for the whole run unless this is set. |
| `-hedge-delay` | Start the next mirror of a file if one has not answered after this long (default 2s). The first to match wins. Negative never hedges. |
| `-health-file` | Where unreachable servers are remembered between runs (default `hosts.json` under the user cache dir). Empty keeps nothing. |
| `-local-only` / `-remote-only` | Skip remote / skip workspace. |

Exit codes: `0` found, `1` nothing found or a transfer failed, `2` usage,
`130` interrupted. A search that found nothing distinguishes "every source
answered and none had it" from "some sources were unreachable" in both the
message and stderr.

## Concurrency and cancellation

- **Connections.** Each host's capacity is two channels per slot class: idle
  connections and empty slots. Checkout prefers an idle connection, so
  sequential work stays on one connection. One slot is reserved for listings so
  they never queue behind downloads. Connections are dialed lazily, rate
  limited per host, and discarded after idling past `IdleTTL`.
- **Timeouts.** Listings have a deadline. Downloads have a stall timer instead,
  so a slow but moving transfer is fine and a silent one ends after
  `-stall-timeout`. FTP commands ignore context, so every operation arms
  `context.AfterFunc` to close the connection's sockets on cancellation.
- **Failure.** Retries release the slot before backing off (exponential, full
  jitter). A host that fails three dials in a row is skipped for two minutes.
  "Not found" is never retried; "unreachable" is never reported as "not found".
- **Mirrors.** Targets with the same product and filename are copies of one
  file. Workspace copies come first, then by transport (`rank.go`), and copies
  are listed one at a time until one matches. A miss or failure moves to the
  next copy at once; a copy silent for `-hedge-delay` is joined by the next,
  and the first match wins. A host whose latest listing in an earlier run
  failed is skipped for 6 hours from that failure, and within a run a host is
  skipped after two failures with no success. A skipped copy is reported as
  unreachable, so the date stays retryable, never "missing"; but if the
  resolver's preference cascade finds the product at a lower-preference center,
  that copy is used instead. Delete the health file or pass `-health-file ""`
  to force a retry sooner. Outcomes are saved to `-health-file` when the client
  closes, and only if some host was contacted; a missing, corrupt or
  unwritable file never fails a run.
- **Dedupe.** Concurrent listings of one directory, and concurrent downloads of
  one file, share a single request through `internal/flight`. A caller that
  gives up does not cancel it for the others.
- **Shutdown.** SIGTERM stops `mirror` claiming new blocks; in-flight dates get
  `-grace` to finish, then leases are released for the next task. A second
  signal stops at once.
- **Layering** is enforced by `internal/archtest`: core packages cannot reach
  the network, nothing imports upward, and only the command handles signals.

The toolchain is pinned to go1.25.9 because go1.25.0's `testing/synctest`
intermittently failed to treat a `WaitGroup` wait as durably blocking, freezing
the fake clock in one resolver test. The same test is stable on go1.25.9.

## Layout

```
path                  role                                        Python counterpart
cmd/gnssommelier      CLI
specs                 vendored, embedded spec YAML                gpm-specs
internal/tmpl         compiled {FIELD} templates: render, match   PathTemplate, utilities
internal/flight       refcounted call dedupe with a TTL cache
internal/spec         YAML decoding, nothing else                 specifications/
internal/bundle       spec loading: embedded copy or override     environments: LoadedSpecs
internal/catalog      one-pass resolution, indexes, classifying   environments: ProductRegistry
internal/workspace    storage roots, exposed as offerings         environments/workspace
internal/plan         query -> directories + filename matchers    factories/search_planner
internal/transport    FTP/FTPS/HTTP(S)/file, slots, breaker       factories/connection_pool
internal/health       hosts marked down across runs
internal/lease        exclusive, expiring claims on date blocks
internal/manifest     per-date record that makes re-runs no-ops
internal/discover     execute a plan, match, rank                 factories/remote_transport, ranking
internal/fetch        verified download, staging budget, dedupe   pipelines/download
internal/resolve      fetch sets over date ranges (mirror job)    pipelines/resolve
internal/lockfile     lockfile models (wire-compatible)           lockfile/
internal/client       wiring and the run lifecycle                client/
internal/archtest     layering rules, as tests
```

Each package depends only on those above it. Names follow the Python package
where its name is the clearer one; the layout stays flat, because the layering
above, not grouping by kind, is what the packages are organised around.

## Interoperability

Lockfile sidecars are wire-compatible with
`gnss_product_management.lockfile`, verified in both directions: a sidecar
written by this binary parses and hash-validates under the Python
implementation. The two can share a workspace during a phased migration.

## Tests

Clean under `-race`. Catalog, plan and discovery tests run against the real
bundled specs rather than fixtures, so a spec change that breaks resolution
fails the build. Concurrency tests (`transport`, `flight`, `resolve`, `app`) run
inside `testing/synctest` bubbles with a fake clock and check for goroutine
leaks with goleak. Nothing in the default test run contacts a server.

```bash
go test -race ./...
GNSSOMMELIER_LIVE=1 go test -run TestLive -v ./internal/transport/   # real CDDIS and IGN
go test ./internal/plan/ -run XXX -bench . -benchmem
```

## Not implemented

SFTP (GFZ is unreachable without it), object-store (`s3://`) workspaces
including lease and manifest stores, the TOML user config, and the `probe`
subcommand. Details and effort estimates in
[`docs/go-migration.md`](docs/go-migration.md#what-is-not-built).
