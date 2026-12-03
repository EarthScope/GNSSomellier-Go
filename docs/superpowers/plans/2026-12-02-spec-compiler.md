# Spec Compiler Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Compile spec YAML in stages into live, immutable objects held in generic registries. Each spec kind compiles against the registries of the kinds it depends on, and the query layer only binds values.

**Architecture:**
- `pkg/specifications` holds spec types only: strict YAML decoding, with a file and line on every named entry.
- `pkg/catalog` holds the live types, `Registry[T]`, one `CompileX` function per kind, positioned `Diagnostics`, and the `Compile` driver.
- `internal/tmpl` moves to `pkg/template`.
- `internal/catalog` shrinks to a search index built from the compiled catalog. `internal/registry` only collects files and calls the driver.
- Order of work: the new compile path is built alongside the old one (Tasks 2–7), consumers switch over in one task (Task 8), and the old path is deleted in the same task.

**Tech Stack:** Go module `github.com/EarthScope/GNSSomellier-Go`, `gopkg.in/yaml.v3`.

**Spec:** `docs/superpowers/specs/2026-12-02-spec-compiler-design.md`

## Global Constraints

- No commits, branches or worktrees. This is the user's standing rule and replaces every commit step.
- Search, planning and download results must not change: offering order, pin groups, filename matching and ranking.
- **Set digests must stay byte-identical.** Task 0's golden test is the guard and must pass after every task.
- Layering, enforced in `internal/archtest`:
  - `pkg/template` is rank 0, `pkg/specifications` rank 1, `pkg/catalog` rank 2.
  - All three are pure core.
- Compiled objects are immutable. Every accessor returns copies of slices and maps.
- `go test ./...` passes after every task. Tests may change only where they assert exact error text (now `file:line: msg`) or use APIs this plan deletes.
- `gnss-ppp-processing/app` must build after Task 8: `cd ../USGS_GNSS/gnss-ppp-processing/app && go build ./... && go test ./pkg/jobprocessing/...`.
- Diagnostic format: `Diagnostic{Pos Pos; Msg string}`, rendered `file:line: msg`, or `file: msg` when Line is 0. `Diagnostics` implements `error` by joining its entries sorted by (File, Line).

## Review Focus

1. **A spec file edited so one entry is a duplicate of another in a different file.** The diagnostic names both positions. Task 3 (`Registry.Add`) tests it.
2. **A filename placeholder that is a typo of a declared parameter (`{SSSSS}`).** Compilation fails at the product's file:line. Task 5 tests it.
3. **The `GNSSOMMELIER_SPECS` override tree compiled after the embedded tree.** Declaration order, and therefore offering order, follows file add order. Task 8 tests that the order is stable across two builds.
4. **A caller mutates a returned `Offering.Parameters()` or `Product.Pins()`.** Later results are unchanged. Task 6 tests it.
5. **A set whose products share one layout home.** The digest is de-duplicated exactly as `resolve.NewSet` does today. Task 0's golden test plus Task 7's equality test cover it.

---

### Task 0: Golden set digests

**Files:** Create `internal/registry/digest_golden_test.go`.

- [ ] **Step 1:** Write `TestSetDigestsGolden`.
  - Build a registry from `DefaultRegistry` plus `testspecs.GipsyX()`, using the same composition as the existing registry tests.
  - Collect `Set(name).Digest` for every set name.
  - Assert equality with a map literal. Fill the literal by running the test once with the current code and pasting the printed values.
- [ ] **Step 2:** `go test ./internal/registry -run Golden`. Expected: PASS against the current code. This test must never be edited after this step.

### Task 1: `internal/tmpl` → `pkg/template`

**Files:**
- Move `internal/tmpl/*` to `pkg/template/` (package `template`).
- Update every importer; the qualifier `tmpl.` becomes `template.`.
- In `internal/archtest/arch_test.go`, replace `internal/tmpl` with `pkg/template` at rank 0 and in `core`.

- [ ] **Step 1:** Move the files, then rewrite imports and qualifiers. Some files also import `text/template`; there, alias the new package `gtemplate`.
- [ ] **Step 2:** `go build ./... && go test ./...`. Expected: all ok.

