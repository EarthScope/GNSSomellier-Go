# Go Port Import and Mirror-Ordered Discovery Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move the Go port of gnss-product-management into this repo as a standalone, self-contained module with CI. Then change discovery so that mirrors of the same file are tried one at a time, with hedging and persisted host health.

**Architecture:** Part A brings over the `go/` tree from GNSS-PPP-ETL, keeping its history, and moves it to this repo's root. It vendors the gpm-specs YAML and embeds it in the binary with `go:embed`, and adds GitHub Actions. Part B regroups planned targets into *copy sets* (same product, same filename matcher), walks each set in priority order, and hedges slow copies. A new `internal/health` store keeps host outcomes between runs.

**Tech Stack:** Go 1.25 (toolchain go1.25.9), `gopkg.in/yaml.v3`, `golang.org/x/sync`, `github.com/jlaffaye/ftp`, `go.uber.org/goleak`, `testing/synctest`, GitHub Actions.

**Spec:**
- Part A: `docs/go-migration.md` (imported in Task 1), sections "Design of the Go sketch" and "What is not built".
- Part B: `docs/superpowers/specs/2026-11-02-mirror-ordered-discovery.md`.

**Source:** `/Users/franklyndunbar/Project/GNSS-PPP-ETL/.claude/worktrees/elated-gauss-abc98d`, branch `claude/migrate-code-golang-2548cc` at `a9e685b`. Below this is called `$SRC`.

## Global Constraints

- Go module path: `github.com/EarthScope/GNSSomellier-Go`. It matches the GitHub repo so `go install github.com/EarthScope/GNSSomellier-Go/cmd/gnssommelier@latest` works. The binary and command name stay `gnssommelier`.
- `go.mod` keeps `go 1.25.0` and `toolchain go1.25.9`. The local `go` is 1.23.3, so commands rely on `GOTOOLCHAIN=auto` (the default) downloading 1.25.9.
- Every package must have a rank in `internal/archtest/arch_test.go` `layer`. Core packages must not import `net`, `transport`, `lease`, `manifest`, and now `health`.
- `go test -race ./...` must pass with **no** network access and **no** `GNSSOMMELIER_SPECS` set.
- Concurrency tests run inside `testing/synctest` bubbles and check for leaks with `goleak`, as the existing `transport`, `flight`, `resolve` and `app` tests do.
- Comments explain *why*, at the density of the surrounding code (see `internal/discover/discover.go`).
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. **Cancellation during a hedge.** A caller that cancels while a hedged listing is in flight must get `ctx.Err()` back, and no goroutine may outlive `Search`. The test is in Task 5.
2. **Bad health file.** A corrupt, unreadable or unwritable health file (read-only cache dir, garbage JSON) must leave the run working and behave like an empty store. The test is in Task 6.
3. **Two `mirror` tasks closing at once.** Both write the same health file. The file must always parse afterwards, with no torn writes. The test is in Task 6.
4. **Every copy marked down.** Down hosts are still tried, in order, and a result is still found. The test is in Task 7.
5. **Unbound field across mirrors.** The first matching mirror's files win, even if a later mirror holds a better-ranked variant. This is the agreed trade-off, and the test pins it so a later change has to be deliberate. The test is in Task 4.

---

## Part A — Bring the port over

### Task 1: Import `go/` with history and make it the module root

**Files:**
- Create (via merge): everything under `$SRC/go/` lands at the repo root (`cmd/`, `internal/`, `go.mod`, `go.sum`, `README.md`)
- Create: `docs/go-migration.md` (copy of `$SRC/docs/go-migration.md`)
- Create: `examples/ppp-core.yaml` (copy of `$SRC/bench/sets/ppp-core.yaml`)
- Modify: `go.mod` (module path), every `.go` import of the old path, `internal/archtest/arch_test.go` (`const module`)
- Modify: `README.md` (conflict: take the Go README; fix links), `.gitignore` (append `/gnssommelier`)

**Interfaces:**
- Produces: module `github.com/EarthScope/GNSSomellier-Go` with the package layout listed in the Go README's "Layout" section.

- [ ] **Step 1: Split the `go/` history in a scratch clone (never in `$SRC` itself)**

