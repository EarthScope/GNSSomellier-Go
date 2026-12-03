# Spec Registry and Ensure Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Callers build a validated catalog from their own spec files and
call one `Ensure` per date. The GipsyX engine then ships its own
JPL_GNSS specs, and GNSSomellier's built-in specs go back to gpm-specs
alone.

**Architecture:**
- **Spec decoding** (`internal/spec`) becomes strict everywhere and learns
  center `extends`.
- **Catalog resolution** (`internal/catalog`) rejects duplicates across
  files, merges center extensions, and reports every fault at once.
- **New `internal/registry` package** (rank 4): collects spec files per
  kind and builds a `*registry.Catalog`. That catalog holds the resolved
  product catalog, the layouts and the fetch sets, with digests that cover
  each set's layout.
- **`internal/client`** is built from a `*registry.Catalog`.
- **The public package** wraps everything as `Registry`, `Catalog`,
  `NewClient`, `Ensure` and `Retryable`.
- **The engine** (gnss-ppp-processing) embeds its bundle and calls
  `Ensure`.

**Tech Stack:**
- Go 1.25 (module `github.com/EarthScope/GNSSomellier-Go`);
- `gopkg.in/yaml.v3`;
- `testing/synctest`;
- `go.uber.org/goleak`.

**Spec:** `docs/superpowers/specs/2026-11-04-spec-registry-design.md`

## Global Constraints

- **Do not commit, branch or create worktrees.** This is the user's
  standing rule (memory `no-commits-without-ask`). Every task ends with
  the working tree changed and uncommitted.
- **No spec defined twice.** A second definition of any parameter, format
  variant, product, center (by `id`), server or offering ID within a
  center, layout name, layout product, or set name is a `Build` error. A
  later file never replaces an earlier one.
- **Every spec kind decodes strictly.** An unknown YAML key is an error
  that names the file.
- **Center files:** each has exactly one of `id` or `extends`. A file with
  both, or with neither, is an error.
- **`Build` reports everything at once.** It returns every fault joined
  with `errors.Join`, each prefixed with its source file.
- **`Set.Digest`** is `"sha256:" + hex` over:
  - the set file's bytes;
  - then, for each product the set depends on, sorted by product ID and
    without repeats: `"\n" + productID + "\t" + collectionDirectory +
    "\t" + strconv.FormatBool(keepCompressed)`.
- **`manifest.Schema`** goes up by exactly one.
- **`Ensure` timing:**
  - backoff starts at 2 s, doubles, caps at 30 s, with up to 20% added
    jitter;
  - the default `Wait` is 10 min.
- **`Options.Roots`** may hold at most one root. More than one is an
  error from `NewClient`.
- **Layering:**
  - new `internal/registry` is rank 4;
  - new `internal/testspecs` is rank 0 and imports only `embed`;
  - both get entries in `internal/archtest/arch_test.go`'s `layer` map.
- **Engine paths** (gnss-ppp-processing):
  - the bundle lives at
    `app/pkg/jobprocessing/task-engines/gipsyx-ppp-products/gnssommelier/`;
  - the package exposes `func ProductSpecs() fs.FS`.
- **Parity:** `DefaultRegistry().Build()` must give the same plan target
  counts the existing discover and plan tests assert today. The GipsyX
  products are removed, not changed.

## Review Focus

1. **A partial tree.** `AddTreeFS` on a tree that holds only some
   subdirectories (only `dependencies/`, or only `centers/`) adds what is
   there and errors on nothing missing. Pinned in Task 4.
2. **Set constraint values that are regex patterns.** A value containing
   regex metacharacters is a pattern, as `catalog.regexMeta` decides, and
   is not checked against the parameter's pattern. Only literal values
   are. Pinned in Task 4.
3. **`ctx` ends before `Wait`.** `Ensure` returns the context's cause, not
   `ErrInProgress`, and `Retryable` is false for it. Pinned in Task 7.
4. **Re-resolving after the schema bump.** A workspace whose files are
   present but whose manifests are the old schema re-resolves from the
   local files with zero server downloads. Pinned in Task 3.
5. **`$GNSSOMMELIER_SPECS` set.** `DefaultRegistry` adds that directory
   instead of the embedded specs, matching `bundle.Load`. Pinned in
   Task 4.

---

### Task 1: Strict decoding and center `extends`

**Files:**
- Modify: `internal/spec/spec.go`, `internal/spec/parameters.go`,
  `internal/spec/format.go`, `internal/spec/products.go`,
  `internal/spec/remote.go`, `internal/spec/local.go`
