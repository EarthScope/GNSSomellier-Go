# Documentation Index

Master table of contents for the GNSSomellier-Go repository
(Go module `github.com/EarthScope/GNSSomellier-Go`).

---

## Top-level

| Document | Description |
|---|---|
| [README](../README.md) | Project overview |
| [INSTALL](../INSTALL.md) | Requirements, installation, running the tests and the examples |
| [CONTRIBUTING](../CONTRIBUTING.md) | Contributing guide |

## Reference docs (`docs/`)

| Document | Description |
|---|---|
| [Overview](overview.md) | Overview of the module |
| [Architecture](architecture.md) | The layers under `pkg/` (model, adapters, services, app, defaults) |
| [Type Reference](type-reference.md) | The exported Go types, grouped by package |
| [Package Graph](package-graph.md) | The packages and how they depend on each other |
| [Config Reference](config-reference.md) | Guide to the YAML specifications |
| [Data Centers](data-centers.md) | The data centers and servers in the built-in specifications |
| [Examples](examples.md) | The runnable programs under `examples/` |
| [GNSS Products](gnss-products.md) | Global Navigation Satellite System (GNSS) products and their file formats |

## Package reference (`docs/api/`)

One page per folder under `pkg/`.

| Package | Reference | Description |
|---|---|---|
| `pkg/app` | [app](api/app.md) | High-level entry point: an `App` over a compiled catalog, and the fluent `Query` |
| `pkg/defaults` | [defaults](api/defaults.md) | The built-in specifications compiled into a catalog, and an `App` over them |
| `pkg/model` | [model](api/model.md) | The core: `specifications`, `catalog`, `template` and `query` (planning) |
| `pkg/adapters` | [adapters](api/adapters.md) | `network` (reading from data centers and object stores) and `provenance` (keeping local storage trustworthy) |
| `pkg/services` | [services](api/services.md) | `search`, `fetch` and `resolve` |

## Design notes

These files sit in `docs/` next to the reference docs. They record why the
module is built the way it is.

| Path | Topic |
|---|---|
| `docs/adr/` | Architecture decision records, one decision per file, indexed in `docs/adr/README.md` |
| `docs/layers-and-abstractions.md` | Layers, abstractions and interfaces as built |
| `docs/concerns.md` | Inventory of concerns and the package that owns each |
| `docs/domain/` | Domain glossary (`CONTEXT.md`) and domain references for products, specification files and data centers |

## Bundled specifications

The built-in YAML specifications are embedded in the module from
`pkg/defaults/specs/`.

| Path | Contents |
|---|---|
| `pkg/defaults/specs/meta/` | Parameter definitions: the fields used in filenames and directory paths |
| `pkg/defaults/specs/products/` | Product definitions |
| `pkg/defaults/specs/formats/` | Format specifications |
| `pkg/defaults/specs/centers/` | One `*_config.yaml` file per data center (16), plus `jpl_gipsyx.yaml`, which adds the native GipsyX offerings of the Jet Propulsion Laboratory (JPL) to the JPL center |
| `pkg/defaults/specs/cache/` | Local storage layouts |
| `pkg/defaults/specs/dependencies/` | The five built-in dependencies: `gipsyx-final`, `gipsyx-rapid`, `pride-pppar-final`, `pride-pppar`, `pride-pppar-realtime` |
| `pkg/defaults/specs/query/` | Readable parameter names for queries (`query_spec.yaml`) |

## Examples

Each example is a `main` package, run from the repository root with
`go run ./examples/NAME`.

| Program | Description |
|---|---|
| `examples/search` | Find a product for one day at the Crustal Dynamics Data Information System (CDDIS) and print where it is |
| `examples/plan` | Show where a query would look, without contacting any server |
| `examples/download` | Fetch a product from CDDIS into a temporary directory, then find it there |
| `examples/dependency` | Resolve a named set of products (`gipsyx-final`) for one day into a temporary directory |
| `examples/bundle` | Dry-run a dependency whose precise products must all come from the same analysis center and solution; asks every data center, so it takes about a minute |
| `examples/custom-dependency` | Load your own list of products from a YAML file (`examples/custom-dependency/my-products.yaml`) and resolve it as a dry run |
| `examples/shared-cache` | Two programs using one directory: one downloads a dependency, the other finds the files there without contacting any server |

## Dev scripts

Single-file programs under `dev/`, each run from the repository root with
`go run dev/NAME.go`. Each carries a `//go:build ignore` line, so `go build ./...`
and `go test ./...` skip them. Both contact data centers.

| Script | Description |
|---|---|
| `dev/gipsyx_dependency.go` | Resolves a built-in GipsyX dependency for one day into an existing local cache directory (`-cache`), then finds each product there with `LocalOnly` |
| `dev/pride_dependency.go` | Resolves a built-in PRIDE-PPPAR dependency for one day and prints where each product comes from; downloads nothing |
