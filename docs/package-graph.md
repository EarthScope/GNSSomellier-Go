# GNSSomellier-Go Package Dependency Graph

The import graph of the packages under `pkg/` in the module
`github.com/EarthScope/GNSSomellier-Go`. Each box is one package, grouped by
layer, and lists its main exported types and functions. An arrow from A to B
means package A imports package B. Every exported name is described in
[type-reference.md](type-reference.md).

The graph is generated from the code, not maintained by hand:

```bash
go list -f '{{.ImportPath}}: {{join .Imports " "}}' ./pkg/...
```

The arrows below are the imports that command reports between packages of
this module. Imports made only by test files are not included.

```mermaid
classDiagram
    namespace Defaults {
        class defaults {
            +App(Options) App
            +Catalog() Catalog
            +Sources() Sources
            +LoadCatalog(dir) Catalog
            +Dependencies()
            +HealthFile() string
        }
    }

    namespace Composition {
        class app {
            +App
            +Options
            +Query
            +Scope
            +Resolution
            +New(Catalog, Options) App
        }
    }

    namespace Services {
        class search {
            +Finder
            +Lister
            +Report
            +Result
            +Failure
            +Preference
            +Rank()
        }
        class fetch {
            +Fetcher
            +Outcome
            +Status
        }
        class resolve {
            +Resolver
            +Options
            +Result
            +Item
            +Bundle
            +Family
            +Choice
            +Choose()
        }
    }

    namespace Adapters {
        class network {
            +Manager
            +Options
            +Entry
            +ServerStats
            +Rewinder
        }
        class provenance {
            +Staged
            +Record
            +State
            +Check()
            +Stage()
            +Expand()
        }
    }

    namespace Model {
        class query {
            +Query
            +SearchTarget
            +Planner
            +Bindings
            +Classifier
            +Match
        }
        class catalog {
            +Catalog
            +Sources
            +Parameter
            +Format
            +Product
            +Offering
            +Center
            +Server
            +Protocol
            +Layout
            +Home
            +Compile(Sources) Catalog
        }
        class specifications {
            +ParameterSpec
            +QuerySpec
            +FormatSpec
            +ProductSpec
            +CenterSpec
            +CacheSpec
            +Dependency
            +Pos
        }
        class template {
            +Template
            +Binder
            +Values
            +Compile(raw) Template
        }
    }

    namespace Data {
        class specs {
            +FS
        }
    }

    %% Defaults
    defaults --> app
    defaults --> specs
    defaults --> catalog
    defaults --> specifications

    %% Composition
    app --> resolve
    app --> fetch
    app --> search
    app --> network
    app --> query
    app --> catalog
    app --> specifications

    %% Services
    resolve --> fetch
    resolve --> search
    resolve --> query
    resolve --> catalog
    resolve --> specifications
    fetch --> search
    fetch --> network
    fetch --> provenance
    fetch --> catalog
    fetch --> template
    search --> network
    search --> provenance
    search --> query
    search --> catalog

    %% Adapters
    network --> catalog

    %% Model
    query --> catalog
    query --> template
    catalog --> specifications
    catalog --> template
```

## Layer Summary

A package's parent folder is its layer. Imports go to the same layer or a
lower one; no arrow in the graph points up.

| Layer | Packages | Role |
|---|---|---|
| **Defaults** | `pkg/defaults` | The built-in specifications as a compiled catalog, an `App` over them with the built-in dependencies added, and the default health file path |
| **Composition** | `pkg/app` | Wiring — `App` builds one configured graph from `Options`; `Query` and `Resolution` are the fluent builders. Adds no logic of its own |
| **Services** | `pkg/services/search`, `pkg/services/fetch`, `pkg/services/resolve` | The work — `Finder` lists planned directories and ranks what it finds; `Fetcher` downloads results into a local directory; `Resolver` makes a dependency complete for a date |
| **Adapters** | `pkg/adapters/network`, `pkg/adapters/provenance` | One outside system each — `network.Manager` talks to servers and buckets; `provenance` stages, verifies and records files on local disk |
| **Model** | `pkg/model/specifications`, `pkg/model/template`, `pkg/model/catalog`, `pkg/model/query` | Pure data and computation — decoded YAML specs, path templates, the compiled `Catalog`, and planning a `Query` into `SearchTarget` values |
| **Data** | `pkg/defaults/specs` | The embedded YAML files (`FS`). Imports nothing beyond `embed` |