- Test: `internal/spec/strict_test.go` (create)

**Interfaces:**
- Produces:
  - `spec.CenterSpec.Extends string` (`yaml:"extends"`);
  - every `Load*` decodes strictly;
  - `LoadParams` rejects entry keys other than `pattern`, `description`
    and `derivation`.

- [ ] **Step 1: Write the failing tests** in `internal/spec/strict_test.go`.
  Build each fixture with `fstest.MapFS`.
  - `TestStrictRejectsUnknownKeys`: one table row per loader (`LoadParams`,
    `LoadFormats`, `LoadProducts`, `LoadCenter`, `LoadLocal`). Each fixture
    is valid apart from a key `bogus: 1`. Assert that `err != nil`, that
    `strings.Contains(err.Error(), "<file name>")`, and that it contains
    `"bogus"`.
  - `TestCenterIDXorExtends`: three cases.
    - `{id: X}` loads, with `Extends == ""`.
    - `{extends: JPL, products: [...]}` loads, with `ID == ""` and
      `Extends == "JPL"`.
    - Both keys, or neither, fail with a message containing `"id"` and
      `"extends"`.
  - `TestEmbeddedSpecsDecodeStrictly`: every file under `specs.FS`
    (`meta/`, `products/`, `centers/`, `local/`) loads without error.
- [ ] **Step 2: Run them to confirm they fail.**
  Run: `go test ./internal/spec -run 'Strict|IDXorExtends|EmbeddedSpecsDecode' -v`
  Expected: FAIL. The unknown key is accepted and `Extends` is undefined.
- [ ] **Step 3: Implement.**
  - Route `readYAMLFS` through the strict decoder: one helper, and delete
    the lenient one.
  - In `LoadParams`, return an error naming the field for an unknown entry
    key.
  - In `LoadCenter`, replace the `ID == ""` check with the
    `id`-xor-`extends` rule.
  - `LoadCenterDir` keeps its "no center specs found" error. Task 4's tree
    loader globs on its own and doesn't call it for an empty directory.
- [ ] **Step 4: Run the tests.**
  Run: `go test ./internal/spec/... ./internal/bundle/... ./internal/catalog/...`
  Expected: PASS.
- [ ] **Step 5: Do not commit** (Global Constraints).

### Task 2: Catalog duplicate checks, center extensions, joined errors

**Files:**
- Modify: `internal/catalog/fields.go` (`NewFields`),
  `internal/catalog/catalog.go` (`Build`, `resolveProducts`,
  `resolveCenters`)
- Test: `internal/catalog/merge_test.go` (create)

**Interfaces:**
- Consumes: `spec.CenterSpec.Extends` (Task 1).
- Produces:
  - `catalog.Build(Options)` returns `errors.Join` of every fault;
  - a center with `Extends` contributes offerings and servers to the
    center whose `ID` matches, wherever that file sits in `Options.Centers`.

- [ ] **Step 1: Write the failing tests** in `internal/catalog/merge_test.go`.
  Build small specs in memory from the `spec` types. A fixture helper
  returns one valid parameter, format, product and center.
  - `TestBuildRejectsDuplicates`, table-driven. Each row adds a second
    file that redefines one of:
    - a parameter name;
    - a format/version/variant;
    - a product ID;
    - a center ID;
    - a server ID within base plus extension;
    - an offering ID within base plus extension.

    Assert that `err != nil`, that it contains the second file's `Source`,
    and that it contains the duplicated name.
  - `TestBuildJoinsErrors`: a dangling product reference in one file and a
    duplicate parameter in another. Assert that both sources appear in
    `err.Error()`.
  - `TestCenterExtension`:
    - a base center `JPL` with server `jpl_sideshow`, and an extension file
      `extends: JPL` whose offering uses `server_id: jpl_sideshow`;
    - assert `cat.Offerings("<product>")` holds one offering whose
      `Server.ID == "jpl_sideshow"`, and that the `JPL` center lists it;
    - the extension file comes **before** the base in `Options.Centers`,
      to prove order doesn't matter.
  - `TestCenterExtensionUnknownBase`: `extends: NOPE` fails with
    `"NOPE"`.
- [ ] **Step 2: Run them to confirm they fail.**
  Run: `go test ./internal/catalog -run 'Duplicates|JoinsErrors|CenterExtension' -v`
  Expected: FAIL. Duplicates are accepted silently, and `Extends` is
  ignored.
