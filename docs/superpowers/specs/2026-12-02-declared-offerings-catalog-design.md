# Declared offerings in `pkg/catalog` — short design

Approved 2026-12-02.

## Intent

A caller can see the complete set of offerings the specs declare for every analysis center: each product variant, the server and directory, and the field values the center serves. They see it through a public Catalog, without touching the network. The scope is showing what the specs already declare. Expanding spec coverage to everything the centers actually publish is out of scope.

## Goals

- A public `pkg/catalog` package that builds the declared view from `pkg/specifications` and answers questions about centers, offerings and products.
- Each offering expands to the concrete combinations of pinned field values the center serves.
- Linking happens once: the search catalog (`internal/catalog`) builds from the same result.
- Callers starting from `gnssommelier.Registry.Build` reach the same view.

## Non-goals and anti-goals

- No change to search, planning or download behaviour.
- No discovery of offerings from server listings, and no new center specs.
- `internal/catalog` stays internal. Its compiled templates and matcher must not leak into a public package.

## Approaches considered

1. **New `pkg/catalog` over the `pkg/specifications` types (chosen).** It returns `specifications.AnalysisCenter`, `Offering` and `Product` directly, so callers see the inheritance chain (Parameter → Format → Product → Offering). It ties the public API to those struct shapes, a commitment already made by moving them into `pkg/`.
2. **Move `internal/catalog` to `pkg/catalog`.** Rejected: it would export types built on `internal/tmpl`, which callers cannot name, and would make search internals public API.
3. **Flat summary types in the root package.** Rejected: it would be a second model that copies the specs and loses the inheritance.

## Design

- **`pkg/catalog`**, at architecture rank 2 (pure core: no network, subprocesses, signals or adapters). It imports only `pkg/specifications`.
  - `Build(params []*ParameterSpec, formats []*FormatSpec, products []*ProductSpec, centers []*CenterSpec) (*Catalog, error)`. It runs `LinkProducts` and `LinkCenters` once and joins every fault into the error. When products fail to link, centers are not linked, matching current `internal/catalog.Build` behaviour.
  - `Centers() []specifications.AnalysisCenter`, sorted by ID.
  - `Center(id string) (specifications.AnalysisCenter, bool)`.
  - `Offerings(center, product string) []specifications.Offering`. An empty argument matches any. Results are in center order, then declaration order.
  - `Products() []string` (sorted IDs) and `Product(id string) []specifications.Product`, with variants in binding order.
  - The Catalog is read-only after Build and safe for concurrent use.
- **`specifications.Offering.Combinations() []map[string]string`** gives the cartesian product of the `Values` of each `Pinned` parameter, in `Pinned` order. An offering with no pins yields one empty map.
- **`internal/catalog.Build`** builds the `*pkg/catalog.Catalog` itself and resolves from it rather than linking again. It exposes the result as `Declared()`. Its `Options`, behaviour and error messages stay the same, and the undeclared-field check stays in `internal/catalog`. (This is a planning-time refinement: the caller no longer hands the built catalog in. It keeps the `Options` callers and tests unchanged and still links once.)
- **`internal/registry`** reaches the declared view through `registry.Catalog.Products.Declared()`.
- **Root `gnssommelier.Catalog`** gains `Offerings() *catalog.Catalog`, which returns the declared view.
- **`internal/archtest`** adds `pkg/catalog` at rank 2 and to the core list.

## Tests

- Build from the embedded specs. Each center's offering count must equal what an independent count of its YAML gives: available entries times admitted variants, minus conflicts.
- `Offerings` filters by center, by product, by both, and by neither.
- `Combinations` on a CDDIS orbit offering expands its `SMP` values in declared order. With no pins it yields one empty combination.
- The existing suite passes unchanged, which shows search behaviour is untouched.

## Left to the builder

- Whether the counting test reads the YAML independently or uses fixtures, as long as it does not re-run the code under test.
- Internal helper names and the file layout inside `pkg/catalog`.
