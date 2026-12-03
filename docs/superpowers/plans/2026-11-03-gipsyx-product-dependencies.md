# GipsyX Product Dependencies Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** GNSSomellier-Go can resolve GipsyX's JPL product set for a date and quality into a blob store (S3, a local directory or memory), and look that set up read-only from a mounted path, through one public package.

**Architecture:** The existing fetch-set resolver does the work, with the following additions:
- new specs for JPL's native files, and two embedded fetch sets;
- workspace collections that can keep files gzipped;
- manifests whose item paths are relative to the root and whose size check is pluggable;
- a publish step that copies each completed file to a `gocloud.dev/blob` bucket before the manifest is written.

A new `internal/store` package provides the blob publisher, manifest store and leases. Leases are built on `IfNotExist` alone. `internal/client` gains `Resolve` and `Lookup`, and a new root package `gnssommelier` exposes them with classified errors.

**Tech Stack:** Go 1.25.9; `gocloud.dev` v0.47.0 (`blob`, `fileblob`, `memblob`, `s3blob`); the existing `testing/synctest` and goleak patterns.

**Spec:** `PRD/2026-11-03-gipsyx-product-dependencies.md`. This plan covers R1–R4 and Testing 1–3. R5 and R6 (gnss-ppp-processing) and Testing 4–5 (the S3 Files spike and acceptance) are a separate plan in that repo, once this one lands.

## Global Constraints

- Module `github.com/EarthScope/GNSSomellier-Go`; the toolchain stays at go1.25.9.
- `internal/archtest` must pass. Every new package gets a layer entry, and core packages stay free of network, lease and manifest imports.
- The only non-`internal` package added is the module root package `gnssommelier`.
- `specs/` files under `meta/`, `products/`, `centers/` and `local/` mirror gpm-specs. Every change there is also recorded in `specs/UPSTREAM-PENDING.md`, so the same edit can be proposed to gpm-specs. `specs/dependencies/` (originally `specs/sets/`) is GNSSomellier-owned, and `scripts/sync-specs.sh` must not touch it.
- JPL products are stored exactly as published: `YYYY-MM-DD.{meta,eo,pcm,pos,tdp,wlpb}.gz` (`fid`, with no `_nf`, `_nnr` or `_hr`), under `JPL_GNSS_Products/{TTT}/{YYYY}/`.
- Remote sources: Final is at `https://sideshow.jpl.nasa.gov/pub/JPL_GNSS_Products/Final/{YYYY}/`, and Rapid at `.../Rapid/{YYYY}/` with its `YYYY-MM-DD.done` marker.
- `manifest.Schema` becomes `2`. A schema-1 manifest is invalid, not an error.
- Error sentinels and their meanings are exactly as in PRD R3: `ErrNotPublished`, `ErrUnreachable`, `ErrInProgress`, `ErrNotResolved` and `ErrIncomplete`.
- The default test run never contacts a server or a real bucket. Live S3 runs only with `GNSSOMMELIER_LIVE_S3=<s3 url>`.
- `go test -race ./...`, `go vet ./...` and `gofmt -l .` are clean after every task.
- Commits end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. **The store is the workspace itself** (`Store` empty, so `file://<BaseDir>`). Publishing must not copy a file onto itself or truncate it. Test: `TestPublishIntoOwnRootIsANoOp` (Task 6).
2. **A resolver with an empty scratch `BaseDir`** (the Lambda) and a complete manifest already in the store must report `AlreadyComplete` with zero searches. Test: `TestResolveTrustsStoreManifest` (Task 7).
3. **An old, decompressed copy** (`2025-01-15.tdp` with a sidecar) left in a keep-compressed collection must not satisfy the `.gz` dependency, because gd2e opens the `.gz`. Test: `TestKeepCompressedIgnoresExpandedCopy` (Task 1).
4. **A Rapid day with all six files but no `.done`** must resolve as `Missing`, with no manifest written and nothing published. Test: `TestRapidWithoutDoneIsNotPublished` (Task 7).
5. **A Lookup against a manifest written for a different set digest** (the set was edited after resolving) must say `ErrNotResolved`, not `ErrIncomplete`, so the caller re-resolves instead of retrying forever. Test: `TestLookupStaleDigestIsNotResolved` (Task 7).