- [ ] **Step 3: Implement.**
  - Collect errors in a `[]error` and return `errors.Join` at the end of
    `Build`. If parameters or formats fail, stop before products: a
    product's errors mean nothing without them.
  - `NewFields` errors on a name seen before.
  - `resolveProducts`:
    - errors on a format variant seen in an earlier `FormatSpec`;
    - errors on a product ID seen in an earlier `ProductSpec`, which is
      what `c.products[id] = append(...)` silently allows today.
  - `resolveCenters`:
    - first index base centers by ID and attach every `Extends` file to
      its base;
    - then resolve each base with its extensions;
    - the server map is the union, and a duplicate ID errors;
    - an offering may name any server in the union.
- [ ] **Step 4: Run the tests.**
  Run: `go test ./internal/catalog/... ./internal/plan/... ./internal/discover/...`
  Expected: PASS, with today's target counts unchanged.
- [ ] **Step 5: Do not commit.**

### Task 3: Layout-aware set digest and manifest schema bump

**Files:**
- Modify: `internal/resolve/types.go` (`newSet`, add `NewSet`),
  `internal/manifest/manifest.go` (`Schema`)
- Test: `internal/resolve/sets_test.go`, `internal/client/products_test.go`

**Interfaces:**
- Produces:
  - `func NewSet(label string, raw []byte, s *spec.DependencySpec, layout []LayoutEntry) (*Set, error)`;
  - `type LayoutEntry struct{ Product, Directory string; KeepCompressed bool }`.

  `NewSet` sorts the entries by `Product`, drops repeats, and computes
  `Digest` exactly as Global Constraints says. `LoadSet` and `LoadSetFS`
  stay as they are, calling `NewSet` with a nil layout, until Task 8
  removes their callers outside tests.

- [ ] **Step 1: Write the failing tests.**
  - In `sets_test.go`, `TestDigestCoversLayout`: the same set bytes with
    - `[{JPL_GNSS, "GIPSYX_GNSS_Products/{TTT}/{YYYY}", true}]`;
    - the same entry with directory `"X/{YYYY}"`;
    - the same entry with `KeepCompressed: false`.

    Assert three different digests. Then assert that the entry repeated,
    or listed in a different order, gives the first digest again.
  - In `products_test.go`, `TestReResolveAfterSchemaBumpDownloadsNothing`
    (Review Focus 4):
    1. Resolve a date using the existing fake-server harness in that file.
    2. Rewrite the date's manifest JSON with `"schema": <Schema-1>`.
    3. Assert `Lookup` returns `ErrNotResolved`.
    4. Resolve again and assert the fake server served zero file
       downloads, and that `Lookup` now succeeds.
- [ ] **Step 2: Run them to confirm they fail.**
  Run: `go test ./internal/resolve ./internal/client -run 'DigestCoversLayout|SchemaBump' -v`
  Expected: FAIL. `NewSet` is undefined, and the schema check gives
  `ErrIncomplete`, not `ErrNotResolved`.
- [ ] **Step 3: Implement.**
  - Add `NewSet` and `LayoutEntry`.
  - Increment `manifest.Schema`.
  - In `client.Lookup`, a manifest whose schema is wrong reads as
    `ErrNotResolved`, the same as a digest mismatch.
- [ ] **Step 4: Run the tests.**
  Run: `go test ./internal/...`
  Expected: PASS.
- [ ] **Step 5: Do not commit.**

### Task 4: `internal/registry`: Registry, Build, Catalog

**Files:**
- Create: `internal/registry/registry.go`,
  `internal/registry/registry_test.go`
- Modify: `internal/archtest/arch_test.go` (add `"internal/registry": 4`)

**Interfaces:**
- Consumes:
  - the `spec.Load*` functions (Task 1);
  - `catalog.Build` (Task 2);
  - `resolve.NewSet` and `resolve.LayoutEntry` (Task 3);
  - `bundle.EnvVar` and `specs.FS`.
- Produces:

```go
type Registry struct{ /* decoded specs per kind, in add order */ }
func New() *Registry
func Default() (*Registry, error) // $GNSSOMMELIER_SPECS dir when set, else specs.FS, via AddTreeFS
func (r *Registry) AddParametersFS(fsys fs.FS, name string) error
func (r *Registry) AddFormatsFS(fsys fs.FS, name string) error
func (r *Registry) AddProductsFS(fsys fs.FS, name string) error
func (r *Registry) AddCenterFS(fsys fs.FS, name string) error
func (r *Registry) AddLayoutFS(fsys fs.FS, name string) error
func (r *Registry) AddSetFS(fsys fs.FS, name string) error
func (r *Registry) AddTreeFS(fsys fs.FS, label string) error
func (r *Registry) Build() (*Catalog, error)

type Catalog struct {
    Products *catalog.Catalog
    Layouts  []*spec.LocalSpec      // in add order
    Sources  []string               // every file added, as label/name
    sets     map[string]*resolve.Set
}
func (c *Catalog) Set(name string) (*resolve.Set, bool)
func (c *Catalog) SetNames() []string    // sorted
func (c *Catalog) LayoutNames() []string // in add order
```