### Task 2: Spec types carry positions; sets carry raw bytes

**Files:**
- Modify every loader in `pkg/specifications`.
- Add `pkg/specifications/pos.go`.
- Test: `pkg/specifications/pos_test.go`.

**Interfaces — produces:**
- `type Pos struct{ File string; Line int }` with `func (p Pos) String() string` (`file:line`, or `file` when Line is 0).
- A `Pos` field (`yaml:"-"`) on every named entry:
  - `Parameter`, filled in by `LoadParameters` from each key's node line;
  - each `FormatVariant`;
  - each `ProductBinding`;
  - `CenterSpec`, `Server` and `CenterProduct`;
  - `CacheCollection`;
  - `DependencySpec`, at line 1.
- `DependencySpec.Raw []byte` (`yaml:"-"`), set by the loader to the file's bytes.
- Spec-only renames in this task:
  - Format and product parameter references become `type FieldRef struct{Name, Pattern, Description string; Pos Pos}` (yaml `name`/`pattern`/`description`).
  - `FormatVariant.Parameters` becomes `[]FieldRef`.
  - Spec `Parameter` keeps `Name, Pattern, Description, Derivation, Pos` and loses `Value`/`Values`.

  These break `LinkProducts`/`LinkCenters`. In this task, change those two functions just enough to build: convert each `FieldRef` to an inherited spec value inside them, keeping today's result. They are deleted in Task 8.

- [ ] **Step 1: Write `TestPositions`.**
  - `LoadParameters` on embedded `meta/meta_spec.yaml`: entry `DDD` has `Pos.Line > 0` and `Pos.File == "meta/meta_spec.yaml"`.
  - `LoadFormats`: `RINEX/2/observation` has `Line > 0`.
  - `LoadCenter("centers/cddis_config.yaml")`: every product and server has `Line > 0`.
  - A set loaded from `testspecs` has `Raw` equal to the file bytes.
- [ ] **Step 2:** Run it. Expected: FAIL, because `Pos` doesn't exist.
- [ ] **Step 3:** Implement. The approach is left to the builder: a custom `UnmarshalYAML` taking `n.Line`, or a node walk.
- [ ] **Step 4:** `go test ./...`. Expected: all ok, and Task 0's golden digests unchanged.

### Task 3: `Registry[T]` and Diagnostics

**Files:** Create `pkg/catalog/registry.go`, `pkg/catalog/diagnostic.go` and their `_test.go` files.

**Interfaces — produces:**
```go
type Diagnostic struct{ Pos specifications.Pos; Msg string }
type Diagnostics []Diagnostic
func (d Diagnostics) Err() error          // nil when empty; otherwise an error whose Error() is the sorted, newline-joined entries
func Errorf(at specifications.Pos, format string, args ...any) Diagnostic

type Registry[T any] struct{ /* unexported */ }
func NewRegistry[T any](kind string) *Registry[T]            // kind names the entry kind in messages, e.g. "product"
func (r *Registry[T]) Add(name string, v T, at specifications.Pos) *Diagnostic // duplicate → "duplicate <kind> <name> (first defined at <pos>)" at the new pos
func (r *Registry[T]) Get(name string) (T, bool)
func (r *Registry[T]) Names() []string                       // declaration order
func (r *Registry[T]) Len() int
```

- [ ] **Step 1: Tests.**
  - Add `a`, `b`, then `a` again at another position. The third `Add` returns a diagnostic whose message contains both positions. `Names()` is `[a b]` and `Get("a")` returns the first value.
  - `Diagnostics{at f2:3, at f1:9, at f1:2}.Err().Error()` lists them as `f1:2`, `f1:9`, `f2:3`, one per line.
  - `Diagnostics(nil).Err()` is nil.
- [ ] **Step 2:** Run. Expected: FAIL, because the types are undefined.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run. Expected: PASS.

### Task 4: Live `Parameter` and `CompileParameters`