---

### Task 1: Collections that keep products compressed

**Files:**
- Modify: `internal/spec/local.go` (`Collection`)
- Modify: `internal/workspace/workspace.go` (`Root`, `Register`)
- Modify: `internal/fetch/fetch.go` (`fetch`)
- Test: `internal/fetch/fetch_test.go`, `internal/workspace/workspace_test.go`

**Interfaces:**
- Produces:
  - `spec.Collection.KeepCompressed bool` (yaml `keep_compressed`);
  - `func (r *workspace.Root) KeepsCompressed(productID string) bool`.

- [ ] **Step 1: Write the failing tests**

In `fetch_test.go`, using the existing fixtures for a served `.gz` file, register a root whose collection has `KeepCompressed: true`:
- `TestKeepCompressedKeepsArchive`:
  - `Outcome.Status == Downloaded`;
  - `Outcome.Path` ends in `.gz` and that file exists;
  - `Decompressed == false`;
  - no file exists with `.gz` trimmed;
  - `provenance.Verify(Outcome.Path)` returns `Verified`.
- `TestKeepCompressedIgnoresExpandedCopy`:
  - pre-create `<dir>/2025-01-15.tdp` plus a valid sidecar;
  - fetch `2025-01-15.tdp.gz`;
  - `Outcome.Status == Downloaded` and `Outcome.Path` ends in `.tdp.gz`.

In `workspace_test.go`, add `TestKeepsCompressed`: true for a product in a `keep_compressed: true` collection, false for one in a plain collection, and false for an unknown product.

- [ ] **Step 2: Run them and confirm they fail**

Run: `go test ./internal/fetch/ ./internal/workspace/ -run 'KeepCompressed|KeepsCompressed' -v`
Expected: build failure (`KeepCompressed` undefined).

- [ ] **Step 3: Implement**
  - Add the field to `Collection`.
  - `Register` records a `keepGz map[string]bool` per product.
  - In `fetch.fetch`, when `root.KeepsCompressed(r.Product)`:
    - skip the "already expanded" shortcut;
    - skip `decompress`;
    - return the verified archive as `Path`.

- [ ] **Step 4: Run them and confirm they pass**

Run: `go test -race ./internal/fetch/ ./internal/workspace/`
Expected: PASS, including every existing test.

- [ ] **Step 5: Commit**: "Let a workspace collection keep products compressed".

---

### Task 2: JPL native product specs

**Files:**
- Modify:
  - `specs/meta/meta_spec.yaml` (add field `GNSSEXT`);
  - `specs/products/format_spec.yaml` (add format `JPL_GNSS_PRODUCTS`);
  - `specs/products/product_spec.yaml` (add `JPL_GNSS`, `JPL_GNSS_DONE`);
  - `specs/centers/jpl_config.yaml` (four offerings);
  - `specs/local/local_config.yaml` (collection `jpl_gnss`).
- Create: `specs/UPSTREAM-PENDING.md`
- Test: `internal/plan/jpl_gnss_test.go`

**Interfaces:**
- Produces: the product IDs `JPL_GNSS` and `JPL_GNSS_DONE`. `JPL_GNSS` carries the field `GNSSEXT`, with values `meta|eo|pcm|pos|tdp|wlpb`. Both products are bound by `TTT` (`FIN` or `RAP`) through their offerings.