Path forms (`AddParameters(path)` and so on) are thin wrappers in the
public package (Task 6). They use `os.DirFS(filepath.Dir(path))` and keep
the full path as the label, so this package takes only `fs.FS`.

**What each stage checks:**

- **`Add*FS`** decodes immediately and returns the decode error. A set
  file is decoded through `spec.LoadDependenciesFS`, keeping its raw
  bytes for the digest.
- **`AddTreeFS`** adds these, each optional, in sorted order:
  - `meta/*.yaml`;
  - `products/format_spec.yaml`, `products/product_spec.yaml`;
  - `centers/*.yaml`, `local/*.yaml`, `dependencies/*.yaml`.

  `label` prefixes every source.
- **`Build`:**
  1. Calls `catalog.Build`.
  2. Checks layouts:
     - layout names are unique;
     - a product appears in at most one collection across all layouts;
     - collection items are known products;
     - directory template fields are parameters
       (`Products.Fields.Get`).
  3. Checks sets:
     - names are unique;
     - each dependency's `Product` is known;
     - constraint keys are parameters;
     - literal constraint values must fully match the parameter's pattern.
       Values containing regex metacharacters are skipped, and the regex
       check is exported from `catalog` as `IsPattern(string) bool`.
     - each set product has a home in some layout;
     - each set product has at least one offering
       (`len(Products.Offerings(id)) > 0`).
  4. Builds each set with `resolve.NewSet`, using that set's
     `LayoutEntry`s.
  5. Joins every error.

- [ ] **Step 1: Write the failing tests** in `registry_test.go`. Use
  `fstest.MapFS` fixtures built from a small valid tree (one parameter
  `TTT`, one format, product `P`, center `C` with server `s` offering `P`,
  layout `L` holding `P`, set `S` needing `P` with `TTT: FIN`).
  - `TestBuildValidTree`: `Build` succeeds, `Set("S")` is found, and its
    digest equals `resolve.NewSet(...)` with `L`'s entry.
  - `TestAddDecodeErrorNamesFile`: a malformed file fails at `Add*FS`, with
    the name in the error.
  - `TestBuildRejects`, table-driven. One row per rule in the **Build**
    list above, each a one-field mutation of the valid tree:
    - duplicate layout name;
    - product in two layouts;
    - unknown layout item;
    - unknown layout template field;
    - duplicate set name;
    - unknown set product;
    - unknown constraint key;
    - literal value not matching its pattern (`TTT: "fin!"` against
      `[A-Z]{3}`);
    - set product with no layout;
    - set product with no offering.

    Each asserts the error names the offending file.
  - `TestBuildAcceptsPatternConstraint` (Review Focus 2): `TTT: "(FIN|RAP)"`
    builds.
  - `TestBuildJoinsAll`: three faults in three files, all three sources in
    the error.
  - `TestAddTreeFSPartial` (Review Focus 1): a tree with only
    `dependencies/` added on top of the valid tree builds. A tree with only
    `centers/` adds without error.
  - `TestDefaultMatchesBundle`: `Default()` then `Build()` gives a
    `Products` catalog with the same `Variants` count per product as
    `bundle.Catalog()`.
  - `TestDefaultHonoursEnv` (Review Focus 5):
    - `t.Setenv(bundle.EnvVar, dir)`, with `dir` a copy of `specs.FS` minus
      one center file;
    - assert that center is absent from `Default()` then `Build()`.
  - `TestCatalogImmutable`: build, then add a set and build again. The
    first catalog's `SetNames()` is unchanged.