**Files:**
- Create `pkg/catalog/parameter.go` and `pkg/catalog/compute.go`. Copy `computeFns`, `gpsWeek`, `refFrame` and the other date helpers from `internal/catalog/fields.go`. The originals are deleted in Task 8.
- Test: `pkg/catalog/parameter_test.go`.

**Interfaces — produces:**
```go
type Parameter struct{ /* unexported; immutable */ }
func (p Parameter) Name() string
func (p Parameter) Pattern() string
func (p Parameter) Description() string
func (p Parameter) Computed() bool
func (p Parameter) Compute(t time.Time) string   // "" when not computed
func (p Parameter) Match(v string) bool          // full match of the pattern; true when the pattern is empty
type Parameters struct{ *Registry[Parameter] }
func (ps Parameters) Bind(t time.Time) template.Values // every computed field, in UTC; same values as internal/catalog.Fields.Bind
func CompileParameters(specs []*specifications.ParameterSpec) (Parameters, Diagnostics)
```

Diagnostics:
- a duplicate name, at the second position;
- `derivation: computed` with no compute function: `field X is declared computed but has no compute function`.

- [ ] **Step 1: Tests.**
  - On the embedded meta specs: `DDD.Compute(2026-02-14) == "045"`. `Bind` equals `internal/catalog.Fields.Bind` for the same date, comparing the full map.
  - `SSSS.Match("ALIC")` is true and `SSSS.Match("ALICE")` is false.
  - A duplicate across two specs gives one diagnostic naming both files.
  - An unknown computed field gives a diagnostic.
- [ ] **Step 2:** Run. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run. Expected: PASS.

### Task 5: Live `Format` and `Product`

**Files:**
- Create `pkg/catalog/format.go` and `pkg/catalog/product.go`.
- Test: `pkg/catalog/product_test.go`.

**Interfaces — produces:**
```go
type Format struct{ /* variant: unexported */ }
func (f Format) Name() string; func (f Format) Version() string; func (f Format) Variant() string
func (f Format) Parameters() []Parameter            // copies; the format's overrides applied
func (f Format) Parameter(name string) (Parameter, bool)
func (f Format) Filename() template.Template
func CompileFormats(specs []*specifications.FormatSpec, params Parameters) (*Registry[Format], Diagnostics) // key "format/version/variant"

type Product struct{ Format /* embedded */ ; /* unexported */ }
func (p Product) ID() string; func (p Product) Description() string; func (p Product) Binding() int
func (p Product) Pins() map[string]string            // copy: literal constraints
func (p Product) Pattern(field string) string        // effective: product constraint, then format override, then parameter
func (p Product) Key() string                        // ID/version/variant, as internal/catalog.Product.Key
type Products struct{ *Registry[[]Product] }         // key product ID; value = variants in binding order
func CompileProducts(specs []*specifications.ProductSpec, formats *Registry[Format], params Parameters) (Products, Diagnostics)
```

Rules:
- They are the ones `LinkProducts` applies today: default version `"1"` and variant `"default"`, `IsPattern` splitting constraints into pins and patterns, and `file_templates` overriding the filename.
- New at compile time:
  - Every filename placeholder must be a declared parameter, or pinned or patterned by the product. Otherwise it's a diagnostic at the binding's position.
  - A format `FieldRef` naming an undeclared parameter keeps only its own fields, as today.

- [ ] **Step 1: Tests**, on the embedded specs plus the inheritance cases ported from `pkg/specifications/inherit_test.go`:
  - The format overrides a description.
  - The product narrows a pattern twice.
  - A pin.
  - A constraint that adds an unlisted parameter.
  - A filename override.
  - The same variant bound twice with different constraints gives two distinct `Product`s with different `Binding()`.
  - Review Focus 2: `{SSSSS}` in a product `file_templates` gives a diagnostic at that product file and line.
  - For every product ID and variant, `Pattern(f)` for each filename field equals `internal/catalog.Product.Pattern(f)` on the same specs.
- [ ] **Step 2:** Run. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run. Expected: PASS.

### Task 6: Live `Center` and `Offering`