```bash
S=/private/tmp/claude-501/-Users-franklyndunbar-Project-GNSSomellier-Go/6ba4e7d6-d66e-4e1f-a06c-5f1d53624cf1/scratchpad
git clone --no-local --branch claude/migrate-code-golang-2548cc "$SRC" "$S/etl"
git -C "$S/etl" subtree split --prefix=go -b go-only
git -C "$S/etl" log --oneline go-only
```
Expected: 6 commits ending at "Benchmark Go against Python dependency resolution" (or the subset that touched `go/`), with `go.mod` at the root of `go-only`.

- [ ] **Step 2: Merge it into this repo on a feature branch**

```bash
git switch -c go-port-import
git fetch "$S/etl" go-only
git merge --allow-unrelated-histories FETCH_HEAD
```
Expected: one conflict, in `README.md`. Resolve it by keeping the Go README. Change its two `../docs/go-migration.md` links to `docs/go-migration.md`. Replace the "Specifications" section with a one-line placeholder that Task 2 fills in. Append `/gnssommelier` to `.gitignore`. Commit the merge.

- [ ] **Step 3: Rename the module**

Replace `github.com/EarthScope/gnssommelier` with `github.com/EarthScope/GNSSomellier-Go` in `go.mod`, in every `*.go` file, and in `const module` in `internal/archtest/arch_test.go`. Then run `gofmt -l .`. Expected: no output.

- [ ] **Step 4: Copy the design doc and the benchmark fetch set**

Copy `$SRC/docs/go-migration.md` to `docs/go-migration.md`, unchanged apart from one line under its title:
`> Imported from GNSS-PPP-ETL @ a9e685b. Paths under go/ are now at the repo root.`
Copy `$SRC/bench/sets/ppp-core.yaml` to `examples/ppp-core.yaml`.

- [ ] **Step 5: Verify build and tests against the external specs**

Run:
```bash
go build ./... && GNSSOMMELIER_SPECS=$SRC/packages/gpm-specs/src/gpm_specs/configs go test -race ./...
```
Expected: every package `ok`. The spec-backed tests still need the env var at this point; Task 2 removes that need.

- [ ] **Step 6: Commit**

```bash
git add -A && git commit -m "Rename module to github.com/EarthScope/GNSSomellier-Go; import design doc and PPP fetch set"
```

---

### Task 2: Vendor and embed the specs

**Files:**
- Create: `specs/embed.go`, `specs/meta/meta_spec.yaml`, `specs/products/{format_spec,product_spec}.yaml`, `specs/centers/*.yaml` (16 files), `specs/local/local_config.yaml`, `specs/SOURCE`
- Create: `scripts/sync-specs.sh`
- Modify: `internal/spec/spec.go` (loaders read from `fs.FS`), `internal/bundle/bundle.go` (rewrite), `internal/app/app.go:56-72`, `cmd/gnssommelier/main.go:556`, `internal/archtest/arch_test.go` (layer for `specs`)
- Test: `internal/bundle/bundle_test.go` (new)

**Interfaces:**
- Consumes: `spec.LoadDependencies(path string)` stays path-based (fetch sets are user files).
- Produces:
  - `package specs`: `var FS embed.FS` holding `meta/`, `products/`, `centers/`, `local/`.
  - `spec.LoadParams(fsys fs.FS, name string) (*ParamSpec, error)`. The same `(fsys fs.FS, name string)` change applies to `LoadFormats`, `LoadProducts`, `LoadCenter` and `LoadLocal`, and `LoadCenterDir(fsys fs.FS, dir string)` / `LoadLocalDir(fsys fs.FS, dir string)` use `fs.Glob`. `Source` fields keep the name as given.
  - `bundle.EnvVar = "GNSSOMMELIER_SPECS"` (unchanged).
  - `bundle.LoadFS(fsys fs.FS, root string) (*Specs, error)`. `root` is a display string stored in `Specs.Root`.
  - `bundle.LoadDir(dir string) (*Specs, error)` is `LoadFS(os.DirFS(dir), dir)` with a "missing meta/meta_spec.yaml"-style error.
  - `bundle.Load() (*Specs, error)` uses `$GNSSOMMELIER_SPECS` via `LoadDir` when set, and otherwise `LoadFS(specs.FS, "embedded")`.
  - `bundle.Catalog() (*catalog.Catalog, *Specs, error)` (unchanged signature).
  - `type Specs struct { Root string; Params …; Formats …; Products …; Centers …; Local … }`. The `Paths` type, `Find` and `FindIn` are deleted, as is the walk-up search, because `packages/` does not exist here.
  - `app.Config.SpecDir` now calls `bundle.LoadDir`. `Client.SpecDir()` returns `specs.Root`.