- [ ] **Step 2: Run them to confirm they fail.**
  Run: `go test ./internal/registry -v`
  Expected: FAIL (the package doesn't exist).
- [ ] **Step 3: Implement** `registry.go` to the interface above, and add
  `catalog.IsPattern`.
- [ ] **Step 4: Run the tests.**
  Run: `go test ./internal/registry ./internal/archtest ./internal/catalog`
  Expected: PASS.
- [ ] **Step 5: Do not commit.**

### Task 5: `internal/client` built from a registry catalog

**Files:**
- Modify: `internal/client/client.go` (`Config`, `New`, add
  `NewFromCatalog`), `internal/client/products.go`
- Test: `internal/client/client_test.go`

**Interfaces:**
- Consumes: `registry.Catalog`, `registry.Default` (Task 4).
- Produces:
  - `func NewFromCatalog(cat *registry.Catalog, cfg Config, layouts []string) (*Client, error)`.
    `layouts` empty means all of `cat.Layouts`. An unknown name is an
    error.
  - `New(cfg)` stays as:
    - `registry.Default()`, or, when `cfg.SpecDir != ""`, `registry.New()`
      plus `AddTreeFS(os.DirFS(cfg.SpecDir), cfg.SpecDir)`;
    - then `Build`;
    - then `NewFromCatalog(cat, cfg, nil)`.
  - `Client.Sources() []string` replaces `SpecDir()`.
  - The `specs *bundle.Specs` field goes; `ws.Register` takes the selected
    `[]*spec.LocalSpec`.

- [ ] **Step 1: Write the failing tests** in `client_test.go`.
  - `TestNewFromCatalogLayoutSelection`:
    - with `layouts = ["nope"]`, it errors with `"nope"`;
    - with `layouts = nil`, `Workspace.Root("local")` exists and its
      `Products()` covers every layout item.
  - `TestNewKeepsSpecDir`: `New(Config{SpecDir: dir})`, with `dir` a copy
    of `specs.FS`, succeeds, and `Sources()` entries start with `dir`.
- [ ] **Step 2: Run them to confirm they fail.**
  Run: `go test ./internal/client -run 'LayoutSelection|KeepsSpecDir' -v`
  Expected: FAIL (undefined).
- [ ] **Step 3: Implement.**
  - Replace `cl.SpecDir()` in `cmd/gnssommelier/main.go:580` with one line
    per source from `Sources()`, under the existing `spec directory`
    label renamed to `spec sources`.
- [ ] **Step 4: Run the tests.**
  Run: `go test ./internal/... ./cmd/...`
  Expected: PASS.
- [ ] **Step 5: Do not commit.**

### Task 6: Public `Registry`, `Catalog`, `NewClient`, `Products`, `Retryable`

**Files:**
- Create: `registry.go` (module root)
- Modify: `gnssommelier.go`, `errors.go`
- Test: `registry_test.go` (create), `gnssommelier_test.go`

**Interfaces:**
- Consumes: Tasks 4 and 5.
- Produces: the public API exactly as the spec's §1, §3 and §4 name it:
  - `NewRegistry()` and `DefaultRegistry() (*Registry, error)`.
    `DefaultRegistry` returns an error because `$GNSSOMMELIER_SPECS` can
    be invalid; the spec's signature without an error is corrected here.
  - The `Add*` path forms and `Add*FS` forms, `AddTreeFS(fsys fs.FS) error`
    (label `"bundle"`), and `Build() (*Catalog, error)`.
  - `Catalog.Set(name) (*Set, error)` (`ErrUnknownSet`), `Catalog.Sets()`,
    `Catalog.Layouts()`.
  - `type Root`, `type Options`, and
    `NewClient(cat *Catalog, opts Options) (*Client, error)`. More than
    one root, or `Store` without a `Base`, is an error.
  - `type Products struct{ Dir string; Files []string; Items []Item }`.
  - `Lookup(set, date, opts) (*Products, error)`.
  - `ErrReadOnly`.
  - `Retryable(err error) bool`, per the spec §4 table.
  - `Resolve` returns `ErrReadOnly` on a `ReadOnly` client.

  Removed: `FetchSet` (package-level and method) and the `specDir` field.
  `Config` and `New(Config)` stay, building through the internal `New`.

- [ ] **Step 1: Write the failing tests.**
  - In `registry_test.go`:
    - `TestPublicRegistryBuild`: `DefaultRegistry().Build()` succeeds and
      `Set("gipsyx-final")` is found. The sets are still built in until
      Task 8, which switches this test to `DefaultRegistry()` plus the
      testspecs `AddTreeFS`. Adding the testspecs tree now would define
      the sets twice.
    - `TestUnknownSet`: `Catalog.Set("nope")` matches `ErrUnknownSet`.
  - In `gnssommelier_test.go`, rewritten off `FetchSet`:
    - `TestNewClientOneRoot`: two roots error.
    - `TestReadOnlyResolve`: matches `ErrReadOnly`.
    - `TestProductsDir`:
      - items all in `a/b/` give `Dir == <base>/a/b`;
      - items in `a/b/` and `a/c/` give `Dir == ""`;
      - `Files` are absolute.
    - `TestRetryable`, table-driven over every row of spec §4, bare and
      wrapped with `fmt.Errorf("x: %w", err)`. That includes `ErrReadOnly`,
      `ErrUnknownSet` and `context.Canceled` being false.
  - Keep `TestClassify` and `TestResolveCancelled`; they now get their set
    from the catalog.
- [ ] **Step 2: Run them to confirm they fail.**
  Run: `go test . -v`
  Expected: FAIL (undefined).
- [ ] **Step 3: Implement.**
  - Update `example_test.go` to `DefaultRegistry`, `AddTreeFS`, `Build`,
    `NewClient`, `Catalog.Set` and `Lookup` returning `*Products`.
- [ ] **Step 4: Run the tests.**
  Run: `go test ./...`
  Expected: PASS.
- [ ] **Step 5: Do not commit.**

### Task 7: `Ensure`

**Files:**
- Create: `ensure.go`, `ensure_test.go` (module root)

**Interfaces:**
- Consumes: `Client.Lookup` and `Client.Resolve` (Task 6), and
  `Options.Wait` and `Options.ReadOnly`.
- Produces:
  `func (c *Client) Ensure(ctx context.Context, set *Set, date time.Time) (*Products, error)`,
  following the four steps in the spec §3, with the timing in Global
  Constraints.

  The backoff sleep goes through a package variable
  `var sleep = func(ctx context.Context, d time.Duration) error`, so tests
  can run it inside a synctest bubble without real time passing.

- [ ] **Step 1: Write the failing tests** in `ensure_test.go`.
  - For the lease tests: hold the date's lease by opening the workspace's
    store and calling `Leases().Acquire` with key
    `"<set>/block-1d-<blockID>"`. The format is in
    `internal/resolve/resolve.go:206`, and the block ID is the one the
    resolver computes for the date.
  - Use `synctest.Test` and `goleak.VerifyNone`.
  - `TestEnsureHitNoServer`: resolve a date first, then count dials with
    the same fake that `TestLookupDoesNotDial` in
    `internal/client/products_test.go` uses. `Ensure` makes zero dials.
  - `TestEnsureMissResolves`: an empty workspace and a fake server
    holding the files. `Ensure` returns `Products` with `Dir` set.
  - `TestEnsureReadOnlyMiss`: `ReadOnly: true` on an empty workspace gives
    `ErrNotResolved` and no dials.
  - `TestEnsureWaitsForHolder`:
    - hold the lease;
    - in a goroutine, at 40 s of fake time, write a valid manifest and
      files, then release;
    - `Ensure` returns success, and the elapsed fake time is ≥ 40 s and
      < 40 s + 30 s.
  - `TestEnsureGivesUpAtWait`: with the lease held throughout and
    `Wait: time.Minute`, the result matches `ErrInProgress` and elapsed
    time is ≥ 1 min and < 1 min + 30 s.
  - `TestEnsureCtxBeforeWait` (Review Focus 3): ctx with a 20 s timeout,
    `Wait` at the 10 min default, lease held. `errors.Is(err,
    context.DeadlineExceeded)`, `!errors.Is(err, ErrInProgress)`, and
    `!Retryable(err)`.
  - `TestEnsureTakesOverExpiredLease`: hold the lease with a 5 s TTL and
    never release it. `Ensure` succeeds after the lease expires.
- [ ] **Step 2: Run them to confirm they fail.**
  Run: `go test . -run Ensure -v`
  Expected: FAIL (undefined).
- [ ] **Step 3: Implement** `ensure.go`.
- [ ] **Step 4: Run the tests.**
  Run: `go test . -run Ensure -count=20`
  Expected: PASS on every run; there is no flake budget.
- [ ] **Step 5: Do not commit.**

### Task 8: Move the GipsyX specs out of the built-in tree

**Files:**
- Create:
  - `internal/testspecs/testspecs.go`: `package testspecs`, with
    `//go:embed gipsyx` and `var GipsyX embed.FS`.
  - `internal/testspecs/gipsyx/` laid out like `specs/`:
    - `meta/gipsyx.yaml`;
    - `products/format_spec.yaml`, `products/product_spec.yaml`;
    - `centers/jpl_gipsyx.yaml` (`extends: JPL`);
    - `local/gipsyx.yaml`;
    - `dependencies/gipsyx-final.yaml`, `gipsyx-rapid.yaml`.
- Modify:
  - `specs/meta/meta_spec.yaml`, `specs/products/format_spec.yaml`,
    `specs/products/product_spec.yaml`, `specs/centers/jpl_config.yaml`,
    `specs/local/local_config.yaml`: remove exactly the keys listed in
    `specs/UPSTREAM-PENDING.md`.
  - `specs/embed.go`: drop `dependencies/*.yaml` from the pattern and the
    doc comment.
  - Delete `specs/dependencies/`.
  - `specs/UPSTREAM-PENDING.md`: keep only the `keep_compressed` schema
    addition.
  - `internal/archtest/arch_test.go`: add `"internal/testspecs": 0`.
  - Tests that read GipsyX from the built-in specs, which now build
    `registry.Default()` plus `AddTreeFS(sub(testspecs.GipsyX, "gipsyx"), "gipsyx")`:
    - `internal/plan/jpl_gnss_test.go`;
    - `internal/resolve/sets_test.go`;
    - `internal/spec/dependencies_test.go`;
    - `internal/client/products_test.go`;
    - `gnssommelier_test.go`, `example_test.go`, `registry_test.go`;
    - the live S3 test in `internal/transport/live_test.go`, if it names
      the GipsyX sets.
  - `cmd/gnssommelier/mirror.go:91`: load `*setPath` with
    `registry.Default()`, `AddSetFS` and `Build`, so its digest covers the
    layout.

**Interfaces:**
- Consumes: Tasks 1–7.
- Produces: `testspecs.GipsyX`, the same content Task 10 copies into the
  engine.

- [ ] **Step 1: Write the failing test.**
  `TestBuiltinHasNoGipsyX` in `internal/registry/registry_test.go`:
  - `Default()` then `Build()` gives `SetNames()` empty;
  - `Products.Variants("JPL_GNSS")` is empty.

  Run it: `go test ./internal/registry -run BuiltinHasNoGipsyX -v`.
  Expected: FAIL.
- [ ] **Step 2: Move the YAML.**
  - Cut each listed block from `specs/` into the matching `testspecs` file,
    byte for byte apart from top-level structure.
  - The center file holds the three offerings under `extends: JPL`, with
    `server_id: jpl_sideshow`.
- [ ] **Step 3: Switch the listed tests to the testspecs catalog.**
  Their assertions are unchanged.
- [ ] **Step 4: Run everything.**
  Run: `go test ./... && go vet ./...`
  Expected: PASS. `TestBuiltinHasNoGipsyX` passes, `TestPlanJPLGNSS`
  passes through the test bundle, and the discover target counts are
  unchanged.
- [ ] **Step 5: Do not commit.**

### Task 9: CLI `--specs`

**Files:**
- Modify: `cmd/gnssommelier/main.go` (flags near line 118, construction
  near line 147)
- Test: `cmd/gnssommelier/main_test.go` (create, or the existing CLI test
  file if there is one)

**Interfaces:**
- Consumes: `registry.Default`, `AddTreeFS`, `client.NewFromCatalog`.
- Produces: a repeatable `--specs DIR` flag. Each directory is added in
  order on top of the built-in specs, or on top of `--spec-dir` when
  given.

- [ ] **Step 1: Write the failing test.** `TestSpecsFlagAddsTree`: run the
  CLI's `info` command with `--specs <dir of testspecs/gipsyx copied to
  disk>`. Assert the output lists `gipsyx-final`, and lists `<dir>` among
  the spec sources.
- [ ] **Step 2: Run it to confirm it fails.** Expected: the flag is
  unknown.
- [ ] **Step 3: Implement.**
  - The flag type is a `[]string` that implements `flag.Value`.
  - `info` also prints `sets` and `layouts` from the catalog.
- [ ] **Step 4: Run the tests.**
  Run: `go test ./cmd/...`
  Expected: PASS.
- [ ] **Step 5: Do not commit.**

### Task 10: Engine bundle and `Ensure` (gnss-ppp-processing)

**Files** (all under `/Users/franklyndunbar/Project/USGS_GNSS/gnss-ppp-processing/app`):
- Create:
  - `pkg/jobprocessing/task-engines/gipsyx-ppp-products/gnssommelier/`: a
    copy of `internal/testspecs/gipsyx/` from Task 8.
  - `pkg/jobprocessing/task-engines/gipsyx-ppp-products/specs.go`:
    `//go:embed gnssommelier`, plus `func ProductSpecs() fs.FS`, which
    returns `fs.Sub(..., "gnssommelier")` and panics only on the
    impossible error.
- Modify:
  - `pkg/jobprocessing/task-engines/gipsyx-ppp-products/products.go`: keep
    `productSet(quality) (string, error)`, which returns only the set name.
    Delete `lookupProducts`, `resolveProducts`, `productLayoutDir`,
    `resolveWait` and `resolvePoll`.
  - `pkg/jobprocessing/task-engines/gipsyx-ppp-products/gipsyx.go`:
    - the struct holds `Products *gnssommelier.Client` and
      `Catalog *gnssommelier.Catalog`; `ProductRoot` and `ResolveProducts`
      go;
    - `New(...)` drops the `productRoot` and `resolveProducts` parameters
      and gains `cat *gnssommelier.Catalog`;
    - `GetCachedProducts` calls `Ensure` and returns `p.Dir`;
    - `GetProductDir` calls `Lookup` and returns `p.Dir`;
    - `GetProducts` calls `Lookup` and returns `p.Files`.
  - `cmd/run-job-processing-layer/build_processing_engine.go`:
    - build `DefaultRegistry`, `AddTreeFS(gipsyx.ProductSpecs())`, `Build`
      and `NewClient`;
    - `ReadOnly` is `!PRODUCT_RESOLVE`;
    - `defer`/shutdown calls `client.Close()`, logging its error.
  - `pkg/jobprocessing/job_engine_core.go` (step 3 at line 70):
    - `gnssommelier.Retryable(err)` → `StatusFail`, with an error prefixed
      `"products not yet available: "`;
    - otherwise → `StatusError`.

    **Ruling:** both statuses already leave the message for redelivery
    (`request_consumer.go:238`). Splitting the status makes permanent
    product faults show up as system errors without changing delivery.
    Cost if wrong: one status label.
  - `pkg/jobprocessing/fakes_test.go`: adjust if it constructs `GipsyX`.
- Test:
  - `pkg/jobprocessing/task-engines/gipsyx-ppp-products/specs_test.go`
    (create).
  - `pkg/jobprocessing/job_engine_core_test.go`, if it exists; otherwise
    add the case in the existing core test file.

- [ ] **Step 1: Write the failing tests.**
  - `TestProductSpecsBuild`: `DefaultRegistry()` plus
    `AddTreeFS(ProductSpecs())` builds, and both `Set("gipsyx-final")` and
    `Set("gipsyx-rapid")` succeed.
  - `TestProductSpecsMatchUpstreamTestCopy`: walk `ProductSpecs()` and
    `../../../../../../../GNSSomellier-Go/internal/testspecs/gipsyx` and
    compare file bytes. That path is four levels up to `app/`, then the
    `replace` directive's `../../../`.
    Skip when the sibling checkout is absent.
  - `TestRunProductErrorStatus`, table-driven. A fake engine's
    `GetCachedProducts` returns `gnssommelier.ErrNotPublished` →
    `StatusFail`, and `errors.New("bucket denied")` → `StatusError`.
- [ ] **Step 2: Run them to confirm they fail.**
  Run: `cd app && go test ./pkg/jobprocessing/... -run 'ProductSpecs|ProductErrorStatus' -v`
  Expected: FAIL.
- [ ] **Step 3: Implement** the changes listed above. Run `go mod tidy` in
  `app/`.
- [ ] **Step 4: Run the tests.**
  Run: `cd app && go build ./... && go test ./...`
  Expected: PASS. `results_test.go` (`TestGetProductDir`,
  `TestParseSolutionQualityGNSSproducts`) is unchanged and passes.
- [ ] **Step 5: Do not commit.**

### Task 11: End-to-end check on the local stack

**Files:** none changed.

- [ ] **Step 1: Rebuild and restart the stack.**
  - Run `./run-local-docker-compose.sh start` from the gnss-ppp-processing
    root, in the background.
  - The existing workspace at
    `dev/local-workspace/APP_DIR/GNSSOMMELIER_PRODUCTS` keeps its files.
- [ ] **Step 2: Submit the earlier jobs** with the same request bodies as
  before:
  - TRCP 2026-09-17 FINAL, TRCP 2026-09-22 RAPID;
  - ALPP 2026-01-01 FINAL, ALPP 2026-01-02 FINAL.

  ALPP needs the VPN; if datasources DNS fails, ask the user to connect.
- [ ] **Step 3: Verify.**
  - Each job reaches `success`.
  - The processor logs show each date re-resolved once, because of the
    schema bump, with no product downloads from sideshow. They are
    already-present local files (Review Focus 4).
  - A second submission of TRCP 2026-09-17 logs a Lookup hit.
  - The new `pos` solutions agree with the earlier runs' to within 1 mm.
    Compare the `results` rows, or each run's `finalResult` file in the
    job work directory.
- [ ] **Step 4: Report the results**, with the job IDs and the coordinate
  differences. Do not commit.