Spec content, with the values pinned:
- **`GNSSEXT`:** pattern `(meta|eo|pcm|pos|tdp|wlpb)`, description "JPL GipsyX product file type".
- **Format `JPL_GNSS_PRODUCTS` version `"1"`:**
  - variant `default`: params `YYYY`, `MONTH`, `DAY`, `GNSSEXT`; filename `{YYYY}-{MONTH}-{DAY}.{GNSSEXT}.gz`;
  - variant `done`: params `YYYY`, `MONTH`, `DAY`; filename `{YYYY}-{MONTH}-{DAY}.done`.
- **Products:** `JPL_GNSS` uses the `default` variant, and `JPL_GNSS_DONE` uses the `done` variant.
- **Offerings on `jpl_sideshow`:**
  - `jpl_gnss_final`: `JPL_GNSS`, `{TTT: FIN}`, directory `pub/JPL_GNSS_Products/Final/{YYYY}/`;
  - `jpl_gnss_rapid`: `JPL_GNSS`, `{TTT: RAP}`, directory `pub/JPL_GNSS_Products/Rapid/{YYYY}/`;
  - `jpl_gnss_rapid_done`: `JPL_GNSS_DONE`, `{TTT: RAP}`, directory as for Rapid.
- **Local collection `jpl_gnss`:** directory `JPL_GNSS_Products/{TTT}/{YYYY}`, `temporal: daily`, `keep_compressed: true`, items `JPL_GNSS` and `JPL_GNSS_DONE`.

- [ ] **Step 1: Write the failing test**

Write `TestPlanJPLGNSS` against the real bundled specs (pattern: the existing plan tests). For 2025-01-15:
- **Final:** `Where{TTT:[FIN], GNSSEXT:[tdp]}` gives one remote target, with dir `pub/JPL_GNSS_Products/Final/2025/`, whose matcher:
  - matches `2025-01-15.tdp.gz`;
  - does not match `2025-01-15_nf.tdp.gz`, `2025-01-15_hr.tdp.gz` or `2025-01-14.tdp.gz`.
- **Rapid:** `TTT:[RAP]` gives dir `pub/JPL_GNSS_Products/Rapid/2025/`.
- **Done marker:** `JPL_GNSS_DONE` with `TTT:[RAP]` matches `2025-01-15.done`.
- **Workspace:** a registered root gives `Root.Dir("JPL_GNSS", values)` equal to `JPL_GNSS_Products/FIN/2025`, and `KeepsCompressed("JPL_GNSS")` is true.

- [ ] **Step 2: Run it and confirm it fails**

Run: `go test ./internal/plan/ -run TestPlanJPLGNSS -v`
Expected: FAIL (unknown product `JPL_GNSS`).

- [ ] **Step 3: Add the spec entries above, and write `specs/UPSTREAM-PENDING.md`**

The file lists each changed file and its added keys, and records the gpm-specs commit in `specs/SOURCE` as the base.

- [ ] **Step 4: Run the tests and the catalog command**

Run: `go test -race ./internal/... && go run ./cmd/gnssommelier catalog`
Expected: PASS, and the catalog output lists `JPL_GNSS` and `JPL_GNSS_DONE` under JPL.

- [ ] **Step 5: Add a live check behind the existing gate**

Add `TestLiveJPLGNSSFinal` in `internal/transport/live_test.go`, gated on `GNSSOMMELIER_LIVE`. It lists Final/2025 and asserts that `2025-01-15.tdp.gz` is present.

Run: `GNSSOMMELIER_LIVE=1 go test -run TestLiveJPLGNSSFinal -v ./internal/transport/`
Expected: PASS.

- [ ] **Step 6: Commit**: "Add JPL native GipsyX products to the specs".

---

### Task 3: Embedded GipsyX fetch sets

**Files:**
- Create: `specs/sets/gipsyx-final.yaml`, `specs/sets/gipsyx-rapid.yaml`
- Modify:
  - `specs/embed.go` (also embed `sets/*.yaml`; document that `sets/` is GNSSomellier-owned);
  - `internal/resolve/types.go` (add `LoadSetFS`).
