# Declared Offerings Catalog Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A public `pkg/catalog` exposes every offering each analysis center declares, including its concrete pinned-value combinations, and the search catalog is built from the same linked result.

**Architecture:** `pkg/catalog` (rank 2, pure) runs `specifications.LinkProducts` and `LinkCenters` once and indexes the results. `internal/catalog.Build` builds it and resolves search structures from it. The root `gnssommelier.Catalog` hands it out through `Offerings()`.

**Tech Stack:** Go 1.x module `github.com/EarthScope/GNSSomellier-Go`, `gopkg.in/yaml.v3` (tests only for independent YAML counting).

**Spec:** `docs/superpowers/specs/2026-12-02-declared-offerings-catalog-design.md`

## Global Constraints

- No commits, branches or worktrees. The user's standing rule overrides the skill's commit steps.
- Search, planning and download behaviour must not change. The existing `go test ./...` must pass unchanged, except for files this plan names.
- `pkg/catalog` imports only `pkg/specifications` and the standard library. It is rank 2 and is added to `archtest.core`.
- `internal/catalog.Options` and its error messages stay as they are.
- Public return values are copies or read-only views. Callers must not be able to mutate the catalog's state through returned slices.

## Review Focus

1. **Mutation through returned slices:** a caller appending to or editing a returned `[]Offering` or `Parameters` slice must not change later results. Task 2 tests this.
2. **Unknown center or product in a filter:** returns an empty slice with no panic and no error. Task 2.
3. **Offering with no pins:** `Combinations()` yields exactly one empty map, not none. Task 1.
4. **Center YAML entry with `available: false`:** never appears in `Offerings`. Task 2's YAML-count test covers it.
5. **Spec set with product link errors:** `pkg/catalog.Build` returns nil and an error naming the product file, and `internal/catalog.Build` reports the same messages as today. Task 3 relies on the existing `merge_test.go`.

---

### Task 1: `Offering.Combinations`

**Files:**
- Modify: `pkg/specifications/analysiscenter.go`
- Test: `pkg/specifications/inherit_test.go`

**Interfaces:**
- Produces: `func (o Offering) Combinations() []map[string]string`

- [ ] **Step 1: Write the failing tests** in `inherit_test.go`.
  - `TestOfferingCombinations`: an `Offering` with `Pinned: []string{"SMP","AAA"}` and Parameters `SMP{Values: ["15M","05M"]}` and `AAA{Values: ["XYZ","ABC"]}`. Expected result, in this order:
    1. `{SMP:15M, AAA:XYZ}`
    2. `{SMP:15M, AAA:ABC}`
    3. `{SMP:05M, AAA:XYZ}`
    4. `{SMP:05M, AAA:ABC}`

    The first `Pinned` field varies slowest.
  - `TestOfferingCombinationsNoPins`: `Offering{}` gives `[]map[string]string{{}}`, with `len == 1`.
- [ ] **Step 2:** `go test ./pkg/specifications -run Combinations`. Expected: FAIL, because `Combinations` is undefined.
- [ ] **Step 3:** Implement as an iterative cartesian product over `o.Pinned`, reading `Values` through `o.Parameter(name)`. Each map is freshly allocated.
- [ ] **Step 4:** Re-run the tests. Expected: PASS.

### Task 2: `pkg/catalog`

**Files:**
- Create: `pkg/catalog/catalog.go`
- Create: `pkg/catalog/catalog_test.go`
- Modify: `internal/archtest/arch_test.go` (add `"pkg/catalog": 2` to `layer` and `"pkg/catalog"` to `core`)

**Interfaces:**
- Consumes: `specifications.LinkProducts`, `LinkCenters`, `ParameterSpec`, `FormatSpec`, `ProductSpec`, `CenterSpec`, `AnalysisCenter`, `Offering`, `Product`, and Task 1's `Combinations`.
- Produces:
  ```go
  package catalog
  type Catalog struct{ /* unexported */ }
  func Build(params []*specifications.ParameterSpec, formats []*specifications.FormatSpec,
      products []*specifications.ProductSpec, centers []*specifications.CenterSpec) (*Catalog, error)
  func (c *Catalog) Centers() []specifications.AnalysisCenter        // sorted by ID
  func (c *Catalog) Center(id string) (specifications.AnalysisCenter, bool)
  func (c *Catalog) Offerings(center, product string) []specifications.Offering // "" = any; center order then declaration order
  func (c *Catalog) Products() []string                               // sorted IDs
  func (c *Catalog) Product(id string) []specifications.Product       // binding order
  func (c *Catalog) LinkedProducts() map[string][]specifications.Product // for internal/catalog; a copy of the map
  ```
  - `Build` semantics:
    - If `LinkProducts` reports errors, it returns `nil` and those errors joined.
    - Otherwise it links centers and returns the non-nil catalog plus the center errors joined (nil when there are none).
  - `Offerings` filters on `o.Center` and `o.Product.ID`.

