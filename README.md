# GNSSomellier-Go

![GNSSomellier-Go](docs/image.png)

Automated retrieval and management of [IGS](https://igs.org/) analysis center
products for Precise Point Positioning (PPP). Provides a Go library for
product discovery, dependency resolution, and download across 16 configured
analysis and data centers, plus runnable example programs (`examples/`) for
common workflows. A Go port of the core library of
[GNSSommelier](https://github.com/EarthScope/GNSSommelier).

## Contents

- [Motivation](#motivation)
- [Packages](#packages)
- [Documentation](#documentation)
- [Supported products](#supported-products)
- [Supported analysis centers & servers](#supported-analysis-centers--servers)
- [Quick start](#quick-start)
- [Examples](#examples)
- [Project structure](#project-structure)
- [Requirements](#requirements)
- [References](#references)
- [Contributing](#contributing)
- [License](#license)

## Motivation

Running PPP, or PPP with ambiguity resolution (PPP-AR), requires a set of
auxiliary products: precise orbits (SP3), satellite clocks (CLK), code/phase
biases (BIA), Earth rotation parameters (ERP), ionosphere maps (IONEX),
troposphere models, and antenna calibrations (ATX). These files are scattered
across FTP, FTPS, SFTP and HTTPS servers and object stores maintained by
different IGS analysis centers, each with its own directory layout, naming
convention, and update cadence.

**GNSSomellier-Go** eliminates the manual bookkeeping. Given a date and a
*dependency* — a YAML file that names the products some processing needs
together — it finds every required product across the registered centers,
downloads and decompresses the files into a structured local cache directory,
and writes a provenance record beside each file saying where it came from.

Resolving is idempotent. Every product is looked for in the cache directory
first, so resolving a date that is already complete lists local directories
and contacts no server. There are no lock files or manifests: the files on
disk are the record of what has been done.

## Packages

One Go module, `github.com/EarthScope/GNSSomellier-Go`. Its packages are
arranged in layers by folder (`defaults` over `app` over `services` over
`adapters` over `model`), and no package imports from a layer above its own:

| Package | Purpose |
|---|---|
| `pkg/defaults` | The bundled specifications compiled into a catalog, and an `App` over it with nothing to configure |
| `pkg/defaults/specs` | The YAML specifications, embedded in the binary: products, formats, parameters, centers, cache layouts, dependencies, and readable query names |
| `pkg/app` | The entry point: `App`, the fluent `Query` builder, and the fluent `Resolution` builder |
| `pkg/services/search` | Finds a query's files on the servers: mirrors, hedging, matching, ranking |
| `pkg/services/fetch` | Staged, verified download into the local cache directory |
| `pkg/services/resolve` | Makes a dependency complete for a date |
| `pkg/adapters/network` | FTP, FTPS, SFTP, HTTP(S), S3, and local-file access; per-server connection limits, retries, and server health |
| `pkg/adapters/provenance` | The per-file provenance records |
| `pkg/model/catalog` | Compiles the specifications into a read-only `Catalog` |
| `pkg/model/query` | Plans a query into search targets: directories to list and filenames to match |
| `pkg/model/specifications` | The types the YAML decodes into; loads dependency files |
| `pkg/model/template` | Filename and directory templates with `{FIELD}` placeholders: render and match |

### pkg/defaults and pkg/defaults/specs

The quick way in. `defaults.App(options)` returns an `App` over the bundled
specifications with the five built-in dependencies already added
(`gipsyx-final`, `gipsyx-rapid`, `pride-pppar`, `pride-pppar-final`,
`pride-pppar-realtime`). `defaults.Catalog()` returns the compiled catalog on
its own. The specifications are data: adding a center or a product type is a
YAML edit under `pkg/defaults/specs` (and a rebuild, since the files are
embedded), not a code change. A caller with its own specifications can replace
the bundled set (`defaults.LoadCatalog(dir)`, or the `GNSSOMMELIER_SPECS`
environment variable, in which case `defaults.App` adds no dependencies) or
add a tree on top of it (`defaults.Sources()`, then `AddTreeFS` and
`catalog.Compile`).

### pkg/app

`App` wires the packages beneath it together and adds no logic of its own. It
answers two kinds of question:

- `a.Query()` starts a search for one product. Narrow it with `ForProduct`,
  `On` or `OnRange`, `Where`, `Prefer` and `FromHostSources`, then run it with
  `Search`, `Download` or `Targets`.
- `a.Dependency(name)` starts the resolution of a named dependency. Give it a
  date with `On` and run it with `Resolve`.

Both builders are values: every method returns a new builder, so a partly
built query can be kept and reused.

### pkg/services, pkg/adapters, pkg/model

`pkg/model` holds the domain and does no network I/O. `pkg/adapters` is the
only place that talks to a server. `pkg/services` orchestrates the two. Each
of these packages is usable without `App`.

### What is not ported

The Python project's `gpm-cli` command-line tool and its `pride-ppp`
processing package have no counterpart here. The built-in `pride-pppar*`
dependencies fetch the products a PRIDE-PPPAR run needs; running `pdp3` is
left to the caller. There is no user configuration file: an `App` is
configured with `app.Options` in code.

## Documentation

See [`docs/INDEX.md`](docs/INDEX.md) for a full table of contents. Key docs:

| Document | Description |
|---|---|
| [Overview](docs/overview.md) | What the module is for and how it behaves |
| [Architecture](docs/architecture.md) | The layers under `pkg/` (model, adapters, services, app, defaults) |
| [Type Reference](docs/type-reference.md) | The exported Go types, grouped by package |
| [Package Graph](docs/package-graph.md) | The packages and how they depend on each other |
| [Config Reference](docs/config-reference.md) | Guide to the YAML specifications |
| [Data Centers](docs/data-centers.md) | The data centers and servers in the built-in specifications |
| [Examples](docs/examples.md) | The runnable programs under `examples/` |
| [GNSS Products](docs/gnss-products.md) | GNSS products and their file formats |

Per-package pages are under `docs/api/`: [app](docs/api/app.md),
[defaults](docs/api/defaults.md), [model](docs/api/model.md),
[adapters](docs/api/adapters.md) and [services](docs/api/services.md).

## Supported products

The 27 product IDs in the bundled catalog, as `defaults.Catalog()` reports
them. The ID is what `ForProduct` and a dependency's `spec:` key take.
*Format* is the catalog's format name; `PRODUCT` is the IGS long product
filename. *Offered by* lists the centers with an offering for the product; a
product with none is defined but cannot be searched for on any server.

| Product | Format | Description | Offered by |
|---|---|---|---|
| `ORBIT` | PRODUCT | Precise satellite ephemerides (SP3) | BKG, CDDIS, COD, ESA, GFZ, GRGS, IGS, JPL, KASI, NRCan, TUG, WUM |
| `CLOCK` | PRODUCT | Satellite and receiver clock corrections (CLK) | BKG, CDDIS, COD, ESA, GFZ, GRGS, IGS, JPL, KASI, NRCan, TUG, WUM |
| `BIA` | PRODUCT | Differential code and phase biases (BIA) | BKG, CAS, CDDIS, COD, ESA, GRGS, IGS, JPL, KASI, NRCan, TUG, WUM |
| `ERP` | PRODUCT | Earth rotation parameters | BKG, CDDIS, COD, ESA, GFZ, GRGS, IGS, JPL, KASI, NRCan, TUG, WUM |
| `ATTOBX` | PRODUCT | Satellite orbit and attitude in ORBEX format (OBX) | CDDIS, COD, GRGS, IGS, KASI, TUG, WUM |
| `IONEX` | PRODUCT | Global ionosphere TEC maps | BKG, CAS, CDDIS, COD, ESA, IGS, JPL, KASI, WUM |
| `SINEX` | PRODUCT | Weekly station coordinate solutions and Earth orientation estimates (SNX) | BKG, CDDIS, COD, ESA, EUREF, GFZ, GRGS, IGS, JPL, KASI, NRCan |
| `TROP` | PRODUCT | Troposphere SINEX: zenith total delay and gradients per station (TRO) | CDDIS, COD, GFZ, IGS, JPL |
| `RNX3_BRDC` | RINEX 3 | Merged broadcast ephemerides (navigation) | BKG, CDDIS, IGS, KASI, WUM |
| `RINEX_OBS` | RINEX 2, 3, 4 | GNSS observations recorded by receivers | — |
| `RINEX_NAV` | RINEX 2, 3, 4 | Broadcast satellite ephemerides and clock parameters | — |
| `RINEX_MET` | RINEX 2, 3, 4 | Meteorological data from GNSS stations | — |
| `ATTATX` | ANTENNAE | Antenna phase center offsets and variations (ANTEX) | IGS |
| `VMF` | VIENNA_MAPPING_FUNCTIONS | Vienna Mapping Functions tropospheric grids | VMF |
| `OROGRAPHY_1X1` | VIENNA_MAPPING_FUNCTIONS | Ellipsoidal terrain height grid (1x1) for VMF interpolation | VMF |
| `OROGRAPHY_5X5` | VIENNA_MAPPING_FUNCTIONS | Ellipsoidal terrain height grid (5x5) for VMF interpolation | VMF |
| `OROGRAPHY` | TABLE | Terrain height grid (VMF1) bundled with PRIDE-PPPAR | — |
| `LEAP_SEC` | TABLE | Leap second table | WUM |
| `SAT_PARAMS` | TABLE | Satellite metadata table | WUM |
| `LEO_L1B` | LEO_L1B | LEO satellite Level-1B instrument data (GRACE, GRACE-FO) | — |
| `JPL_GNSS_POS` | JPL_GNSS_PRODUCTS | JPL native GipsyX `pos` file: satellite positions (orbits) | JPL |
| `JPL_GNSS_TDP` | JPL_GNSS_PRODUCTS | JPL native GipsyX `tdp` file: time-dependent parameters (satellite clocks) | JPL |
| `JPL_GNSS_EO` | JPL_GNSS_PRODUCTS | JPL native GipsyX `eo` file: Earth orientation parameters | JPL |
| `JPL_GNSS_PCM` | JPL_GNSS_PRODUCTS | JPL native GipsyX `pcm` file: satellite antenna phase-center offsets | JPL |
| `JPL_GNSS_WLPB` | JPL_GNSS_PRODUCTS | JPL native GipsyX `wlpb` file: wide-lane phase biases | JPL |
| `JPL_GNSS_META` | JPL_GNSS_PRODUCTS | JPL native GipsyX `meta` file: run metadata for the day's solution | JPL |
| `JPL_GNSS_DONE` | JPL_GNSS_PRODUCTS | Marker JPL publishes once a day's Rapid GipsyX products are complete | JPL |

## Supported analysis centers & servers

All 16 configured centers and their 17 servers, as `defaults.Catalog()`
reports them. The *Center* column is the ID that `FromHostSources` takes. See
[docs/data-centers.md](docs/data-centers.md) for full details.

| Center | Institution | Server | Protocol |
|---|---|---|---|
| **BKG** | [Federal Agency for Cartography and Geodesy (BKG)](https://igs.bkg.bund.de/) | `igs.bkg.bund.de` | HTTPS |
| **CAS** | [Chinese Academy of Sciences — GNSS Research Center (GIPP)](https://www.gipp.org.cn/) | `ftp.gipp.org.cn` | FTP |
| **CDDIS** | [NASA CDDIS](https://cddis.nasa.gov/) | `gdc.cddis.eosdis.nasa.gov` | FTPS |
| **COD** | [Center for Orbit Determination in Europe (AIUB)](https://www.aiub.unibe.ch/) | bucket `aiub` | S3 |
| **ESA** | [ESA/ESOC](https://www.esa.int/) | `gssc.esa.int` | FTP |
| **EUREF** | [EUREF Permanent GNSS Network (EPN)](https://epncb.oma.be/) | `epncb.oma.be` | HTTPS |
| **GFZ** | [GFZ Potsdam](https://www.gfz-potsdam.de/) | `isdc-data.gfz.de` | SFTP |
| **GRGS** | [Groupe de Recherche de Géodésie Spatiale (CNES/CLS)](https://igsac-cnes.cls.fr/) | `ftpsedr.cls.fr` | FTP |
| **IGS** | [International GNSS Service (via IGN France)](https://igs.org/) | `igs.ign.fr` / `files.igs.org` | FTP / HTTPS |
| **JPL** | [NASA Jet Propulsion Laboratory](https://www.jpl.nasa.gov/) | `sideshow.jpl.nasa.gov` | HTTPS |
| **KASI** | [Korea Astronomy and Space Science Institute (KASI)](https://gnss.kasi.re.kr/) | `nfs.kasi.re.kr` | FTP |
| **NGII** | [National Geographic Information Institute (NGII)](https://www.ngii.go.kr/) | `nfs.kgps.go.kr` | FTP |
| **NRCan** | [Natural Resources Canada (CSRS)](https://www.nrcan.gc.ca/home) | `ftp.nrcan.gc.ca` | FTP |
| **TUG** | [Graz University of Technology (ITSG)](https://www.tugraz.at/institute/ifg/) | `gdc.cddis.eosdis.nasa.gov` (the CDDIS host) | FTPS |
| **VMF** | [TU Wien (Vienna)](https://vmf.geo.tuwien.ac.at/) | `vmf.geo.tuwien.ac.at` | HTTPS |
| **WUM** | [Wuhan University GNSS Research Center](http://www.igs.gnsswhu.cn/) | `igs.gnsswhu.cn` | FTP |

> **Authentication:** FTP, FTPS and SFTP servers are logged into as user
> `anonymous` unless the server's `hostname` URL in the center's YAML file
> carries a user and password (GFZ's SFTP URL does). HTTPS requests use the
> hostname URL's user and password when it has them; otherwise each request
> is sent the `~/.netrc` entry (or `$NETRC`'s) for the host it goes to,
> including hosts a server redirects to. That is how a NASA Earthdata sign-in
> works: `urs.earthdata.nasa.gov` gets its own entry. Plain HTTP requests are
> never sent a netrc entry. A server that refuses access fails with
> `network.ErrDenied`, which is not retried.
>
> **COD:** CODE's products are read from an S3-compatible bucket, anonymously.
> S3 is a protocol for reading from a center; the local cache is always a
> directory on disk.
>
> **NGII:** this center has no offerings in the compiled catalog. Its one
> product entry is marked `available: false` because the server is not
> reachable from outside Korea, so no query is ever sent to it.

## Quick start

```bash
# Clone and build
git clone https://github.com/EarthScope/GNSSomellier-Go.git
cd GNSSomellier-Go
go build ./...

# Run an example: find CODE's final orbit files for one day on CDDIS
go run ./examples/search
```

To use the library from another module, import its packages under
`github.com/EarthScope/GNSSomellier-Go/pkg/`. See [INSTALL.md](INSTALL.md).

### Search for a product

`Where` hard-filters a filename parameter. It takes the parameter's code
(`TTT`, `AAA`) or the readable name declared for it in
`pkg/defaults/specs/query/query_spec.yaml` (`prodquality`, `analysiscenter`),
and values the same way (`FIN` or `FINAL`). `FromHostSources` restricts the
search to the named data centers; without it, every center that offers the
product is asked, which is slower.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
)

func main() {
	// An App over the built-in specifications. Close it when done.
	a, err := defaults.App(app.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	date := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)

	report, err := a.Query().
		ForProduct("ORBIT").
		On(date).
		Where("prodquality", "FINAL").  // the same as Where("TTT", "FIN")
		Where("analysiscenter", "COD"). // the same as Where("AAA", "COD")
		FromHostSources("CDDIS").       // the data center to ask
		Search(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	for _, r := range report.Results {
		fmt.Println(r.Source, r.URI())
	}
}
```

Output:

```text
CDDIS ftps://gdc.cddis.eosdis.nasa.gov/gnss/products/2347/COD0MGXFIN_20250020000_01D_05M_ORB.SP3.gz
CDDIS ftps://gdc.cddis.eosdis.nasa.gov/gnss/products/2347/COD0OPSFIN_20250020000_01D_05M_ORB.SP3.gz
```

### Resolve & download all dependencies

A dependency is resolved into the local cache directory, `app.Options.BaseDir`.
`gipsyx-final` is one of the built-in dependencies: the six JPL files a GipsyX
run needs for a day. To use your own, load a YAML file with
`specifications.LoadDependency` and add it with `a.AddDependency`.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
)

func main() {
	// BaseDir is the local cache directory: downloads go there, and it is
	// searched before any server.
	a, err := defaults.App(app.Options{BaseDir: "/data/gnss"})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	date := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)

	// "gipsyx-final" is a built-in dependency: the JPL files a GipsyX run needs.
	result, err := a.Dependency("gipsyx-final").On(date).Resolve(context.Background(), resolve.Options{})
	if err != nil {
		log.Fatal(err) // a required product could not be found or downloaded
	}
	for _, item := range result.Items {
		fmt.Printf("%-10s %-14s %s\n", item.Status, item.Requirement.Product, item.Path)
	}
}
```

Each line reports one product: its status (`fetched` when it was downloaded,
`local` when it was already in the cache), its ID, and its path. Run the
program a second time and every line says `local`, with no server contacted.
`resolve.Options{DryRun: true}` reports where each file would come from and
downloads nothing; `resolve.Options{LocalOnly: true}` never contacts a server.

## Examples

Runnable programs in `examples/`, each short enough to read top to bottom. Run
one from the repository root with `go run ./examples/<name>`. All of them
contact real data centers except `plan`. See
[docs/examples.md](docs/examples.md).

| Example | Description |
|---|---|
| `examples/search` | Find a product for one day and print where it is |
| `examples/download` | Fetch a product into a cache directory, then find it there |
| `examples/plan` | Show where a query would look, without contacting any server |
| `examples/dependency` | Resolve a built-in dependency and read a path by product name |
| `examples/bundle` | Resolve products that must all come from one analysis center and solution, as a dry run |
| `examples/custom-dependency` | Load your own list of products from a YAML file and resolve it |
| `examples/shared-cache` | Two programs on one directory: one downloads, the other finds the files with no network |

`dev/` holds two development scripts, each a single file run with `go run`.
Both contact data centers:

- `go run dev/gipsyx_dependency.go -cache /data/gnss` resolves a GipsyX
  dependency (`-dependency gipsyx-final` or `gipsyx-rapid`, `-date
  YYYY-MM-DD`) into an existing cache directory, then reads each product's
  path back with `LocalOnly`.
- `go run dev/pride_dependency.go -name pride-pppar-final -date 2025-01-02`
  resolves a PRIDE-PPPAR dependency as a dry run and prints where each
  product would come from. Nothing is downloaded.

## Project structure

```text
GNSSomellier-Go/
├── go.mod                          # Module github.com/EarthScope/GNSSomellier-Go
├── docs/                           # Architecture & reference docs
├── examples/                       # Runnable example programs, one per folder
├── dev/                            # Two development scripts
└── pkg/
    ├── defaults/                   # Built-in catalog and an App over it
    │   └── specs/                  # Embedded YAML specifications
    │       ├── cache/              # Local cache layout specs
    │       ├── centers/            # Center, server and offering definitions (16 centers)
    │       ├── dependencies/       # Built-in dependencies (GipsyX, PRIDE-PPPAR)
    │       ├── formats/            # Format and filename-template specs
    │       ├── meta/               # Parameter specs
    │       ├── products/           # Product catalog specs
    │       └── query/              # Readable names for parameters and values
    ├── app/                        # App, Query, Resolution — the entry point
    ├── services/
    │   ├── search/                 # Find files on servers; mirrors, hedging, ranking
    │   ├── fetch/                  # Staged, verified download into the cache
    │   └── resolve/                # Make a dependency complete for a date
    ├── adapters/
    │   ├── network/                # FTP, FTPS, SFTP, HTTP(S), S3, file; limits, retry, health
    │   └── provenance/             # Per-file provenance records
    └── model/
        ├── catalog/                # Spec compiler and the read-only Catalog
        ├── query/                  # Planner: query -> search targets
        ├── specifications/         # YAML-decoded spec types; dependency loading
        └── template/               # {FIELD} templates: render and match
```

## Requirements

- Go 1.26 (`go.mod` declares `go 1.26.0` and the `go1.26.11` toolchain)
- Nothing else. The specifications are embedded in the binary, and no external
  program is called.

## References

- [International GNSS Service — Products](https://igs.org/products/)
- [IGS Product Access](https://igs.org/products-access/)
- [PRIDE-PPPAR (Wuhan University)](https://pride.whu.edu.cn/pppar/)
- [IGS Long Product Filenames](https://igs.org/formats-and-standards/)
- [Vienna Mapping Functions](https://vmf.geo.tuwien.ac.at/)

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for step-by-step guides to extending
the specifications and for code contributions. The most common spec
extensions are:

- Adding a new analysis center (`pkg/defaults/specs/centers/`)
- Adding a new product type (`pkg/defaults/specs/products/`, with its filename
  format in `pkg/defaults/specs/formats/`)
- Adding a new metadata parameter (`pkg/defaults/specs/meta/`)

## License

This repository has no `LICENSE` file yet. The Python project it is ported
from, [GNSSommelier](https://github.com/EarthScope/GNSSommelier), is licensed
under Apache-2.0.