- Test: `internal/resolve/sets_test.go`

**Interfaces:**
- Produces: `func LoadSetFS(fsys fs.FS, path string) (*Set, error)`. It computes the same digest as `LoadSet` for identical bytes, and `LoadSet` delegates to it.

Set content:
- `name: gipsyx-final`, `package: GIPSYX`, `task: PPP`, no preferences, and six dependencies, each `spec: JPL_GNSS` with `constraints: {TTT: FIN, GNSSEXT: <ext>}`. The order is `meta, eo, pcm, pos, tdp, wlpb`.
- `gipsyx-rapid`: the same with `TTT: RAP`, plus a seventh dependency, `spec: JPL_GNSS_DONE` with `constraints: {TTT: RAP}`.

- [ ] **Step 1: Write the failing tests**
  - `TestEmbeddedGipsyXSets`:
    - loads both sets from `specs.FS`;
    - final has 6 dependencies, all `TTT=FIN`, and the `GNSSEXT` values match the order above;
    - rapid has 7, and the last one is `JPL_GNSS_DONE`;
    - both digests have the prefix `sha256:`.
  - `TestLoadSetFSMatchesLoadSet`: the same bytes from disk and from an FS give equal digests.

- [ ] **Step 2: Run them and confirm they fail**

Run: `go test ./internal/resolve/ -run 'Embedded|LoadSetFS' -v`
Expected: build failure.

- [ ] **Step 3: Implement `LoadSetFS` and the files, and add `sets/*.yaml` to the `//go:embed` line**

- [ ] **Step 4: Run them and confirm they pass**

Run: `go test -race ./internal/resolve/ ./specs/...`
Expected: PASS.

- [ ] **Step 5: Commit**: "Embed GipsyX fetch sets".

---

### Task 4: Manifest schema 2 (relative paths, pluggable sizes)

**Files:**
- Modify:
  - `internal/manifest/manifest.go`;
  - `internal/resolve/resolve.go` (`Config`, `runDate`);
  - `cmd/gnssommelier/mirror.go` (pass `Root`).
- Test: `internal/manifest/manifest_test.go` (create), `internal/resolve/resolve_test.go`

**Interfaces:**
- Produces:
  - `const Schema = 2`;
  - `type SizeFunc func(rel string) (int64, error)`, which returns an error wrapping `fs.ErrNotExist` for a missing file;
  - `func OSSize(root string) SizeFunc`;
  - `func (m *Manifest) Valid(digest string, size SizeFunc) (bool, string)`;
  - `manifest.Item.Path`, now relative to the workspace root, with `/` separators;
  - `resolve.Config.Root string`: the sink root's base. It is required and checked in `New`.
  - `resolve.Config.Sizes manifest.SizeFunc`, defaulting to `manifest.OSSize(Root)`.

- [ ] **Step 1: Write the failing tests**

In `manifest_test.go`:
- `TestValidUsesSizeFunc`: a fake `SizeFunc` returning the right size gives valid; the wrong size gives invalid, with a reason naming the product.
- `TestSchemaOneIsInvalid`: `Schema: 1` gives `(false, reason)`.

In `resolve_test.go`:
- `TestManifestPathsAreRelative`: after a run, the loaded manifest's `Items[0].Path` has no leading `/`, and `filepath.Join(Root, Path)` exists.
- Update `TestDeletedFileInvalidatesManifest` if needed so it still deletes the absolute `ItemResult.Path`. `ItemResult.Path` stays absolute.

- [ ] **Step 2: Run them and confirm they fail**

Run: `go test ./internal/manifest/ ./internal/resolve/ -v -run 'SizeFunc|SchemaOne|Relative'`
Expected: FAIL.

