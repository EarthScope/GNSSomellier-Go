# GipsyX product dependencies on S3

Status: agreed design, 2026-11-03. Expands the draft in
[`gnss-proc-harness.md`](gnss-proc-harness.md). Consumer:
`gnss-ppp-processing` (`/Users/franklyndunbar/Project/USGS_GNSS/gnss-ppp-processing`).

> **Note (2026-11-04).** The library API below that names fetch sets through
> `FetchSet` is superseded by
> [`docs/superpowers/specs/2026-11-04-spec-registry-design.md`](../docs/superpowers/specs/2026-11-04-spec-registry-design.md):
> consumers build a `Catalog` from a `Registry` holding their own spec tree,
> then call `NewClient` and `Ensure`. The rest of this document stands.

## Problem

`gnss-ppp-processing` fetches GipsyX orbit and clock products inside each
processing job. `GetCachedProducts` (`app/pkg/jobprocessing/task-engines/gipsyx-ppp-products`)
runs GipsyX's `fetchGNSSproducts.py` against JPL into a local disk cache. A
lock file, a staging directory and an in-process singleflight protect that
cache. Fetching, caching, validation and failure handling are tangled into the
processing harness.

In the cloud, jobs never receive a product directory, so every cloud job
fails `Validate` and lands in the DLQ (`docs/CURRENT_ARCH.md`, "Known gap").

## Goal

GNSSomellier owns each PPP engine's product dependencies. A resolver step
fetches a verified product set for a date and quality into S3. A processing job
asks GNSSomellier where that set is, reads it through a read-only mount, and
never fetches anything itself.

v1 covers one engine (GipsyX) and two qualities (Final, Rapid).

## Success criteria

1. **Resolve.** For one date and quality, `Client.Resolve` with
   `Store: s3://<bucket>/<prefix>` writes the GipsyX product set, its lockfile
   sidecars and its manifest to S3.
2. **Lookup from another process.** A separate process, with the bucket mounted
   through S3 Files, calls `Client.Lookup` and gets a directory gd2e accepts.
3. **Verification.** A truncated or missing file makes Lookup fail with
   `ErrIncomplete`. With hash checking enabled, a corrupted file of the right
   size also fails.
4. **Same scientific result.** On the reference station-days (AC77 2008-03-09
   Final, and AC77 on a Rapid day within the 30 days before the test runs),
   gd2e run with
   `-GNSSproducts <mount>/GIPSYX_GNSS_Products/<TTT>` produces the same `Row` as
   today's `fetchGNSSproducts.py` + `-orbClkDir` path.
5. **Idempotent.** Resolving a date that is already complete contacts no
   server.

## What gd2e needs

These findings come from the GipsyX 2.5 sources and a listing of JPL's server
(2026-11-03), and they shape the design.

- **No conversion step.** `gd2e.py -GNSSproducts <dir>` accepts a local
  directory laid out like `JPL_GNSS_Products/<Quality>`: `{YYYY}/YYYY-MM-DD.<ext>.gz`.
  gd2e runs the same `FetchGNSSproducts.makeFiles` code as
  `fetchGNSSproducts.py`, which:
  - gunzips the day's files into the run's own `GNSSinitValues/`;
  - picks the date window from the run's data span, splicing adjacent days
    if needed;
  - defaults `-prodTypeGNSS` to `fid`.

  Products are stored exactly as JPL publishes them.
- **Files per day:** `meta`, `eo`, `pcm`, `pos`, `tdp` and `wlpb`, all `.gz`,
  using the `fid` names (no `_nf` or `_nnr` suffix).
- **Final** is at `sideshow.jpl.nasa.gov/pub/JPL_GNSS_Products/Final/{YYYY}/`.
- **Rapid** is at `.../Rapid/{YYYY}/`, with the same names plus a completion
  marker, `YYYY-MM-DD.done`.
- **Ultra** reuses the same names and overwrites them every hour (with markers
  `YYYY-MM-DD.HH.55.done`). Ultra is out of scope for v1 (see Out of scope).