- [ ] **Step 1: Write `scripts/sync-specs.sh` and run it**

`scripts/sync-specs.sh <gpm-specs-configs-dir>` replaces the `*.yaml` files in `specs/{meta,products,centers,local}` with those from the given dir. It skips `README.md`, `__init__.py` and `query/`. It then writes `specs/SOURCE` with the source's `git -C <dir> rev-parse HEAD` and its remote URL. Run it with `$SRC/packages/gpm-specs/src/gpm_specs/configs`.
Expected: `ls specs/centers | wc -l` prints `16`, and `specs/SOURCE` names `a9e685b…`.

- [ ] **Step 2: Write the failing tests in `internal/bundle/bundle_test.go`**

```go
func TestLoadUsesEmbeddedSpecs(t *testing.T) {
	t.Setenv(bundle.EnvVar, "")
	t.Chdir(t.TempDir()) // nothing to find by walking up
	s, err := bundle.Load()
	if err != nil { t.Fatal(err) }
	if s.Root != "embedded" { t.Errorf("Root = %q, want embedded", s.Root) }
	if len(s.Centers) != 16 { t.Errorf("centers = %d, want 16", len(s.Centers)) }
	if len(s.Local) != 1 { t.Errorf("local specs = %d, want 1", len(s.Local)) }
}

func TestEnvVarOverridesEmbedded(t *testing.T) {
	dir := t.TempDir() // copy specs.FS into dir, then delete centers/kasi_config.yaml
	// …copy via fs.WalkDir(specs.FS, ".", …)…
	t.Setenv(bundle.EnvVar, dir)
	s, err := bundle.Load()
	if err != nil { t.Fatal(err) }
	if s.Root != dir || len(s.Centers) != 15 { t.Errorf("Root=%q centers=%d, want %q 15", s.Root, len(s.Centers), dir) }
}

func TestEnvVarPointingNowhereNamesTheVariable(t *testing.T) {
	t.Setenv(bundle.EnvVar, filepath.Join(t.TempDir(), "absent"))
	_, err := bundle.Load()
	if err == nil || !strings.Contains(err.Error(), bundle.EnvVar) { t.Fatalf("err = %v, want mention of %s", err, bundle.EnvVar) }
}
```

- [ ] **Step 3: Run them to verify they fail**

Run: `go test ./internal/bundle/`
Expected: compile failure (`s.Root` undefined, `specs` package missing).

- [ ] **Step 4: Implement `specs/embed.go`, the `fs.FS` loaders and the new `bundle` API**

`specs/embed.go`: `//go:embed meta/*.yaml products/*.yaml centers/*.yaml local/*.yaml`. Its package comment says the files are a vendored copy of gpm-specs, refreshed only by `scripts/sync-specs.sh`, with provenance in `SOURCE`. In `spec.go`, `readYAML` becomes `readYAMLFS(fsys, name)`. `LoadDependencies` reads through `os.DirFS(filepath.Dir(path))`. Add `"specs": 0` to the archtest `layer` map. It is data with no imports beyond `embed`.

- [ ] **Step 5: Run the whole suite without the env var**

Run: `env -u GNSSOMMELIER_SPECS go test -race ./...`
Expected: every package `ok`, including `catalog`, `plan`, `discover` and `fetch`, which load specs through `bundle.Catalog()`.

- [ ] **Step 6: Update the README "Specifications" section and commit**

The section says the specs are a vendored copy in `specs/`, embedded in the binary. It says `$GNSSOMMELIER_SPECS` or `-spec-dir` override them, that `scripts/sync-specs.sh` refreshes them, and that `gnssommelier catalog` shows which set was loaded.

```bash
git add -A && git commit -m "Vendor gpm-specs and embed them in the binary"
```

---

### Task 3: CI

**Files:**
- Create: `.github/workflows/go.yml`

- [ ] **Step 1: Write the workflow**

The workflow triggers on `push` to `main` and on `pull_request`. It runs one job on `ubuntu-latest` with these steps: `actions/checkout@v4`, then `actions/setup-go@v5` with `go-version-file: go.mod`, then `gofmt -l . | tee /dev/stderr | (! read)`, `go vet ./...`, and `go test -race ./...`. No live tests run (`GNSSOMMELIER_LIVE` stays unset).