- [ ] **Step 3: Implement**
  - `runDate` relativises each item path with `filepath.Rel(cfg.Root, path)` plus `filepath.ToSlash`. A path outside `Root` makes the date `Failed` with the message "item outside workspace root".
  - `runDate` calls `m.Valid(set.Digest, cfg.Sizes)`.
  - `mirror.go` passes `Root: root.Base`.
  - The test harness's `resolver` helper passes `Root` set to its workspace
    directory.

- [ ] **Step 4: Run them and confirm they pass**

Run: `go test -race ./internal/... ./cmd/...`
Expected: PASS.

- [ ] **Step 5: Commit**: "Store manifest paths relative to the workspace root".

---

### Task 5: A publish step before the manifest

**Files:**
- Modify: `internal/resolve/resolve.go`
- Test: `internal/resolve/resolve_test.go`

**Interfaces:**
- Produces: `resolve.Config.Publish func(ctx context.Context, rel string) error`. It is optional, and nil means no publish. It is called once per manifest item, after every item has resolved and before `Manifests.Save`.

- [ ] **Step 1: Write the failing tests**
  - `TestPublishBeforeManifest`:
    - a `Publish` that records `rel` values, and a `Manifests` fake that records when `Save` happens;
    - every item's relative path was published before `Save`;
    - the count equals the number of items.
  - `TestPublishFailureWritesNoManifest`:
    - `Publish` returns an error for the second item;
    - the date status is `Failed`;
    - `Err` wraps the error;
    - `Manifests.Load` returns nil.

- [ ] **Step 2: Run them and confirm they fail**

Run: `go test ./internal/resolve/ -run Publish -v`
Expected: FAIL.

- [ ] **Step 3: Implement in `runDate`, between building `m` and `Save`; publish sequentially in item order**

- [ ] **Step 4: Run them and confirm they pass**

Run: `go test -race ./internal/resolve/`
Expected: PASS.

- [ ] **Step 5: Commit**: "Publish resolved items before recording a date".

---

### Task 6: `internal/store`, a blob-backed write root

**Files:**
- Create:
  - `internal/store/store.go` (`Open`, `Publish`, `Sizes`, `Close`);
  - `internal/store/manifests.go`;
  - `internal/store/leases.go`.
- Test: `internal/store/store_test.go`, `internal/store/leases_test.go`
- Modify:
  - `go.mod` (`gocloud.dev v0.47.0`);
  - `internal/archtest/arch_test.go` (`"internal/store": 3`);
  - `PRD/2026-11-03-gipsyx-product-dependencies.md` (R4 lease bullet and the `If-Match` risk; see Step 5).

**Interfaces:**
- Consumes: `manifest.Manifest`, `manifest.SizeFunc`, `lease.Store`, `lease.Lease`, `lease.ErrHeld`, `lease.ErrLost` and `provenance.SidecarPath`.
- Produces:
  - `func Open(ctx context.Context, url, baseDir string) (*Store, error)`:
    - an empty `url` means `file://<baseDir>`;
    - `file://` URLs get `?metadata=skip&create_dir=true` added, so no `.attrs` files appear beside products.
  - `func (s *Store) Publish(ctx context.Context, rel string) error`:
    - uploads `baseDir/rel`, then its sidecar if one exists;
    - skips any object whose stored size already equals the local size.
  - `func (s *Store) Sizes(ctx context.Context) manifest.SizeFunc`: backed by `blob.Attributes`. A missing object gives an error wrapping `fs.ErrNotExist`.
  - `func (s *Store) Manifests() *Manifests`, where `*Manifests` has `Load(set string, date time.Time) (*manifest.Manifest, error)` and `Save(set string, date time.Time, m *manifest.Manifest) error`. The key is `manifests/<set>/<YYYY>/<DDD>.json`, the same path `manifest.Dir` uses, so mount readers find it.
  - `func (s *Store) Leases() lease.Store`.
  - `func (s *Store) Close() error`.