## Requirements

### R1. GipsyX fetch sets

1. **Spec entries.** Add the `JPL_GNSS` product to the specs:
   - the filename template is `{YYYY}-{MM}-{DD}.{EXT}.gz`, with `EXT` one of
     `meta`, `eo`, `pcm`, `pos`, `tdp` or `wlpb`;
   - there are two offerings on `jpl_sideshow`, constrained `TTT=FIN`
     (`Final/{YYYY}/`) and `TTT=RAP` (`Rapid/{YYYY}/`);
   - the Rapid `.done` marker is a product of its own, `JPL_GNSS_DONE`.

   These entries are contributed upstream to gpm-specs and synced in with
   `scripts/sync-specs.sh`. The vendored copy stays an exact copy of
   gpm-specs.
2. **Layout.** Add a `local_config.yaml` collection placing these products at
   `GIPSYX_GNSS_Products/{TTT}/{YYYY}/`. Any workspace root is then a valid
   `-GNSSproducts` parent: `<root>/GIPSYX_GNSS_Products/FIN`.
3. **Fetch sets.** Add two fetch sets in the existing dependency-spec shape:
   - `gipsyx-final`: the six files, `TTT: FIN`;
   - `gipsyx-rapid`: the six files plus `JPL_GNSS_DONE`, `TTT: RAP`.

   They are embedded in the binary like the specs, and overridable through the
   spec directory. Because the `.done` marker is a required dependency, a
   Rapid day that JPL has not finished publishing resolves as `Missing`, and
   no manifest is written.

### R2. Resolve and Lookup through the existing Client

No parallel machinery is added. Resolve and Lookup are the existing fetch-set
resolver and per-date manifest, reached through the `Client`.

| Concept | Existing construct | Change |
|---|---|---|
| Engine dependencies | fetch set (`resolve.Set`) | the R1 sets |
| Fetch one date | `resolve.Resolver`: workspace first, then the preference cascade, then download; block leases | called for a single date |
| Per-file integrity | lockfile sidecars and `provenance.Verify` | none |
| Commit marker | per-date `manifest`, written only when every required item is present | item paths relative to the workspace root (R4) |
| Already-cached lookup | `manifest.Load` + `Manifest.Valid` | exposed as `Client.Lookup` |

`Client` gains:

```go
// Resolve brings set's dependencies for date into the workspace and records
// the date's manifest. A date whose manifest is already valid returns at once
// without contacting any server.
func (c *Client) Resolve(ctx context.Context, set *resolve.Set, date time.Time) (resolve.DateResult, error)

// Lookup returns the manifest items for (set, date) after validating them
// against BaseDir. It never contacts a remote server.
func (c *Client) Lookup(set *resolve.Set, date time.Time, opts LookupOptions) ([]manifest.Item, error)

type LookupOptions struct {
    VerifyHashes bool // also hash every file against its lockfile sidecar
}
```

Lookup never dials a server, because the transport pool only connects on first
use.

### R3. Public package

The module root gains package `gnssommelier`. It is the only non-`internal`
package, and the layering test is updated to match. The package:

- re-exports `Client`, `Config`, `Resolve`, `Lookup` and `LookupOptions`;
- provides `FetchSet(name string)`, which loads an embedded set such as
  `"gipsyx-final"`;
- defines these error sentinels:

| Error | From | Means | Caller action |
|---|---|---|---|
| `ErrNotPublished` | Resolve | Date status `Missing`: every source answered and none has a required file yet | Retry after the publication lag |
| `ErrUnreachable` | Resolve | `Unreachable` or `Failed`: network failure, timeout, or a download that failed verification | Retry soon |
| `ErrInProgress` | Resolve | `Held`: another task holds the date's lease | Retry soon |
| `ErrNotResolved` | Lookup | No manifest for (set, date) | Resolve, then retry |
| `ErrIncomplete` | Lookup | Manifest present, but an item is missing or the wrong size (or hash, with `VerifyHashes`) | Retry soon. On a mount this is usually sync lag; otherwise the next Resolve repairs it. |
| any other error | both | Configuration, software or storage-permission fault | Fail and alert; do not retry |