**Files:**
- Create `pkg/catalog/center.go`.
- Test: `pkg/catalog/center_test.go`.

**Interfaces — produces:**
```go
type Offering struct{ Product /* embedded */ ; /* unexported */ }
func (o Offering) ID() string                 // offering id; shadows Product.ID — use o.Product.ID() for the product
func (o Offering) Center() string; func (o Offering) Server() specifications.Server
func (o Offering) Directory() template.Template; func (o Offering) Checksum() string
func (o Offering) Pinned() []string           // copy; declaration order
func (o Offering) Values(field string) []string // copy; the values the center serves
func (o Offering) Combinations() []map[string]string // same semantics as specifications.Offering.Combinations today
func (o Offering) Pos() specifications.Pos
type Center struct{ /* unexported */ }
func (c Center) ID() string; func (c Center) Name() string; func (c Center) Description() string; func (c Center) Website() string
func (c Center) Servers() []specifications.Server; func (c Center) Offerings() []Offering // copies, declaration order
func CompileCenters(specs []*specifications.CenterSpec, products Products, params Parameters) (*Registry[Center], Diagnostics)
```

Rules: exactly those in `specifications.LinkCenters` and `CenterProduct.Offer` today:
- extends;
- the server and offering namespaces;
- available;
- unknown server or product;
- missing directory;
- the version filter;
- de-duplicated values in declared order;
- pattern pins;
- dropping a variant whose product pin the center excludes.

- [ ] **Step 1: Tests.**
  - Port `TestLinkCentersInheritsProducts`.
  - On the embedded specs, for every center, the sequence of (offering ID, product ID, binding, pinned, values) equals that of `specifications.LinkCenters` on the same specs, in the same order. This pins search order before the switch.
  - Review Focus 4: mutating `Offerings()[0].Pinned()` or `Product.Pins()` leaves later results unchanged.
- [ ] **Step 2:** Run. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run. Expected: PASS.

### Task 7: Live `Layout` and `Set`

**Files:**
- Create `pkg/catalog/layout.go` and `pkg/catalog/set.go`.
- Test: `pkg/catalog/set_test.go`.

**Interfaces — produces:**
```go
type Home struct{ Layout, Collection string; Directory template.Template; KeepCompressed bool }
type Layout struct{ /* unexported */ }
func (l Layout) Name() string
func (l Layout) Home(productID string) (Home, bool)
func (l Layout) Spec() *specifications.CacheSpec   // workspace still reads collections
type Layouts struct{ *Registry[Layout] }
func (ls Layouts) Home(productID string) (Home, bool) // across all layouts; a product in two collections is a compile diagnostic
func CompileLayouts(specs []*specifications.CacheSpec, products Products) (Layouts, Diagnostics)

type Dependency struct{ Product string; Required bool; Constraints map[string]string; Preferences []specifications.Preference }
type Set struct{ /* unexported */ }
func (s Set) Name() string; func (s Set) Digest() string; func (s Set) Source() string
func (s Set) Dependencies() []Dependency // copies, declaration order
func CompileSets(specs []*specifications.DependencySpec, products Products, layouts Layouts, centers *Registry[Center], params Parameters) (*Registry[Set], Diagnostics)
```

Rules:
- Layouts use the checks in `registry.checkLayouts` today.
- Sets use the checks in `registry.checkSet` today, with identical meaning.
- The digest is the `resolve.NewSet` algorithm, unchanged, over `spec.Raw` and the homes of the set's dependency products.
- Copy the existing `Dependency`/`Preference` fields from `specifications.DependencySpec`. If the field names differ, mirror the spec exactly.

- [ ] **Step 1: Tests.**
  - For every set in `testspecs` plus the embedded specs, `CompileSets(...).Get(name).Digest()` equals `registry.Catalog.Set(name).Digest`. This is the current-path equality check.
  - Each `checkSet` fault case from `internal/registry`'s tests, ported, gives a diagnostic at the set file.
- [ ] **Step 2:** Run. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run. Expected: PASS, and Task 0 still passes.

### Task 8: Driver and switch-over