**Lease algorithm.** It uses only `IfNotExist`, verified on mem, file and s3. One object per generation, `leases/<key>/<gen %012d>.json`, holding `{owner, token, expires}`.
- **Acquire:**
  1. List the prefix and read the highest generation.
  2. If it is live and its token belongs to another grant, return `ErrHeld`.
  3. Otherwise write generation+1 with a new token, using `IfNotExist`.
  4. If that write fails with `FailedPrecondition`, return `ErrHeld`.
- **Renew:** write generation+1 with the same token and a new expiry, using `IfNotExist`. If the write fails with `FailedPrecondition`, return `ErrLost`. On success, delete generation−1, best effort.
- **Release:** write generation+1 with `expires = now`, using `IfNotExist`. If that fails with `FailedPrecondition`, the lease was already lost, and the call returns nil.

- [ ] **Step 1: Write the failing tests**

Table-driven over `mem://` and `file://<t.TempDir()>`, plus `os.Getenv("GNSSOMMELIER_LIVE_S3")` when that is set:
- **`TestPublishUploadsFileAndSidecar`:** both objects exist with the local sizes, and the file object is written before the sidecar, as recorded by a wrapping bucket in the mem case.
- **`TestPublishIntoOwnRootIsANoOp`:**
  - `Open(ctx, "", base)`, and publish a file already under `base`;
  - the file's bytes and mtime are unchanged;
  - no `.attrs` file appears.
- **`TestSizesMissingIsNotExist`:** `errors.Is(err, fs.ErrNotExist)`.
- **`TestManifestsRoundTripAndPath`:** `Save` then `Load` gives an equal manifest. For `file://`, `manifest.NewDir(base).Load` reads the same manifest.
- **`TestLeaseSingleWinner`:** 8 goroutines `Acquire` the same key; exactly one succeeds, and the rest get `ErrHeld`.
- **`TestLeaseTakeoverAfterExpiry`:**
  - A acquires with a 1 s TTL;
  - inside synctest, after 2 s, B acquires successfully;
  - A's `Renew` then returns `ErrLost`.
- **`TestLeaseReleaseFreesKey`:** after A's `Release`, B's `Acquire` succeeds immediately.

- [ ] **Step 2: Run them and confirm they fail**

Run: `go test ./internal/store/ -v`
Expected: build failure.

- [ ] **Step 3: Implement**

Use `blob.OpenBucket` with the driver imports `fileblob`, `memblob` and `s3blob`. Check precondition failures with `gcerrors.Code(err) == gcerrors.FailedPrecondition`.

- [ ] **Step 4: Run the tests and the layering check**

Run: `go test -race ./internal/store/ ./internal/archtest/`
Expected: PASS.

- [ ] **Step 5: Update the PRD to match**

In R4:
- The lease bullet becomes: "leases are generation objects written with `IfNotExist` only; no `If-Match` is needed".
- Adapter 1 becomes "a publish step: once a date has resolved, each item and its sidecar are uploaded from the local workspace before the manifest is saved".

In Risks, remove the "`If-Match` through gocloud" item.

- [ ] **Step 6: Commit**: "Add a blob-backed store for publishing, manifests and leases".

---

### Task 7: `Client.Resolve` and `Client.Lookup`

**Files:**
- Modify: `internal/client/client.go`
- Create: `internal/client/products.go`
- Test: `internal/client/products_test.go`

**Interfaces:**
- Consumes:
  - `store.Open` and its methods (Task 6);
  - `resolve.Config.Root`, `Sizes` and `Publish` (Tasks 4–5);
  - `resolve.LoadSetFS` (Task 3).