Each error wraps the underlying cause, so callers test with `errors.Is` and
logs keep the detail.

### R4. Storage: reads through a path, writes through a bucket

- **Read root.** `Config.BaseDir` is a POSIX path: the S3 Files mount of the
  product bucket prefix in the cloud (`/mnt/products`), or a local directory.
  Lookup and the `file` transport only `stat`, `readdir` and `open` under it.
  No correctness property depends on the mount beyond reading files that
  exist.
- **Write root.** `Config.Store` is a `gocloud.dev/blob` URL:
  - `s3://bucket/prefix` in the cloud;
  - `file:///data` locally;
  - `mem://` in tests.

  Empty means `file://<BaseDir>`, so local use needs only `BaseDir`. Three
  thin adapters sit over one `*blob.Bucket`:
  1. a publish step: once a date has resolved, each item and its sidecar
     are uploaded from the local workspace before the manifest is saved;
  2. `resolve.Manifests`;
  3. `lease.Store`.
- **Publish order.** Content files and their lockfile sidecars are written
  first, and the date's manifest last. Each blob write is atomic per object,
  so no rename is needed, and the manifest never points at a partly written
  file. A reader may see a manifest before the files appear on a lagging
  mount; R3 classifies that as `ErrIncomplete`, which is retryable.
- **Leases** are generation objects written with `IfNotExist` only; no
  `If-Match` is needed. `file://` stores use the existing flock-based
  `lease.Dir` instead, because fileblob's `IfNotExist` is not atomic across
  concurrent writers.
- **One writer path.** The bucket prefix is written only through `Store`.
  Nothing writes through the mount, which processing tasks and the resolver
  mount read-only, if they mount it at all.
- **Relative manifest paths.** `manifest.Item.Path` is stored relative to the
  workspace root, so a manifest written through `s3://` validates against the
  mount. This is an incompatible format change, so `manifest.Schema` becomes
  2 and existing schema-1 manifests read as invalid; the next `mirror` run
  rewrites them.
- **Validation follows the caller's view of storage.** `Manifest.Valid` takes
  the size check as a function instead of calling `os.Stat`:
  - Resolve checks sizes through `Store` (`blob.Attributes`), so a resolver
    with no mount still sees a complete date as complete;
  - Lookup checks them with `os.Stat` under `BaseDir`, which is what the job
    will actually read.
- **Remote archives** stay on `internal/transport` (FTP, FTPS, HTTP and file,
  with its retries, slots, breaker and health). No change.

### R5. Resolver step in gnss-ppp-processing

- **Where it runs.** The schedule step resolves products before it enqueues
  any station-days. For each date it handles, it calls
  `Resolve(FetchSet("gipsyx-<quality>"), date)` with
  `Store: s3://<bucket>/<prefix>`. This runs in `cmd/manifest-schedule-lambda`
  itself: it needs no GipsyX and no mount.
  - Without a mount, `BaseDir` is a scratch directory under `/tmp`. Workspace
    discovery then finds nothing local, and the date's manifest, read through
    `Store`, is what makes a repeat resolve a no-op.
- **Outcomes:**
  - `ErrNotPublished`, `ErrUnreachable` or `ErrInProgress`: nothing is
    enqueued for that date, and the invocation fails, so EventBridge's retry
    or the next scheduled run picks it up;
  - any other error: the invocation fails and alerts.
- **Backfills** (`n_days`) take the same path. The Lambda timeout bounds how
  many dates one invocation resolves; the deploy documents that limit.
- **Host health** is not persisted in the Lambda (`HealthFile: ""`).
- **Local path.** `cmd/run-manifest` sets only `BaseDir`, a local directory,
  so `Store` defaults to `file://<BaseDir>`. It calls `Resolve` before it
  processes.

### R6. Processing jobs