- [ ] **Step 2: Verify locally what CI will run**

Run: `test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`
Expected: exit 0.

- [ ] **Step 3: Commit**

```bash
git add .github/workflows/go.yml && git commit -m "Run gofmt, vet and race tests in CI"
```

---

## Part B — Mirror-ordered discovery

### Task 4: Copy sets walked in order, through a `Lister` seam

**Files:**
- Modify: `internal/discover/discover.go` (`Finder`, `New`, `Search`, replace `groupByDir` with copy sets)
- Create: `internal/discover/copyset.go` (grouping and ordering), `internal/discover/lister.go` (`Lister`, `PoolLister`)
- Modify: `internal/app/app.go:103` (`discover.New(p, discover.PoolLister(pool), discover.Options{})`)
- Test: `internal/discover/mirror_test.go` (new), `internal/discover/testdata/mirror/centers/{alpha,beta,gamma}.yaml` (new)

**Interfaces:**
- Consumes: `bundle.LoadFS`, `specs.FS` (Task 2), `plan.Target`, `transport.Address`, `transport.ErrNotFound`, `protocolRank` (rank.go).
- Produces:
  - `type Lister interface { List(ctx context.Context, addr, dir string) ([]transport.Entry, error) }`. `addr` is `transport.Address(host, protocol)`.
  - `func PoolLister(p *transport.Pool) Lister`
  - `type Options struct{}` in `discover.go`. Task 5 adds `HedgeDelay` and Task 7 adds `Health`.
  - `func New(p *plan.Planner, l Lister, o Options) *Finder`
  - The `Report` fields and the `Absent()` meaning are unchanged (spec requirement 6).

Test fixture: `mirrorFinder(t, l Lister) *discover.Finder` builds an `fstest.MapFS` from `specs.FS`, keeping `meta/` and `products/` and replacing `centers/` with the three testdata centers and `local/` with nothing. It then calls `bundle.LoadFS` → `catalog.Build` → `plan.New` → `discover.New(p, l, discover.Options{})`. Each testdata center serves `ORBIT` with pins `AAA: COD`, `TTT: FIN`, `PPP: OPS`, `SMP: "05M"` and directory `products/{GPSWEEK}/`. They differ in server: `ALPHA` `ftp://alpha.test` (ftp), `BETA` `ftp://beta.test` (ftp), `GAMMA` `ftp://gamma.test` declared `ftps`. The default order is therefore alpha, beta, gamma (spec requirement 2). `fakeLister` scripts each address with `func(ctx) ([]transport.Entry, error)` and records `addr+dir` per call under a mutex. An unscripted address returns `transport.ErrNotFound`. The query in every test is `ORBIT`, 2025-01-15, `Where{"AAA":{"COD"},"TTT":{"FIN"}}`. The file is `COD0OPSFIN_20250150000_01D_05M_ORB.SP3`.

- [ ] **Step 1: Write the failing tests**