- Produces:
  - `client.Config.Store string`;
  - `func (c *Client) Resolve(ctx context.Context, set *resolve.Set, date time.Time) (resolve.DateResult, error)`:
    - runs a `resolve.Resolver` with `BlockDays: 1` over `[date, date]`, so concurrent single-date callers never hold each other's dates;
    - wires `Sink` to the client's alias, `Root` to `BaseDir`, `Leases`, `Manifests`, `Publish` and `Sizes` from the store, `References` and `Owner` (hostname plus PID);
    - the error is non-nil only for wiring failures; the date's outcome is in `DateResult.Status`.
  - `func (c *Client) Lookup(set *resolve.Set, date time.Time, opts LookupOptions) ([]manifest.Item, error)`:
    - loads the manifest with `manifest.NewDir(BaseDir)`;
    - nil manifest, or `SetDigest != set.Digest`: return `ErrNotResolved`;
    - `Valid(digest, manifest.OSSize(BaseDir))` false: return `ErrIncomplete` (wrapping the reason);
    - with `VerifyHashes`, any `provenance.Verify` that is not `Verified`: return `ErrIncomplete`;
    - otherwise return the items, with `Path` rewritten to the absolute path under `BaseDir`.
  - `type LookupOptions struct{ VerifyHashes bool }`.
  - `var ErrNotResolved, ErrIncomplete = errors.New("product set not resolved"), errors.New("product set incomplete")`.
  - `func (c *Client) Close()` also closes the store.

Fixtures:
- **Remote:** a `t.TempDir()` laid out as `pub/JPL_GNSS_Products/{Final,Rapid}/2025/` and holding JPL-named `.gz` files (small valid gzip payloads).
- **Specs:** copy `specs.FS` into a temporary spec directory, rewrite `jpl_sideshow`'s `hostname` to that directory and its `protocol` to `file`, and pass it as `Config.SpecDir`.
- **Roots:** a separate `t.TempDir()` for each of `BaseDir` and `Store`.

- [ ] **Step 1: Write the failing tests**
  - **`TestResolveThenLookup`:**
    - with `Store` set to `file://<storeDir>`, `Resolve(gipsyx-final, 2025-01-15)` returns status `Complete`;
    - `storeDir/JPL_GNSS_Products/FIN/2025/2025-01-15.tdp.gz` exists, with its sidecar;
    - `storeDir/manifests/gipsyx-final/2025/015.json` exists;
    - a second `Client` with `BaseDir: storeDir` and no store gets 6 items from `Lookup`, all ending in `.gz`.
  - **`TestResolveTrustsStoreManifest`:**
    - resolve once;
    - build a new client with a fresh empty `BaseDir` and the same `Store`;
    - `Resolve` returns `AlreadyComplete`, and the remote directory listing count does not change.
  - **`TestRapidWithoutDoneIsNotPublished`:**
    - the remote has the six Rapid files and no `.done`;
    - the status is `Missing`;
    - no manifest exists in the store;
    - nothing under `JPL_GNSS_Products` exists in the store.
  - **`TestLookupMissingIsNotResolved`:** `errors.Is(err, ErrNotResolved)`.
  - **`TestLookupTruncatedIsIncomplete`:** after resolving, truncate the `tdp.gz` in the read root; `errors.Is(err, ErrIncomplete)`.
  - **`TestLookupVerifyHashes`:** after resolving, overwrite the `tdp.gz` with the same number of different bytes:
    - without `VerifyHashes`, Lookup succeeds;
    - with `VerifyHashes`, it returns `ErrIncomplete`.
  - **`TestLookupStaleDigestIsNotResolved`:** after resolving, call Lookup with a copy of the set whose `Digest` is `sha256:edited`; it returns `ErrNotResolved`.
  - **`TestLookupDoesNotDial`:** after `Lookup`, the client pool's stats report zero dials.

- [ ] **Step 2: Run them and confirm they fail**

Run: `go test ./internal/client/ -run 'Resolve|Lookup|Rapid' -v`
Expected: build failure.

- [ ] **Step 3: Implement `products.go`; `New` opens the store from `Config.Store` and `BaseDir`**

- [ ] **Step 4: Run them and confirm they pass**

Run: `go test -race ./internal/client/ ./internal/archtest/`
Expected: PASS.

