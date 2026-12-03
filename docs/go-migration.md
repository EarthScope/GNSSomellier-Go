# Migrating gnss-product-management to Go

> Imported from GNSS-PPP-ETL @ a9e685b. Paths under go/ are now at the repo root.
>
> **Updated 2026-12-02.** The measurements, the Python defects and the risks
> below are the original exploration and are unchanged. The package layout has
> since moved into `pkg/`; [Design of the Go sketch](#design-of-the-go-sketch),
> [Concurrency](#concurrency) and [Running it](#running-it) describe it as it
> is now. Line counts, benchmarks and "what is not built" predate that move:
> see [`README.md`](../README.md) for the current state.

An exploration with a working sketch, now this repository ([`README.md`](../README.md)). Scope is the three
non-PRIDE packages: `gpm-specs`, `gnss-product-management`, `gpm-cli`.
`pride-ppp` is deliberately excluded.

Status: **sketch**. It builds, resolves the real bundled specs, plans searches,
lists FTP/FTPS/HTTP(S)/local directories, downloads with verification, and
writes lockfiles that the Python implementation validates. It is not a
drop-in replacement — see [What is not built](#what-is-not-built).

---

## Summary

The port is tractable. 8,744 lines of Python (the three packages, excluding
tests) map to 4,888 lines of Go covering most but not all of the same ground —
see [What is not built](#what-is-not-built). The reduction comes from three
resolution layers becoming one and the "mutable parameter bag" pattern
disappearing; it is partly offset by Go's explicit error handling and by the
doc comments carrying the rationale for each divergence.

The speed win is real but concentrated in one place: **query planning**, which
is pure CPU and currently costs 28 ms per product per day. Transport time is
network-bound and will not change. The win therefore matters in proportion to
how much planning a workload does — a single interactive search barely notices,
a year-long reprocessing campaign goes from minutes of CPU to seconds.

Two things I did not expect to find, both independent of the migration
decision:

- An interrupted download leaves a **truncated file that is trusted forever**.
- `.sources("local")` **searches all 16 remote centers** over the network.

Both are described under [Defects found](#defects-found-in-the-python-implementation)
and are worth fixing in Python regardless of whether the port proceeds.

---

## Measurements

Same machine (M3 Max), same bundled specs, same dates. Python 3.14 / Go 1.25.
Go figures are `go test -bench` medians; Python figures are `statistics.median`
over 15 runs (3000 for `classify`).

| Operation | Python | Go | Ratio |
|---|---:|---:|---:|
| CLI process start (`--help` / `catalog`) | 1.10 s | 0.02 s | **55×** |
| interpreter import / binary init | 0.86 s | — | — |
| load 21 YAML files + resolve catalog | 232 ms | 17.7 ms | **13×** |
| resolve only (YAML already parsed) | — | 0.61 ms | — |
| plan `ORBIT`, 320 targets | 28.4 ms | 0.28 ms | **101×** |
| plan `CLOCK`, 259 targets | 22.9 ms | 0.23 ms | **98×** |
| plan `ORBIT TTT=FIN`, 135 targets | 25.0 ms | 0.11 ms | **221×** |
| plan `ORBIT` × 365 days | 10.6 s | 0.15 s | **71×** |
| `classify` one filename | 6.0 µs | 2.9 µs | 2.1× |

Target counts match Python exactly (320 / 259 / 135), which is the main
equivalence check: the two implementations plan the same work.

Two rows deserve comment.

**`classify` is only 2× faster.** It is already a loop over precompiled
`re` patterns in C. Anything in this codebase that bottoms out in CPython's C
layer will not improve much. That is a useful sanity check on the other
numbers — they are large because the Python code is doing real work
(`model_copy(deep=True)` in a loop), not because Go is magic.

**The constrained plan is where the designs diverge.** Python takes
*longer* to produce 135 targets (25.0 ms) than Go takes to produce 320
(0.28 ms), and barely benefits from the constraint at all (28.4 → 25.0 ms),
because it expands every combination and then filters. Go narrows first, so
constraining makes it 2.5× faster (0.28 → 0.11 ms). This is the single
biggest structural difference and it is discussed below.

### Mirror-ordered discovery

Live `-dry-run` of `examples/ppp-core.yaml` (`AAA=COD`, 2025-01-15). Each pair
of runs uses one fresh health file. Every run exits 0 and resolves all five
products to the same CDDIS copies (`COD0OPSFIN` ORBIT, CLOCK, BIA, ATTOBX and
`COD0OPSRAP` ERP). Servers contacted means hosts with at least one dial or
listing in the `"mirror finished"` record, plus the local workspace.

| | Servers contacted | Wall time |
|---|---|---:|
| Benchmark before this change (GNSS-PPP-ETL), ORBIT/CLOCK/ERP/BIA (one product each) | CDDIS, AIUB (no DNS), KASI (refused) | 2.2-2.5 s |
| Benchmark before this change, ATTOBX | CDDIS, IGN, Wuhan, KASI (refused) | 10.9 s |
| Pre-change discover code (925ce24), whole set, 2026-11-02 | workspace, CDDIS, IGN, Wuhan; AIUB and KASI fail to dial | 68.6 s |
| Pre-fix (tried last), run 1, whole set | workspace, CDDIS, IGN, Wuhan; AIUB and KASI fail to dial | 74.1 s |
| Pre-fix (tried last), run 2, whole set | same as run 1 | 74.7 s |
| Skip down hosts (2959cc7), run 1, whole set | workspace, CDDIS, IGN, Wuhan; AIUB and KASI fail to dial | 71.2 s |
| Skip down hosts (2959cc7), run 2, whole set | workspace, CDDIS | 2.3 s |

Per host, Dials / DialFailures / Listings (retries):

| host | pre-fix run 1 and 2, pre-change code | skip, run 1 | skip, run 2 |
|---|---|---|---|
| CDDIS (ftps) | 1 / 0 / 1 | 1 / 0 / 1 | 1 / 0 / 1 |
| IGN | 3 / 0 / 3 (2) | 3 / 0 / 3 (2) | not contacted |
| Wuhan | 3 / 0 / 3 (2) | 3 / 0 / 3 (2) | not contacted |
| AIUB | 0 / 3 / 0 (2), circuit open | 0 / 3 / 0 (2), circuit open | not contacted |
| KASI | 0 / 3 / 0 (2), circuit open | 0 / 3 / 0 (2), circuit open | not contacted |

The network changed between the benchmark and 2026-11-02, and that explains
most of the slowdown. The pre-change code takes 68.6 s too. KASI now times out
on connect (3 x 20 s) instead of refusing. IGN and Wuhan accept the login but
their passive data connections time out (curl does the same), so each listing
fails after 3 attempts (65-72 s). Many planned variants are on no healthy
mirror (MGX, ULT, other samplings). Under the first design those copy sets
went on to the hosts tried last, and Search waited for them. Hosts marked down
are now skipped and reported as unreachable (`discover.ErrHostDown`), so run 2
contacts only CDDIS. Run 1 still pays the timeouts once, because it is what
learns which hosts are down.

### Live validation

Outbound FTP is blocked in the sandbox I tested in, so FTP/FTPS is exercised
only by unit tests. HTTPS was validated end to end against a real center:

```
$ gnssommelier download ATTATX -date 2025-01-15 -center IGS -base-dir /data/gnss
STATUS      SIZE   FILE
downloaded  57.5M  /data/gnss/table/igs20.atx
```

That single command exercised: spec load → catalog resolve → `REFFRAME`
computed from the date to `igs20` → plan → HTML index parse → filename match →
staged download → checksum → sidecar write. Re-running reported `cached`. The
sidecar it wrote was then parsed and hash-validated by the **Python**
implementation, so the two can share a workspace during a phased migration.

---

## What made the Python code slow

Not the language. Three specific choices, in descending order of cost.

### 1. Three resolution layers, each a full copy of the one below

```
FormatCatalog    format × version × variant   → Product
ProductCatalog   product × version × variant  → Product      (re-materialised)
ResourceCatalog  center × product × pin-combo → SearchTarget (cartesian, deep-copied)
```

`ResourceCatalog` eagerly expands the cartesian product of every center's pinned
parameters at import time. For the bundled specs that is **981 fully expanded
`SearchTarget` objects**, built before any query is asked.

Then every query deep-copies the ones it touches. `SearchPlanner.get` for
`ORBIT` performs roughly 1300 `model_copy(deep=True)` calls — in
`search_planner` (twice), `resource_catalog`, `environment.source_product`, and
again in `WormHole.search`.

The Go version resolves once into 104 `Offering` values that hold a pointer to
a shared `*Product` plus unexpanded pin groups. Expansion happens during
planning, *after* filters are applied. Nothing is deep-copied at any point.

```
Python: 981 SearchTargets held, expanded eagerly
Go:     104 Offerings held, 981 combinations expanded lazily
```

### 2. `Parameter.value` holds either a literal or a regex

This is the subtlest problem and the one I would fix first even without a port.

`SearchPlanner.get` step 6 does:

```python
for param in rq.product.parameters:
    if param.value is None:
        param.value = param.pattern   # value is now a regex
```

So downstream code cannot tell a concrete value from a pattern. `infer_from_regex`
then has to *reverse-engineer* which substring of the built regex came from which
parameter, by searching for each parameter's value text left to right:

```python
idx = regex.find(param.value, pos)   # positional string hunt
```

The Go version keeps declaration and binding separate, so the compiled template
knows where its field boundaries are and emits real named capture groups:

```go
rx, _ := product.Filename.Regex(bindings, product.Pattern)
values := tmpl.Extract(rx, filename)   // map[string]string, by name
```

One compiled regex replaces `PathTemplate.derive`, `PathTemplate.to_regex`,
`ParameterCatalog.interpolate`, and `infer_from_regex` — four mechanisms with
four slightly different substitution rules.

### 3. Date fields recomputed per template

`ParameterCatalog.resolve_params` and `interpolate` are called per product
template per target. There are ~33 computed fields and 320 targets, so the same
nine date functions run thousands of times per query. Go evaluates them once per
request and shares the result behind a two-level `Bindings` view. That change
alone cut allocations per plan from 540 KB to 262 KB.

---

## Defects found in the Python implementation

These are independent of the port. I would fix 1 and 2 in Python now.

### 1. An interrupted download is trusted forever

`ConnectionPoolFactory.download_file` streams directly to the destination path.
The per-file sidecar is written afterwards, by `DownloadPipeline._download_one`,
only on success.

So if the process dies mid-transfer, a truncated file sits at the real
destination path with no sidecar. On the next run,
`WormHole._validate_cached_or_evict` does:

```python
lock = get_lock_product(path)
if lock is None or validate_lock_product(lock, mode=STRICT):
    return True          # no sidecar → trusted
```

No sidecar means "trusted". The truncated product is treated as a satisfied
dependency permanently, and `download_one` logs *"Skipping download, file
already exists"*. Only entries with a spec-declared `checksum` (a handful of
static tables) escape this.

`decompress_gzip` has the same shape: it writes the output then unlinks the
input, so a crash in between can leave neither a valid archive nor a valid
product.

The Go version stages both operations in a temporary file in the destination
directory and `rename`s into place after size and checksum verification, so a
partial result is never visible at the real path. Covered by
`TestNoStagingFilesLeftBehind` and `TestCorruptCacheIsEvicted`.

### 2. `.sources("local")` searches every remote center

`ProductQuery._resolve_sources` ends with:

```python
return local_ids or None, remote_ids or None
```

`SearchPlanner.get` treats `None` as "no restriction". So `.sources("local")`
yields `remote_ids = [] or None → None` → all 16 centers are contacted over the
network. I hit this while benchmarking: a query I expected to be local-only hung
for two minutes.

The Go version separates the two axes explicitly (`Centers`, `Locals`,
`SkipRemote`, `SkipLocal`) so "empty" and "unrestricted" cannot be confused.

### 3. Failures are indistinguishable from absence

`WormHole._list_dir` converts every listing exception into `[]` with a log
warning. A search against a center that is down returns zero results and the CLI
exits 1 — exactly as if the center simply had no data that day. There is no way
for a caller to tell "not published yet" from "could not ask".

Go returns a `Report` carrying both `Results` and `Failures`, and
`Report.Absent()` means "every source answered, and none had it". The CLI says
so:

```
error: no products found, and 1 source(s) could not be reached
```

### 4. The listing cache never expires, and races

`ConnectionPoolFactory._listing_cache` has no TTL, so a long-running worker never
sees files published after it first looked. It is also check-then-act — the lock
is released before the network call — so N concurrent queries for the same
directory all fetch it.

Go gives the cache a TTL and wraps fetches in `singleflight`, so duplicate
concurrent listings collapse into one request.

### 5. No cancellation anywhere

There is no timeout or cancellation path through `WormHole` → `ConnectionPool` →
`fsspec` beyond fsspec's own 30 s connect timeout. A stalled listing holds a
`ThreadPoolExecutor` worker indefinitely, and Ctrl-C during a wide search does
not reliably stop it. Go threads `context.Context` through every transport call.

### 6. A typo in a center YAML silently deletes products

`ResourceCatalog.build` skips entries whose `product_name` is not in the catalog
(`if version_catalog is None: continue`), and `_build_remote_catalogs` never
reports it. Misspelling a product in a center file removes it from every future
query with no diagnostic. Go treats an unresolvable reference as a build error
naming the file and entry.

---

## Design of the Go sketch

Layers, bottom up. Each depends only on those above it in this list.

| Package | Responsibility | Replaces |
|---|---|---|
| `pkg/model/template` | compile `{FIELD}` templates; render and build matchers | `PathTemplate`, `interpolate`, `infer_from_regex` |
| `pkg/model/specifications` | YAML → parse-only structs with source positions (one file per spec kind); loads dependencies | the `from_yaml` methods |
| `pkg/model/catalog` | spec compiler: `CompileX` stages and `Compile` driver build immutable live types; servers with an enumerated protocol | `Format`/`Product`/`ResourceCatalog`, `ProductRegistry` |
| `pkg/model/query` | query → search targets (directories + matchers); filename → product; a local cache directory planned as a file server | `SearchPlanner`, `WorkSpace` |
| `pkg/adapters/network` | FTP/FTPS/HTTP(S)/S3/file; per-server limits, retry, listing reuse, health | `ConnectionPool*`, `fsspec` |
| `pkg/adapters/provenance` | provenance records and validation | `lockfile/*` |
| `pkg/services/search` | find targets on servers, match, rank | `WormHole`, `ranking` |
| `pkg/services/fetch` | verified download, decompress, sidecar | `DownloadPipeline` |
| `pkg/services/resolve` | make a dependency complete for a date | `ResolvePipeline` |
| `pkg/app` | wiring, fluent `Query` and `Resolution`, added dependencies, default catalog | `GNSSClient.from_defaults`, `ProductQuery` |
| `cmd/gnssommelier` | CLI | `gpm-cli` |

Three decisions carry most of the benefit.

**The compiled template is the keystone.** `template.Template` holds an ordered
sequence of literal and field chunks. From it you can render a path, or build an
anchored regex where bound fields are literals and unbound fields are named
capture groups. Recovering parameters from a matched filename becomes a map
lookup instead of a positional string hunt.

**Local storage is just a server.** A local cache directory is a `catalog.Server`
whose protocol is `File`, and the planner can plan the same files against it
(`PlanLocal`, with the directory as an argument). One finder and one ranking
rule serve both "is it already on disk?" and "which center has it?". There is
no workspace type.
Python maintains two parallel paths (`WorkSpace` and `ProductRegistry`, each
implementing a `SourcePlanner` protocol) that `SearchPlanner` calls separately
and `ProductQuery` then has to re-split by source id — which is where defect 2
lives.

**Lazy expansion.** An offering holds the values a center serves per field, not
their combinations. The planner intersects each field with the caller's
constraints before the cartesian product is taken, and drops an offering
entirely when a constraint excludes it. This is why constraining a query makes
Go faster and Python barely faster.

### Concurrency

Python nests three independent `ThreadPoolExecutor`s — dates in `ProductQuery`
(8 workers), directories in `WormHole` (25), dependencies in `ResolvePipeline`
(15) — with no shared budget. A date-range dependency resolution can therefore
open far more connections per center than `max_connections` suggests, which
matters because CDDIS throttles anonymous FTPS.

Go has one `network.Manager` in which every server has its own limiter, sized to
the `max_connections` its spec declares, that every operation passes through
whatever level of fan-out it came from. Callers may start any number of
goroutines; the limiter bounds what reaches each server, and one permit is held
back so a listing never waits behind downloads. There is no total limit across
servers.

---

## What is not built

Honest gaps, roughly by effort to close.

- **SFTP.** `transport` returns `ErrUnsupported`. This is more than a corner:
  the one center declaring `sftp` is **GFZ**, which serves 5 products, so GFZ
  is entirely unreachable today. Offerings still plan; listing fails and is
  reported as a failure rather than silently dropped. The hostname also embeds
  credentials
  (`sftp://anonymous:anonymous%40isdc-data.gfz.de@isdc-data.gfz.de`), which the
  driver will need to parse rather than assuming anonymous FTP defaults. Needs
  `golang.org/x/crypto/ssh` + `pkg/sftp`; ~150 lines.
- **Cloud storage reads.** Done in part: `internal/store` writes to `s3://`
  through `gocloud.dev/blob` (files, leases, manifests). S3 is a write-only
  store here. Reads use a mounted path, so there is no blob read driver and
  `fetch` still stages through the local disk.
- **Dependency resolution.** `spec.DependencySpec` decodes and `internal/provenance`
  writes manifests, but the `ResolvePipeline` equivalent — resolve N
  dependencies, fast-path on an existing manifest, aggregate — is not written.
  It is a loop over `Search` + `Fetch` plus manifest validation; ~250 lines.
  This is what `pride-ppp` consumes, so it is required before anything can move.
- **User config file.** `gpm-cli` reads `~/.config/gnssommelier/config.toml`
  (`ConfigLoader`, 295 lines). The Go CLI is flags and env vars only.
- **`probe` subcommand.** `cmd_probe.py` is 519 lines of availability
  reporting; not ported.
- **Rich terminal output.** Deliberately `text/tabwriter` instead. Fine for a
  CLI, a visible downgrade from `rich` tables.
- **Auth.** `Server.auth_required` is decoded and ignored; FTP logs in
  anonymously. Same as the Python code, which also never uses it.

Test coverage is 40 tests (1,132 lines) across `tmpl`, `catalog`, `plan`,
`discover` and `fetch`, passing under `-race`. They run against the **real bundled specs**, not
fixtures, so a spec change that breaks resolution fails the Go build too. The
end-to-end tests use the local driver, so they are hermetic.

---

## Risks

**`pride-ppp` pins the boundary.** It imports `gnss_product_management`
directly — `GNSSClient`, `ResolvePipeline`, `DependencySpec`,
`DependencyResolution`. Porting the library without porting or re-interfacing
PRIDE means the two must talk over something. The lockfile is the natural seam
and already works (verified above), but PRIDE would need to read a manifest
instead of calling `resolve_dependencies`. That is the main integration cost and
it is not in the 3.5k lines written so far.

**HTTP directory listing is best-effort in both implementations.** It means
scraping an index page. `fsspec` does the same thing with the same fragility, so
this is not a regression, but the Go regex and `fsspec`'s will not fail
*identically* on an unusual index format. Any center whose HTML changes needs
re-testing on the Go side.

**RE2 has no lookaround or backreferences.** Python's `re` does. No bundled spec
uses them today (verified: all 33 field patterns compile), and
`catalog.buildMatcher` fails loudly rather than silently if one ever does — but
it is a real constraint on future spec authoring.

**Spec YAML is a vendored, embedded copy of `gpm-specs`.** `specs/` is
embedded in the binary, so it is self-contained; `scripts/sync-specs.sh`
refreshes the copy and records the upstream commit, at the cost of decoupling
the release cycles. `$GNSSOMMELIER_SPECS` or `-spec-dir` replaces the embedded
tree with a directory laid out like `specs/`. `--specs DIR` on the command line,
and the public `Registry` (`AddTreeFS`, `Add*`) in the library, add trees on
top — a consumer's own products, layouts and fetch sets — without redefining
anything already loaded.

**Team fluency.** Not my call to assess, but it is the largest real risk in any
port of a working system and does not show up in a benchmark table.

---

## Recommendation

Do not port for speed alone. 28 ms per plan is invisible interactively, and no
amount of Go removes network latency. If interactive search is the whole
workload, the honest recommendation is to fix defects 1 and 2 in Python and stop
there.

The port pays for itself in two situations:

1. **Bulk reprocessing.** A year of daily resolution over ~10 dependencies is
   ~10 minutes of pure planning CPU in Python versus ~10 seconds in Go, before
   any download. If that is a routine workload, this is the argument.
2. **Deployment.** A 9 MB static binary that starts in 20 ms, versus a 65-package
   virtualenv that takes 1.1 s to import, changes what is reasonable to run per
   task in a container or a scheduler.

A pragmatic middle path, if either applies: keep the Python library as the
supported API, and ship the Go binary as the batch/CLI front end. The lockfile
interop already works in both directions, so they can share a workspace without
either becoming a wrapper for the other. Closing the cloud-storage and
dependency-resolution gaps is the prerequisite, and those are the two items to
scope next — roughly 700–900 lines by the estimates above.

Either way, the spec compiler in `pkg/model/catalog` and the template
engine in `pkg/model/template` describe changes worth making in Python too. Collapsing
the three catalogs and separating value-from-pattern would recover a large part
of the planning cost without changing language at all.

---

## Running it

```bash
go test ./... && go build -o gnssommelier ./cmd/gnssommelier
```

```bash
./gnssommelier catalog
./gnssommelier search ORBIT -date 2025-01-15 -where prodquality=FINAL -prefer AAA=COD,WUM
./gnssommelier classify WUM0MGXRAP_20250150000_01D_05M_ORB.SP3
```

See [`README.md`](../README.md) for the full command surface.