```go
func TestFirstMirrorWithMatchEndsCopySet(t *testing.T)      // alpha & beta both have the file → 1 result, Host alpha; calls == [alpha]
func TestNotFoundMovesToNextMirror(t *testing.T)            // alpha ErrNotFound, beta has it → result from beta; calls == [alpha, beta]
func TestEmptyListingMovesToNextMirror(t *testing.T)        // alpha lists only README.txt → result from beta
func TestFailureBeforeMatchIsNotReported(t *testing.T)      // alpha errors (errors.New("refused")), beta has it → 1 result, 0 Failures
func TestExhaustedCopySetReportsEveryFailure(t *testing.T)  // all three error → 0 results, 3 Failures, Absent()==false
func TestEveryMirrorAnsweredNothing(t *testing.T)           // all ErrNotFound → Absent()==true, calls == [alpha, beta, gamma]
func TestProtocolOrdersMirrors(t *testing.T)                // only gamma (ftps) has it → calls == [alpha, beta, gamma], in that order
func TestSharedDirectoryListedOnce(t *testing.T)            // DELTA also serves on ftp://alpha.test, same dir, pinning SMP "15M" → two copy sets both start at alpha; alpha+dir listed exactly once
func TestFirstMirrorsVariantsWin(t *testing.T)              // Review Focus 5: ECHO (ftp://echo.test) and FOXTROT (ftp://foxtrot.test) leave SMP unbound; Centers {ECHO,FOXTROT}; echo lists only the 15M file, foxtrot only 05M; Prefer SMP=[05M] → exactly one result, echo's 15M file
```
These tests need three more testdata centers. `delta.yaml` matches alpha except that it pins `SMP: "15M"`. `echo.yaml` and `foxtrot.yaml` match alpha except that they have no `SMP` pin. Tests that don't name them exclude them with `Centers`. The existing `discover_test.go` tests switch to `discover.New(p, discover.PoolLister(pool), discover.Options{})` and must pass unchanged. They cover local-first.

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/discover/ -run 'Mirror|CopySet|Listed|Variants|Answered'`
Expected: compile failure (`discover.Lister`, `discover.Options` undefined).

- [ ] **Step 3: Implement copy sets and the sequential walk**

In `copyset.go`, `buildCopySets(targets []plan.Target, down func(addr string) bool) []copySet` groups targets by `Product.Key()+"\x00"+File.String()`. Within each set it sorts targets by the key order in spec requirement 2. `down` is `nil`-safe and always false until Task 7. Copy-set order follows the first appearance in `targets`, so local offerings stay first.

In `Search`, run one goroutine per copy set. Each walks its targets, calling a per-search memo `list(ctx, addr, dir)`. The memo is a `map[string]func() ([]transport.Entry, error)` built with `sync.OnceValues` under a mutex, which gives spec requirement 7. `matchGroup` is reused on a single target. The walk stops at the first target with ≥1 match. Collect failures per copy set, and keep them only if the set ends with no match. Deduplicate failures by host+dir. `Listed` counts successful memo entries. The cancellation and dedupe/rank tail of `Search` stay as they are.

- [ ] **Step 4: Run the discover tests**

Run: `go test -race ./internal/discover/`
Expected: `ok`. All new tests and all existing tests pass.

- [ ] **Step 5: Run the full suite and commit**

Run: `go test -race ./...` → all `ok`.
```bash
git add -A && git commit -m "Try mirrors of the same file one at a time"
```

---

### Task 5: Hedge slow mirrors

**Files:**
- Modify: `internal/discover/discover.go` (copy-set walk, `Options`)
- Test: `internal/discover/mirror_test.go`

**Interfaces:**
- Consumes: Task 4's walk and memo.
- Produces: `const DefaultHedgeDelay = 2 * time.Second`, and `Options.HedgeDelay time.Duration`, where zero means `DefaultHedgeDelay` and a negative value means never hedge.

All tests in this task run inside `synctest.Test` with `defer goleak.VerifyNone(t)`, as `internal/flight/flight_test.go` does. Slow copies are scripted as `time.Sleep(d)` followed by a result, or `<-ctx.Done()`.

- [ ] **Step 1: Write the failing tests**

```go
func TestSlowMirrorIsHedged(t *testing.T)        // alpha sleeps 10s then has file; beta has file → result Host beta; time.Since(start) == 2*time.Second
func TestHedgeKeepsFirstCopyRunning(t *testing.T) // alpha sleeps 3s then has file; beta sleeps 10s → result Host alpha at 3s; beta was started (in calls) but Search returned at 3s
func TestEarlierCopyAnsweringLateDoesNotReplaceWinner(t *testing.T) // alpha sleeps 5s → has file; beta answers at 2s+0 with file → winner beta, 1 result
func TestNegativeHedgeDelayWaits(t *testing.T)   // HedgeDelay -1, alpha sleeps 10s then has file → result alpha at 10s; beta never called
func TestCancelDuringHedge(t *testing.T)         // Review Focus 1: alpha and beta block on ctx; cancel at 3s → Search returns context.Canceled at 3s; goleak clean
```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/discover/ -run 'Hedge|Cancel'`
Expected: FAIL. `TestSlowMirrorIsHedged` reports 10s and Host alpha.

- [ ] **Step 3: Implement hedging in the copy-set walk**

Each copy runs in its own goroutine and reports to a channel `results chan copyOutcome`. The walker starts copy *i*, then `select`s on its outcome or on `time.After(delay)`. On a timeout it starts copy *i+1* and keeps every running copy in the `select`. A miss starts the next copy at once if one hasn't started yet. The first outcome with a match wins and ends the set. Copies still running are not waited for. They finish or are cancelled through the per-`Search` context, which `Search` cancels on return (`defer cancel()`). That is safe because the memo's `OnceValues` runs the listing under that context, and transport's own flight group does not cancel a request other callers share.