- [ ] **Step 5: Commit**: "Add Client.Resolve and Client.Lookup over a blob store".

---

### Task 8: Public package `gnssommelier`

**Files:**
- Create: `gnssommelier.go`, `errors.go` (both at the module root, package `gnssommelier`)
- Test: `gnssommelier_test.go`, `example_test.go`
- Modify:
  - `internal/archtest/arch_test.go` (the root package at layer 6);
  - `README.md`: the Layout table gains the root package and `internal/store`; a short "Library use" section; the dependency list gains `gocloud.dev`; "Not implemented" drops object-store workspaces.
  - `docs/go-migration.md`: the "what is not built" entry for S3 workspaces.

**Interfaces:**
- Consumes: `client.New`, `Resolve`, `Lookup`, `LookupOptions`, `ErrNotResolved`, `ErrIncomplete`; `resolve.LoadSetFS`; `specs.FS`.
- Produces:
  - `type Config = client.Config`, `type Set = resolve.Set`, `type Item = manifest.Item` and `type LookupOptions = client.LookupOptions`;
  - `type Client struct{ c *client.Client }`, with:
    - `func New(cfg Config) (*Client, error)`;
    - `func (c *Client) Resolve(ctx context.Context, set *Set, date time.Time) error`;
    - `func (c *Client) Lookup(set *Set, date time.Time, opts LookupOptions) ([]Item, error)`;
    - `func (c *Client) Close() error`.
  - `func FetchSet(name string) (*Set, error)`:
    - loads `sets/<name>.yaml` from `specs.FS`;
    - an unknown name returns an error wrapping `ErrUnknownSet`, and that is how `gipsyx-ultra` is refused.
  - Sentinels: `ErrNotPublished`, `ErrUnreachable`, `ErrInProgress`, `ErrNotResolved` (`= client.ErrNotResolved`), `ErrIncomplete` (`= client.ErrIncomplete`) and `ErrUnknownSet`.

**`Resolve` classification**, by `DateResult.Status`. Each error wraps the sentinel and the first failing item's error.

| Status | Result |
|---|---|
| `Complete`, `AlreadyComplete` | nil |
| `Missing` | `ErrNotPublished` |
| `Unreachable`, `Failed` | `ErrUnreachable` |
| `Held` | `ErrInProgress` |
| `Cancelled` | `context.Cause` |
| anything else | an unwrapped error naming the status |

- [ ] **Step 1: Write the failing tests**
  - `TestClassify`: table over every `resolve.Status`, giving `errors.Is` with the sentinel above. `Missing` with an item error keeps that error reachable through `errors.Is`.
  - `TestFetchSetUnknown`: `FetchSet("gipsyx-ultra")` gives `errors.Is(err, ErrUnknownSet)`.
  - `TestFetchSetFinal`: 6 dependencies.
  - `Example`: shows `New` with `Config{BaseDir: "/mnt/products", Store: "s3://bucket/prefix"}`, then `Lookup`. It has no `// Output:` line, so it compiles but does not run.

- [ ] **Step 2: Run them and confirm they fail**

Run: `go test . -v`
Expected: build failure.

- [ ] **Step 3: Implement both files, and update the archtest, README and go-migration.md**

- [ ] **Step 4: Run the full verification**

Run: `go test -race ./... && go vet ./... && gofmt -l .`
Expected: all PASS, with no files listed.

- [ ] **Step 5: Commit**: "Expose Resolve and Lookup through the public gnssommelier package".

---

## Follow-on (separate plan, in gnss-ppp-processing)

R5 and R6, Testing 4 (the S3 Files spike) and Testing 5 (acceptance), once this plan's branch is available to that module:
- the schedule Lambda resolves before it enqueues;
- `GetCachedProducts` becomes `Lookup`, and gd2e gets `-GNSSproducts`;
- the CDK mount and IAM changes.