- **Products come from Lookup.** `GipsyX.GetCachedProducts(date, quality)`
  becomes `Client.Lookup(FetchSet("gipsyx-<quality>"), date, ...)` against
  `PRODUCT_ROOT`, the read-only S3 Files mount.
- **gd2e reads the mirror directly.** gd2e is invoked with
  `-GNSSproducts $PRODUCT_ROOT/GIPSYX_GNSS_Products/<TTT>` instead of
  `-orbClkDir`.
- **Removed:**
  - the `fetchGNSSproducts.py` call;
  - the product lock file, staging directory and singleflight;
  - `PRODUCT_CACHE_DIR`.
- **Errors:**
  - `ErrNotResolved` or `ErrIncomplete`: leave the message, so it is
    redelivered after the visibility timeout and lands in the DLQ after three
    receives;
  - any other error: the job fails.
- **Infrastructure:**
  - the job processor task definition mounts the S3 Files root read-only, and
    its role can only read the prefix;
  - the schedule Lambda's role has `GetObject`, `PutObject`, `DeleteObject`
    and `ListBucket` on the prefix.

## Testing

1. **Storage contract suite.** One suite covers the fetch sink, manifests and
   leases:
   - a written object is visible to the next read;
   - `IfNotExist` gives one lease winner;
   - a lease is taken over only after expiry;
   - a renewal after re-grant fails with `ErrLost`;
   - the manifest is never written before its items.

   It runs against `mem://` and `file://` in the default test run, and
   against real S3 only with `GNSSOMMELIER_LIVE_S3=1`.
2. **Lookup:**
   - no manifest gives `ErrNotResolved`;
   - a missing file or wrong size gives `ErrIncomplete`;
   - a hash mismatch with `VerifyHashes` gives `ErrIncomplete`;
   - a valid set returns its items under `BaseDir`;
   - no dial happens (the pool records no connection).
3. **Resolve.** These run in `synctest` bubbles with fake listers, following
   the existing `resolve` tests:
   - the manifest is written last: a failure injected between writes leaves
     no manifest;
   - a missing `.done` gives `ErrNotPublished`;
   - repeating Resolve on a complete date makes no listing;
   - a manifest whose file is gone is repaired by the next Resolve.
4. **S3 Files spike.** On a Fargate task with the mount, measure:
   - how long an object written through the S3 API takes to become visible
     to `stat` on the mount;
   - whether the mount caches a negative `stat`;
   - read throughput of a 20 MB `tdp.gz`.

   The results set Lookup's retry guidance in the harness. Correctness does
   not depend on them, because writes never go through the mount.
5. **Acceptance:** the five success criteria above. Criterion 4 runs in the
   harness's `Dockerfile.runmanifest` image.

## Out of scope

- **Ultra products.** JPL overwrites them hourly under the same names, so
  mirroring in place could mix two runs. Supporting them later means one
  immutable `-GNSSproducts` root per run, with the manifest naming the
  current run. `Resolve` for Ultra returns an unsupported-quality error.
- **Other engines (PRIDE).** The fetch-set mechanism carries them, and no
  engine-specific code is planned.
- **A conversion hook.** No engine needs one yet.
- **An HTTP service** in front of GNSSomellier.
- **Fetching inside processing jobs** on a Lookup miss.
- **Retention** and garbage collection of old product sets.
- **RINEX fetching.**
- **An S3 transport driver,** meaning a bucket as a remote source.
- **Multi-day `-GNSSproducts` windows** beyond what gd2e splices from days
  already present.

## Risks and open questions

- **Mount lag.** How quickly S3 Files reflects objects written through the
  API is unmeasured. Lag only delays readers (`ErrIncomplete`, retried); the
  spike (Testing 4) sizes the retry delay.
- **gpm-specs upstream.** The `JPL_GNSS` entries need review in gpm-specs. If
  that review is slow, they land in the vendored copy first, and
  `specs/SOURCE` records the divergence until upstream catches up.
- **Lambda duration.** A cold resolve of one date is six small files from one
  host. Backfills of many dates per
  invocation may need the Fargate task instead; R5 keeps that open by using
  the same `Client` call.
