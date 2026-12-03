# pkg/defaults API

The quick way in: the built-in YAML specifications compiled into a catalog, and an `App` over them, with nothing to configure. The specifications themselves are embedded data in `pkg/defaults/specs`.

This page lists what the packages export. The full reference, with every doc comment, is printed by `go doc`.

## Package defaults

- **Import path:** `github.com/EarthScope/GNSSomellier-Go/pkg/defaults`
- **Source:** `pkg/defaults`
- **Full reference:** `go doc -all ./pkg/defaults`

Package `defaults` sits above `pkg/app` and may use everything beneath it. The packages below take what they need as arguments and know nothing of the built-in specifications, so a program that brings its own catalog does not need this package: it calls `app.New` with that catalog. The built-in dependencies are `gipsyx-final`, `gipsyx-rapid`, `pride-pppar`, `pride-pppar-final` and `pride-pppar-realtime`.

```go
a, err := defaults.App(app.Options{BaseDir: "/data/gnss"})
if err != nil {
	log.Fatal(err)
}
defer a.Close()

fmt.Println(a.Dependencies())
// [gipsyx-final gipsyx-rapid pride-pppar pride-pppar-final pride-pppar-realtime]
```

| Name | Description |
|---|---|
| `const SpecsEnv = "GNSSOMMELIER_SPECS"` | Names a directory of specifications that `App` uses in place of the built-in ones. |
| `func App(o app.Options) (*app.App, error)` | An App over the built-in catalog, with the built-in dependencies already added. When `$GNSSOMMELIER_SPECS` is set it is an App over the specifications in that directory instead, with no dependencies added. |
| `func Catalog() (*catalog.Catalog, error)` | The catalog compiled from the built-in specifications. It is compiled once and shared; a `Catalog` is read-only. |
| `func LoadCatalog(dir string) (*catalog.Catalog, error)` | Compiles the specifications in `dir`, a tree laid out like the built-in ones: `meta/`, `query/`, `formats/`, `products/`, `centers/` and `cache/`, with every `*.yaml` file in each folder read. It replaces the built-in specifications whole, so the tree must hold at least one file in each of `meta/`, `formats/` and `products/`. |
| `func Sources() (catalog.Sources, error)` | The built-in specifications, decoded but not compiled, for a caller that wants to add specs of its own before compiling. Each call returns a fresh `Sources`. |
| `func Dependencies() ([]*specifications.Dependency, error)` | The built-in dependencies, sorted by file name. Each call returns fresh values. |
| `func HealthFile() string` | The default place to remember servers that failed to answer between runs: `gnssommelier/hosts.json` under the user cache directory (`os.UserCacheDir`), or `""` when the platform has none. An App does not use it unless it is passed as `app.Options.Network.HealthFile`. |

Tuning values with a single owner stay with that owner and are not repeated here: `catalog.DefaultMaxConns`, `search.DefaultHedgeDelay`, `fetch.DefaultStagingBytes` and the timeouts in `network.Options`.

## Package specs

- **Import path:** `github.com/EarthScope/GNSSomellier-Go/pkg/defaults/specs`
- **Source:** `pkg/defaults/specs`
- **Full reference:** `go doc -all ./pkg/defaults/specs`

Package `specs` holds the YAML specifications the catalog is built from, embedded so a compiled program needs nothing on disk. The package's doc comment records that most files are a vendored copy of `gpm-specs`, the Python project's spec data. The files with `gipsyx` in their name, the `query/` folder (readable names for parameters) and the `dependencies/` folder are this module's own. `catalog.Sources.AddTreeFS` reads every folder except `dependencies/`, which is not part of a catalog; `defaults.Dependencies` reads that one. The package is data: it imports nothing beyond `embed`.

| Name | Description |
|---|---|
| `var FS embed.FS` | Holds `meta/`, `query/`, `formats/`, `products/`, `centers/`, `cache/` and `dependencies/`. |

| Folder | Kind of spec | Loaded by |
|---|---|---|
| `meta/` | Parameters: the fields filenames are made of | `specifications.LoadParameters` |
| `query/` | Readable names for parameters and their values | `specifications.LoadQueryNames` |
| `formats/` | Formats: filename shapes | `specifications.LoadFormats` |
| `products/` | Products: which formats each product comes in | `specifications.LoadProducts` |
| `centers/` | Centers: who serves which product, and where | `specifications.LoadCenter` |
| `cache/` | Layouts: where products are stored locally | `specifications.LoadCache` |
| `dependencies/` | Dependencies: products a processing task needs together | `specifications.LoadDependencyFS` |