**Files:**
- Create `pkg/catalog/compile.go`.
- Rewrite `pkg/catalog/catalog.go`.
- Shrink `internal/catalog` to the index.
- Modify `internal/registry`, `internal/workspace`, `internal/resolve`, `internal/client`, `cmd/gnssommelier/mirror.go`, `gnssommelier.go`, `registry.go`, `internal/archtest`.
- Delete `specifications.LinkProducts`, `LinkCenters`, `Product`, `Offering`, `AnalysisCenter`, `Inherit`, `Constrain`, `indexParameters`; `resolve.LoadSet`, `LoadSetFS`, `NewSet`, `LayoutEntry`; and `registry.checkLayouts` and `checkSet`.
- Port or delete their tests.

**Interfaces:**
```go
type Sources struct{ Parameters []*specifications.ParameterSpec; Formats []*specifications.FormatSpec; Products []*specifications.ProductSpec; Centers []*specifications.CenterSpec; Layouts []*specifications.CacheSpec; Sets []*specifications.DependencySpec }
func Compile(src Sources) (*Catalog, error) // error is Diagnostics.Err(); nil catalog when any diagnostic
// Catalog keeps: Centers() []Center (sorted by ID), Center(id), Offerings(center, product) []Offering,
// Products() []string, Product(id) []Product; adds Parameters() Parameters, Formats(), Layouts() Layouts,
// Set(name) (Set, bool), Sets() []string, LinkedCenters() []Center (declaration order).
```

Stage gating (design: "When a stage is skipped"):

| Stage | Runs when these stages had no diagnostics |
|---|---|
| Parameters | always |
| Formats | Parameters |
| Products | Parameters, Formats |
| Centers | Parameters, Products |
| Layouts | Products |
| Sets | Products, Layouts, Centers |

Switch-over:
- `internal/catalog`: `func NewIndex(c *pkgcatalog.Catalog) (*Catalog, error)`. It keeps its exported methods and types (`Product`, `Offering`, `Center`, `Fields`, `Classify`, `Stats`, `Declared`) with today's meaning, built from compiled objects. `Fields` wraps `Parameters`. `Build` and `Options` are deleted and their tests moved to `pkg/catalog`.
- `internal/registry.Build`: calls `pkgcatalog.Compile`, then `internalcatalog.NewIndex`. `registry.Catalog.Set` returns `*pkgcatalog.Set`.
- `internal/workspace.Register(alias, base string, layouts []pkgcatalog.Layout, idx *catalog.Catalog)`.
- `internal/resolve`: uses `*pkgcatalog.Set` and its `Dependencies()`.
- Root: `type Set = pkgcatalog.Set`, used by pointer as today. `Catalog.Offerings()` returns `*pkgcatalog.Catalog`.

- [ ] **Step 1: Tests.**
  - Port `TestCatalogOfferings` (root).
  - Add `TestCompileOrderStable` (Review Focus 3): compile the embedded tree plus `testspecs` twice and compare the full offering sequence.
  - Add `TestStageGating`: a format fault yields no product, center or set diagnostics, while a layout fault still yields center diagnostics.
- [ ] **Step 2:** Run. Expected: FAIL.
- [ ] **Step 3:** Implement the driver, switch the consumers, and delete the old path.
- [ ] **Step 4:** `go vet ./... && go test ./...`. Expected: all ok, including Task 0 unchanged and `internal/plan`/`discover`/`client` tests unmodified.

### Task 9: Verify

- [ ] **Step 1:** `gofmt -l .` prints nothing, and `go vet ./...` is clean.
- [ ] **Step 2:** `go test -race ./...` is all ok.
- [ ] **Step 3:** Run `cd ../USGS_GNSS/gnss-ppp-processing/app && go build ./... && go test ./pkg/jobprocessing/...`. Expected: ok.
- [ ] **Step 4:** `grep -rn "LinkProducts\|LinkCenters\|internal/tmpl\|resolve.NewSet" --include='*.go' .` finds nothing.
- [ ] **Step 5:** Update the README package table: add `pkg/template` and change the roles of `pkg/catalog` and `internal/catalog`.