- [ ] **Step 4: Run the discover tests under race**

Run: `go test -race -count=3 ./internal/discover/`
Expected: `ok` three times, with no goleak reports.

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "Hedge a mirror that has not answered within two seconds"
```

---

### Task 6: Persisted host health store

**Files:**
- Create: `internal/health/health.go`, `internal/health/health_test.go`
- Modify: `internal/archtest/arch_test.go` (`"internal/health": 3`, and add the module's `internal/health` to `forbiddenInCore`)

**Interfaces:**
- Produces:
  - `const DownFor = 6 * time.Hour`
  - `func Open(path string) *Store`. A missing, unreadable or corrupt file gives an empty store and logs once with `slog.Warn`. `path == ""` gives a memory-only store.
  - `func (s *Store) Down(addr string) bool`. It is true when the host's latest outcome was unreachable and `time.Since(lastFailure) < DownFor`.
  - `func (s *Store) Observe(addr string, reachable bool)`. It is safe for concurrent use.
  - `func (s *Store) Save() error`. It is a no-op for a memory-only store. Otherwise it does `MkdirAll` on the parent, writes a temp file in the same dir, then `os.Rename`.
  - File format: `{"version":1,"hosts":{"<addr>":{"failures":N,"last_failure":RFC3339,"last_success":RFC3339}}}`. `failures` counts consecutive failures and resets on success.

- [ ] **Step 1: Write the failing tests**

```go
func TestUnreachableHostIsDownUntilDownForPasses(t *testing.T) // synctest: Observe(a,false) → Down(a); time.Sleep(DownFor) → !Down(a)
func TestSuccessClearsDown(t *testing.T)                        // Observe(a,false); Observe(a,true) → !Down(a)
func TestUnknownHostIsNotDown(t *testing.T)
func TestSaveAndReopenRoundTrips(t *testing.T)                  // Observe(a,false); Save; Open(same path).Down(a) == true
func TestCorruptFileOpensEmpty(t *testing.T)                    // Review Focus 2: write "{not json"; Open → !Down(anything); Save succeeds and file now parses
func TestUnwritableDirSaveErrorsButStoreWorks(t *testing.T)     // Review Focus 2: path under a 0o500 dir → Save returns error; Down/Observe still work
func TestConcurrentSavesLeaveParsableFile(t *testing.T)         // Review Focus 3: two Stores on one path, 50 goroutines Observe+Save each; Open(path) parses (assert via a fresh Open and json.Unmarshal of os.ReadFile)
```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/health/`
Expected: compile failure (package has no Go files beyond the test).

- [ ] **Step 3: Implement `internal/health/health.go`**

Use a map guarded by `sync.Mutex`. Times come from `time.Now()`, which `synctest` fakes. `Save` snapshots the map under the lock and writes outside it. For the temp file, use `os.CreateTemp(dir, ".hosts-*.json")`.

- [ ] **Step 4: Run tests and archtest**