- [ ] **Step 1: Write the failing tests** in `pkg/catalog/catalog_test.go`. Load the embedded specs through the `specs` package FS with the `specifications.Load*` functions, following the globbing in `internal/registry.Default`.
  - `TestDeclaredOfferingsMatchYAML`: for each `specs/centers/*.yaml`, decode independently with `yaml.v3` into `struct{ID string; Products []struct{ID string; Available *bool}}`. Collect the IDs whose `Available` is nil or true. The set of distinct `Offering.ID`s from `Offerings(center, "")` must equal that set. If a real spec entry is legitimately excluded by a pin conflict, list it in an explicit `excluded` map in the test with a comment naming the conflict.
  - `TestOfferingsFilters`:
    - `Offerings("", "")` has length equal to the sum over `Centers()` of `len(Offerings)`.
    - `Offerings("CDDIS", "")` holds only CDDIS offerings.
    - `Offerings("", "ORBIT")` holds only `Product.ID == "ORBIT"`.
    - `Offerings("CDDIS", "ORBIT")` is a non-empty subset of both.
    - `Offerings("NOPE", "")` and `Offerings("", "NOPE")` are empty and non-nil-safe.
  - `TestCDDISOrbitCombinations`: take the CDDIS `ORBIT` offering whose `SMP` values are `["05M","15M"]` (`cddis_config.yaml:44-45`). Its `Combinations()` includes both SMP values, in that order.
  - `TestReturnedSlicesAreCopies`: append to and edit the `Parameters` of an element of `Offerings("", "")`, then call `Offerings` again. The new result is unchanged.
  - `TestBuildFailsOnProductLinkError`: a product binding to an unknown format variant gives a nil `*Catalog` and an error containing the product file's `Source`.
- [ ] **Step 2:** `go test ./pkg/catalog`. Expected: FAIL to compile.
- [ ] **Step 3:** Implement `pkg/catalog/catalog.go`. Every accessor returns copies. Offerings are copied with `slices.Clone` on `Parameters`, each `Values` and `Pinned`. `Centers` and `Center` copy `Servers` and `Offerings` the same way. `Product` and `LinkedProducts` clone the products' `Parameters` too. Add the two `archtest` entries.
- [ ] **Step 4:** `go test ./pkg/catalog ./internal/archtest`. Expected: PASS.

### Task 3: Link once, and expose through the public Catalog

**Files:**
- Modify: `internal/catalog/catalog.go` (`Build`, `Catalog` struct)
- Modify: `registry.go` (root)
- Test: `registry_test.go` (root)
- Modify: `README.md` (package table: add the `pkg/catalog` row)

**Interfaces:**
- Consumes: Task 2's `catalog.Build` and `(*Catalog).LinkedProducts`, imported in `internal/catalog` under the alias `declared`.
- Produces:
  - `func (c *internalcatalog.Catalog) Declared() *declared.Catalog`
  - `func (c *gnssommelier.Catalog) Offerings() *catalog.Catalog`

- [ ] **Step 1: Write the failing test** `TestCatalogOfferings` in `registry_test.go`. `DefaultRegistry().Build()`, then `cat.Offerings().Centers()` is non-empty and contains `"CDDIS"`. `cat.Offerings().Offerings("CDDIS", "")` is non-empty.
- [ ] **Step 2:** `go test . -run TestCatalogOfferings`. Expected: FAIL, because `Offerings` is undefined.
- [ ] **Step 3:** In `internal/catalog.Build`, replace the direct `LinkProducts` and `LinkCenters` calls:
  1. Call `declared.Build(o.Params, o.Formats, o.Products, o.Centers)`.
  2. If it returns nil, return nil with the field errors plus its error.
  3. Otherwise run `resolveProducts(decl.LinkedProducts())`. If that returns errors, return nil with the field errors plus those errors. Center errors are dropped in this case, as today.
  4. Otherwise append `decl`'s error, then call `resolveCenters(decl.Centers(), resolved)`.
  5. Store `decl` on the struct, and add `Declared()`.

  In the root `registry.go`, add `Offerings()`, which returns `c.c.Products.Declared()`.
- [ ] **Step 4:** `go test . -run TestCatalogOfferings`. Expected: PASS.

### Task 4: Verify

- [ ] **Step 1:** `gofmt -l .` prints nothing. `go vet ./...` is clean.
- [ ] **Step 2:** `go test ./...`. Every package passes, `internal/catalog/merge_test.go` unchanged.
- [ ] **Step 3:** `cd ../USGS_GNSS/gnss-ppp-processing/app && go build ./...` succeeds.