## Imports by Package

The same graph as a table. "Imported by" is the reverse direction.

| Package | Imports (this module) | Imported by |
|---|---|---|
| `pkg/defaults` | `app`, `specs`, `catalog`, `specifications` | — |
| `pkg/app` | `resolve`, `fetch`, `search`, `network`, `query`, `catalog`, `specifications` | `defaults` |
| `pkg/services/resolve` | `fetch`, `search`, `query`, `catalog`, `specifications` | `app` |
| `pkg/services/fetch` | `search`, `network`, `provenance`, `catalog`, `template` | `app`, `resolve` |
| `pkg/services/search` | `network`, `provenance`, `query`, `catalog` | `app`, `resolve`, `fetch` |
| `pkg/adapters/network` | `catalog` | `app`, `fetch`, `search` |
| `pkg/adapters/provenance` | — | `fetch`, `search` |
| `pkg/model/query` | `catalog`, `template` | `app`, `resolve`, `search` |
| `pkg/model/catalog` | `specifications`, `template` | `defaults`, `app`, `resolve`, `fetch`, `search`, `network`, `query` |
| `pkg/model/specifications` | — | `defaults`, `app`, `resolve`, `catalog` |
| `pkg/model/template` | — | `fetch`, `query`, `catalog` |
| `pkg/defaults/specs` | — | `defaults` |

Things the table shows:

- `specifications`, `template`, `provenance` and `specs` import no other
  package of this module.
- `network` knows only `catalog`: it is addressed with `catalog.Server` values
  and knows nothing about queries or dependencies.
- Within the services layer the imports run one way: `resolve` uses `fetch`
  and `search`, and `fetch` uses `search`.
- `search` does not need `network.Manager` itself. It lists through its own
  `search.Lister` interface, which `*network.Manager` satisfies; it imports
  `network` only for the `network.Entry` type and the `network.ErrNotFound`
  and `network.ErrServerDown` errors.

## Third-Party Modules by Package

Only four packages import anything outside the standard library.

| Package | Third-party imports |
|---|---|
| `pkg/adapters/network` | `github.com/failsafe-go/failsafe-go` (and its `retrypolicy`), `github.com/jackc/puddle/v2`, `github.com/jlaffaye/ftp`, `github.com/pkg/sftp`, `gocloud.dev` (`blob`, `blob/s3blob`, `gcerrors`), `golang.org/x/crypto/ssh`, `golang.org/x/net/html`, `golang.org/x/sync/semaphore` |
| `pkg/model/specifications` | `gopkg.in/yaml.v3` |
| `pkg/services/fetch` | `golang.org/x/sync/errgroup`, `golang.org/x/sync/semaphore` |
| `pkg/services/resolve` | `golang.org/x/sync/errgroup` |

## Programs

The runnable programs sit above the graph. All of them use only the top
layers: `defaults` and `app`, plus the `resolve` and `specifications` types
that `app`'s methods take and return.

| Program | Imports (this module) |
|---|---|
| `examples/plan` | `defaults`, `app` |
| `examples/search` | `defaults`, `app` |
| `examples/download` | `defaults`, `app` |
| `examples/dependency` | `defaults`, `app`, `resolve` |
| `examples/bundle` | `defaults`, `app`, `resolve` |
| `examples/shared-cache` | `defaults`, `app`, `resolve` |
| `examples/custom-dependency` | `defaults`, `app`, `resolve`, `specifications` |
| `dev/gipsyx_dependency.go` | `defaults`, `app`, `resolve` |
| `dev/pride_dependency.go` | `defaults`, `app`, `resolve` |

Each example is a directory with a `main.go`; run one with, for example,
`go run ./examples/search`. Each file in `dev/` is a standalone program behind
a `//go:build ignore` tag, so `go build ./...` skips it. Run one by naming the
file, for example `go run dev/gipsyx_dependency.go`.