Run: `go test -race ./internal/health/ ./internal/archtest/`
Expected: `ok` for both.

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "Remember unreachable hosts between runs"
```

---

### Task 7: Wire health and hedging into discovery, app and CLI

**Files:**
- Modify: `internal/discover/discover.go` (`Options.Health`, `HostHealth`), `internal/discover/copyset.go`
- Modify: `internal/app/app.go` (`Config.HealthFile`, `Config.HedgeDelay`, open the store in `New`, save it in `Close`)
- Modify: `cmd/gnssommelier/main.go:104-126` (`commonFlags`)
- Modify: `README.md` (Concurrency and cancellation: a "Mirrors" bullet; "Flags worth knowing": `-hedge-delay` and `-health-file` rows)
- Test: `internal/discover/mirror_test.go`, `internal/app/lifecycle_test.go` or a new `internal/app/app_test.go`

**Interfaces:**
- Consumes: `health.Open`, `(*health.Store).Down/Observe/Save` (Task 6), `Options.HedgeDelay` (Task 5).
- Produces:
  - `type HostHealth interface { Down(addr string) bool; Observe(addr string, reachable bool) }` in `discover`. `*health.Store` satisfies it.
  - `Options.Health HostHealth`. `nil` means no ordering by health and nothing recorded.
  - `app.Config.HealthFile string` (empty disables persistence) and `app.Config.HedgeDelay time.Duration`.
  - `(*app.Client).Close() error` returns `errors.Join(pool.Close(), health.Save())`.
  - CLI flags in `commonFlags.bind`:
    - `-hedge-delay` duration, default `2*time.Second`, usage "start the next mirror if one has not answered after this long (negative: never)".
    - `-health-file` string, default `filepath.Join(os.UserCacheDir(), "gnssommelier", "hosts.json")`, or `""` when `UserCacheDir` errors. Usage "remember unreachable servers between runs here (empty: don't)".

- [ ] **Step 1: Write the failing tests**

```go
// discover, fakeHealth{down map[string]bool; observed []obs} under a mutex
func TestDownHostIsTriedLast(t *testing.T)            // down={alpha}; alpha & beta have file → result beta; calls == [beta]
func TestAllMirrorsDownStillSearched(t *testing.T)    // Review Focus 4: down={alpha,beta,gamma}; only gamma has file → result gamma; calls == [alpha, beta, gamma]
func TestOutcomesAreObserved(t *testing.T)            // alpha errors "refused", beta ErrNotFound, gamma has file → observed == {alpha:false, beta:true, gamma:true}
func TestCircuitOpenAndCancelNotObserved(t *testing.T) // alpha returns transport.ErrCircuitOpen; beta blocks until ctx cancelled → observed has neither
// app
func TestCloseSavesHealth(t *testing.T)                // app.New(Config{HealthFile: dir/sub/hosts.json}); Close() == nil; file exists and unmarshals to version 1 with an empty hosts map
```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/discover/ ./internal/app/ -run 'Down|Observed|Circuit|Health'`
Expected: compile failure (`Options.Health`, `Config.HealthFile` undefined).

- [ ] **Step 3: Implement**

`buildCopySets` takes `o.Health.Down` (nil-safe). The memo's listing calls `Observe` once per host+dir according to spec requirement 8: `err == nil || errors.Is(err, transport.ErrNotFound)` → true. `errors.Is(err, transport.ErrCircuitOpen) || ctx.Err() != nil` → not recorded. Any other error → false. `app.New` opens `health.Open(cfg.HealthFile)` and passes it in `discover.Options{HedgeDelay: cfg.HedgeDelay, Health: store}`. `commonFlags.config()` passes both new fields through.

- [ ] **Step 4: Run the full suite**

Run: `go test -race ./...`
Expected: every package `ok`, archtest included.

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "Order mirrors by remembered host health; add -hedge-delay and -health-file"
```

---

### Task 8: Live check against the benchmark set

No code changes are expected. This task confirms the spec's goal on real servers and records the result.

**Files:**
- Modify: `docs/go-migration.md` (append a dated "Mirror-ordered discovery" subsection under "Measurements" with the table below)

- [ ] **Step 1: Build, then run the dry-run twice with a fresh health file**

```bash
go build -o gnssommelier ./cmd/gnssommelier
H=$(mktemp -d)/hosts.json; B=$(mktemp -d)
./gnssommelier mirror -set examples/ppp-core.yaml -date 2025-01-15 -base-dir "$B" -dry-run -health-file "$H" 2> run1.log
./gnssommelier mirror -set examples/ppp-core.yaml -date 2025-01-15 -base-dir "$B" -dry-run -health-file "$H" 2> run2.log
```
Expected: both exit `0`, and all five products resolve to a remote source.

- [ ] **Step 2: Read the per-host stats from the `"mirror finished"` record**

Run: `grep '"mirror finished"' run2.log | jq '.hosts[] | select(.Listings>0 or .Dials>0) | {Addr, Dials, DialFailures, Listings}'` (adjust the field path to the record's actual shape).
Expected for run 2: `DialFailures` is 0 on every host. At most one host per product has `Listings > 0`, so CDDIS, plus IGN or Wuhan for ATTOBX if one of them ranks ahead. AIUB and KASI do not appear. In run 1, AIUB and KASI may appear with failures. That is the observation that marks them down.

- [ ] **Step 3: Record and commit**

Add a table to `docs/go-migration.md` with servers contacted and wall time for each run against the original numbers (CDDIS+AIUB+KASI for ORBIT/CLOCK/ERP/BIA, four servers and 10.9 s for ATTOBX). If the expectations in Step 2 are not met, stop and report what you saw rather than tuning.

```bash
git add docs/go-migration.md && git commit -m "Record live server contacts after mirror-ordered discovery"
```
