# Overview

GNSSomellier-Go is a Go library that finds and downloads the GNSS (Global
Navigation Satellite System) products of the IGS (International GNSS Service)
analysis centers that Precise Point Positioning (PPP) needs. Given a date and
a *dependency* (a YAML file that lists the products a processing task needs
together), it looks for every product on the registered data centers,
downloads and decompresses what is missing into a structured local directory,
and writes a provenance record beside each file. Dependencies for PRIDE-PPPAR
and for the GipsyX software of NASA's Jet Propulsion Laboratory (JPL) are
built in.

The module is a library. It has no command-line tool and it does not run any
processing software: it supplies the files, and the engine that uses them is
yours to run.

---

## If you work with GNSS products

A query speaks IGS parameter codes directly. `TTT` is the solution type:
`FIN` (final, about two weeks behind), `RAP` (rapid, next day), `ULT`
(ultra-rapid, hours behind) or `RTS` (real-time). `AAA` is the analysis
center that computed the product. Some parameters also have a readable name,
declared in `pkg/defaults/specs/query/query_spec.yaml`:

| Readable name | Code | Readable values |
|---|---|---|
| `prodquality` | `TTT` | `FINAL` = `FIN`, `RAPID` = `RAP`, `ULTRA` = `ULT` |
| `analysiscenter` | `AAA` | none; use the code, such as `COD` |
| `agency` | `CCC` | none |
| `station` | `SSSS` | none |

Names and readable values are matched in any case, and the code is always
accepted in their place.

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
	a, err := defaults.App(app.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// Final orbits from CODE, Wuhan or GFZ for 2025-015, as CDDIS holds them.
	report, err := a.Query().
		ForProduct("ORBIT").
		On(day).
		Where("prodquality", "FINAL").
		Where("analysiscenter", "COD", "WUM", "GFZ").
		Prefer("analysiscenter", "WUM", "COD", "GFZ").
		FromHostSources("CDDIS").
		Search(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	for _, r := range report.Results {
		fmt.Println(r.Source, r.AnalysisCenter(), r.Timeliness(), r.Filename)
		// CDDIS WUM FIN WUM0MGXFIN_20250150000_01D_05M_ORB.SP3.gz
		// CDDIS COD FIN COD0OPSFIN_20250150000_01D_05M_ORB.SP3.gz
		// CDDIS GFZ FIN GFZ0OPSFIN_20250150000_01D_05M_ORB.SP3.gz
	}
	for _, f := range report.Failures {
		fmt.Println("could not list:", f)
	}
}
```

`Where` is a hard filter: a file must have one of the values, and a center
that serves none of them is not asked. `Prefer` only ranks, and excludes
nothing. `FromHostSources` names the data centers to ask, by center ID;
without it, every center that offers the product is asked, which takes
longer. `report.Failures` lists the directories that could not be listed, so
"nothing found" can be told apart from "could not ask".

Precise products (orbits, clocks, biases and the like) are named with the
[IGS long filename convention](https://igs.org/formats-and-standards/):
`{AAA}{V}{PPP}{TTT}_{YYYY}{DDD}{HH}{MM}_{LEN}_{SMP}_{CNT}.{FMT}`. The fields
that follow from the date, such as `YYYY`, `DDD` and `GPSWEEK`, are computed
from the query date. You only name the fields you want to constrain.

For a whole set of products in one call (orbit, clock, bias, ERP and tables),
see [Dependency resolution](#dependency-resolution) below.

---

## If you are building a processing pipeline

An `app.App` is safe for concurrent use. Make one, share it, and call `Close`
when the program ends. It owns one `network.Manager`, which holds every
connection to every server.

Connection limits are not an option of the `App`. Each server declares its own
in its center's spec, as `max_connections`; every built-in server declares 4.
At most that many operations run against a server at once, and the rest wait.

```go
a, err := defaults.App(app.Options{
	BaseDir: "/data/gnss", // the local cache directory
	Network: network.Options{HealthFile: defaults.HealthFile()},
})
if err != nil {
	log.Fatal(err)
}
defer a.Close()
```

With `BaseDir` set, a search looks in that directory before asking any
server, and downloads are stored there. `Network.HealthFile` is optional. It
names a file in which servers that failed to answer are remembered, so that
the next run skips them for six hours instead of waiting on them again.
`defaults.HealthFile()` returns a default location, `gnssommelier/hosts.json`
in the user cache directory. Without it the record lasts only as long as the
`App`.

Both builders take a range of dates, both ends included, one day apart unless
`Step` says otherwise:

```go
// One ranked list of final clocks for the whole week.
report, err := a.Query().
	ForProduct("CLOCK").
	OnRange(start, end).
	Where("prodquality", "FINAL").
	FromHostSources("CDDIS").
	Search(ctx)

// One Result per date, in date order. Up to four dates are resolved at once.
results, err := a.Dependency("gipsyx-final").
	OnRange(start, end).
	ResolveRange(ctx, resolve.Options{})
for _, res := range results {
	fmt.Println(res.Date.Format(time.DateOnly), res.Complete())
}
if err != nil {
	log.Print(err) // joins the dates that are not complete
}
```

Three properties matter to a pipeline:

- **Re-runs cost nothing.** Resolving looks in the local directory first. A
  date that is already complete is confirmed by listing local directories, and
  no server is contacted.
- **Partial files are never visible.** A download is written under a
  temporary name beside its destination, its size (when the server reports
  one) and its checksum (when the center declares one) are verified, and only
  then is it renamed into place.
- **Unreachable is not the same as absent.** A failed resolution says whether
  no source has the product (`resolve.ErrMissing`) or whether some sources
  could not be asked (`resolve.ErrUnreachable`). Only in the second case can
  trying again later help with a product that is already published.

Besides each server's connection limit, downloads are bounded by staging
disk: the total size of the downloads in progress is capped by
`app.Options.StagingBytes`, which defaults to `fetch.DefaultStagingBytes`
(2 GiB).

See [Architecture](#architecture) for the packages involved and [Where files
are stored](#where-files-are-stored) for the layout of the local directory.

---

## If you are resolving products for PRIDE-PPPAR

This module finds and downloads the products a
[PRIDE-PPPAR](https://github.com/PrideLab/PRIDE-PPPAR) run needs. It does not
write a PRIDE configuration file, run `pdp3` or read its output.

Three PRIDE-PPPAR dependencies are built in. They are YAML files in
`pkg/defaults/specs/dependencies`, and `defaults.App` adds them under their
names:

| Dependency | Solution types accepted | Use it for |
|---|---|---|
| `pride-pppar` | `FIN`, then `RTS`, `RAP`, `ULT` | the best products available on the day you run |
| `pride-pppar-final` | `FIN` only | reprocessing past days, where the same inputs must be found every time |
| `pride-pppar-realtime` | `RTS`, then `ULT` | same-day processing, before rapid products exist |

Each lists the same nine products: `ORBIT`, `CLOCK`, `ERP`, `BIA`, `ATTOBX`,
`ATTATX`, `RNX3_BRDC`, `LEAP_SEC` and `SAT_PARAMS`. They differ in which
solution types they accept and in which products are optional. For example,
`pride-pppar` can do without `ATTOBX` and `RNX3_BRDC`, and
`pride-pppar-realtime` requires only orbits and clocks among the precise
products.

```go
a, err := defaults.App(app.Options{BaseDir: "/data/gnss"})
if err != nil {
	log.Fatal(err)
}
defer a.Close()

day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

result, err := a.Dependency("pride-pppar").On(day).Resolve(context.Background(), resolve.Options{})

// One line per product: what happened, and where the file is.
for _, item := range result.Items {
	fmt.Printf("%-11s %-10s %s\n", item.Status, item.Requirement.Product, item.Path)
}

// The family is what the bundled products share, such as COD/FIN/MGX.
for _, bundle := range result.Bundles {
	if bundle.Family.IsZero() {
		fmt.Printf("bundle %s: no family is whole; closest is %s, which lacks %v\n",
			bundle.Name, bundle.Closest, bundle.Lacks)
		continue
	}
	fmt.Printf("bundle %s came from %s\n", bundle.Name, bundle.Family)
}

switch {
case err == nil:
	orbit, _ := result.Path("ORBIT")
	fmt.Println("orbit:", orbit)
case errors.Is(err, resolve.ErrUnreachable):
	fmt.Println("some servers could not be asked; try again later")
case errors.Is(err, resolve.ErrMissing):
	fmt.Println("a required product is not published")
default:
	log.Fatal(err)
}
```

`Resolve` returns the `Result` whether or not it also returns an error. The
error is nil only when every required product is satisfied.

A PRIDE-PPPAR dependency bundles its precise products (see
[Bundles](#bundles)), and a bundle is searched for on every server that
offers its members, waiting for each to answer or fail, so the first
resolution of a date is slow. With
`resolve.Options{DryRun: true}` it reports where each file would come from
and downloads nothing; `examples/bundle` does this for `pride-pppar-final`.

A few inputs that a PRIDE-PPPAR run reads are not in these dependencies: the
VMF orography grids, and static tables that ship with a PRIDE-PPPAR
installation (the ocean tide model, the ocean loading Green's functions and
program, the GPT3 grid and the file name table). The comments at the end of
each dependency file say why.

---

## Installation

```bash
go get github.com/EarthScope/GNSSomellier-Go
```

To work on the module itself:

```bash
git clone https://github.com/EarthScope/GNSSomellier-Go.git
cd GNSSomellier-Go
go build ./...
```

The specifications are embedded in the compiled program, so there are no data
files to install. See [INSTALL.md](../INSTALL.md) for the requirements.

---

## Packages

Everything is one Go module, `github.com/EarthScope/GNSSomellier-Go`. Most
programs import only the first two packages, plus `pkg/services/resolve` for
`resolve.Options` when they resolve dependencies.

| Package | Role |
|---|---|
| `pkg/defaults` | The quick way in: the built-in specifications compiled into a catalog, and an `App` over them with the built-in dependencies added |
| `pkg/app` | The entry point: `App`, and the fluent `Query` and `Resolution` builders |
| `pkg/services/resolve` | Makes a dependency complete for a date: local directory first, preferences, bundles |
| `pkg/services/search` | Lists the planned directories on the servers, matches filenames and ranks the results |
| `pkg/services/fetch` | Downloads search results into the local directory |
| `pkg/adapters/network` | Reads listings and files over FTP, FTPS, SFTP, HTTP(S) and S3, and from local directories, with a connection limit and a health record for each server |
| `pkg/adapters/provenance` | Stages, verifies and records each file that enters the local directory |
| `pkg/model/catalog` | The specifications compiled into immutable products, centers, servers, offerings and layouts |
| `pkg/model/query` | Plans a query into the directories to list and the filenames to match |
| `pkg/model/specifications` | The Go types the YAML files decode into, including `Dependency` |
| `pkg/model/template` | Filename and directory templates such as `{YYYY}/{DDD}` |
| `pkg/defaults/specs` | The YAML data: parameters, readable names, formats, products, centers, local layouts and dependencies |

---

## Dependency resolution

A dependency is one YAML file. It lists every product a processing task
needs, says which ones the task can do without, and gives the order of
preference between sources. This is `pride-pppar`, with its descriptions and
comments removed:

```yaml
name: pride-pppar
package: PRIDE
task: PPP

preferences:
  - parameter: CCC
    sorting: [WRD, IGS, IGN, DLR]
  - parameter: TTT
    sorting: [FIN, RTS, RAP, ULT]
  - parameter: AAA
    sorting: [WUM, COD, GFZ, ESA]

bundles:
  - name: precise-products
    members: [ORBIT, CLOCK, ERP, BIA, ATTOBX]
    coherence: [AAA, TTT, PPP]

dependencies:
  - spec: ORBIT
    required: true
  - spec: CLOCK
    required: true
  - spec: ERP
    required: true
  - spec: BIA
    required: true
  - spec: ATTOBX
    required: false
  - spec: ATTATX
    required: true
  - spec: RNX3_BRDC
    required: false
  - spec: LEAP_SEC
    required: true
  - spec: SAT_PARAMS
    required: true
```

Each entry under `dependencies` is a *requirement*: a product, an optional
`constraints` map such as `{TTT: FIN}` or `{TTT: [RTS, ULT]}`, and whether it
is required. A requirement with no `required` key is required.

```go
a, err := defaults.App(app.Options{BaseDir: "/data/gnss"})
if err != nil {
	log.Fatal(err)
}
defer a.Close()

result, err := a.Dependency("pride-pppar").On(day).Resolve(ctx, resolve.Options{})
if err != nil {
	log.Fatal(err) // a required product could not be found or downloaded
}
for _, item := range result.Items {
	fmt.Printf("%-8s %-10s %s\n", item.Status, item.Requirement.Product, item.Path)
}
```

Each item has a status:

| Status | Meaning |
|---|---|
| `local` | The file was already in the local directory |
| `fetched` | The file was downloaded |
| `remote` | The file was found on a server and not downloaded, because the resolution was a dry run |
| `missing` | No source has the file, or it is not in the local directory and the resolution was told to look only there |
| `unreachable` | The file was not found, and some sources could not be asked |
| `failed` | The search or the download failed |

For each requirement the resolver works in this order:

1. **The local directory.** A file already there satisfies the requirement.
2. **The preference cascade.** The dependency's first preference is tried one
   value at a time, stopping at the first value that finds anything. If none
   does, the search is run without it.
3. **Download.** The best match is downloaded.

There is no record of a finished resolution. Step 1 is the whole of the "is
it already done?" logic, which is why resolving the same date twice contacts
no server the second time.

To use a dependency of your own, load it and add it to the `App`:

```go
dep, err := specifications.LoadDependency("my-products.yaml")
if err != nil {
	log.Fatal(err)
}
if err := a.AddDependency(dep); err != nil {
	log.Fatal(err)
}
result, err := a.Dependency("my-products").On(day).Resolve(ctx, resolve.Options{})
```

A dependency is used as it is written. A product or field name that the
catalog does not have is reported, against the requirement that names it,
when the dependency is resolved. `examples/custom-dependency` is a complete
program.

### Bundles

Some products are only correct together. A Wuhan orbit used with a CODE clock
does not fail; it gives a wrong position. A *bundle* names the requirements
that must agree, and the *coherence* fields they must agree on. In the
PRIDE-PPPAR dependencies the bundle `precise-products` holds `ORBIT`, `CLOCK`,
`ERP`, `BIA` and `ATTOBX`, and they must share the analysis center, the
solution type and the project (`AAA`, `TTT`, `PPP`).

One assignment of values to the coherence fields is a *family*, written like
`COD/FIN/MGX`. A bundle resolves to exactly one family:

1. Every member is searched for on every server that offers it.
2. Each member's candidates are grouped by family.
3. The families in which every required member has a candidate are kept, and
   ranked by the dependency's preferences.
4. The first family whose required members can all be had is taken. An
   optional member may be missing from it. If a required member's download
   fails, the next family is tried.

A bundle resolves whole or not at all. When no family is complete, every
member reports the same failure, and `Bundle.Closest` and `Bundle.Lacks` name
the best-ranked family that was found and the required products it lacks.
That tells "not published yet" apart from "this center never makes that
product".

The local directory comes first for bundles too. A family whose required
members are all in the local directory is taken without asking a server about
them, even if the servers now hold a family the preferences rank higher.

`pride-pppar-realtime` adds the version digit `V` to its coherence fields,
because the IGS real-time combination is published as two solutions and an
orbit from one must not be paired with a clock from the other.

---

## Sharing one directory between programs

Two programs can use the same local directory. The first makes a dependency
complete in it; the second finds the files there without contacting any
server. Nothing is passed between them except the dependency's name and the
date. `examples/shared-cache` runs both roles, as two tasks that mount one
file system would.

```go
// fetch is the first task: it makes the dependency complete in dir.
func fetch(dir string) {
	a, err := defaults.App(app.Options{BaseDir: dir})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
	if _, err := a.Dependency("gipsyx-final").On(day).Resolve(context.Background(), resolve.Options{}); err != nil {
		log.Fatal(err)
	}
}

// use is the second task: its own App on the same directory, looking only there.
func use(dir string) {
	a, err := defaults.App(app.Options{BaseDir: dir})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
	result, err := a.Dependency("gipsyx-final").On(day).Resolve(context.Background(), resolve.Options{LocalOnly: true})
	if err != nil {
		log.Fatal(err) // not complete yet: run fetch first, or try again later
	}
	for _, path := range result.Paths() {
		fmt.Println(path)
	}
}
```

`resolve.Options{LocalOnly: true}` contacts no server. A product that is not
in the directory is reported as `missing`, and the error matches
`resolve.ErrNotLocal`.

Two things to know:

- **Nothing locks the directory.** If two programs resolve the same date at
  once, both may download the same file. That wastes a transfer but is safe:
  each download is written under a temporary name and renamed when it is
  whole, so a reader never sees half a file.
- **The second program may run too early.** It then reports that the set is
  not complete, and should be run again later.

---

## Where files are stored

The local cache is a directory on a file system, named by
`app.Options.BaseDir` (or by `resolve.Options.Dir` for one resolution). It
cannot be an object-store address such as `s3://...`. In this module S3 is
only a protocol for reading from a data center: CODE's products, for example,
are read from a public bucket. To share a cache between machines, put the
directory on a file system that all of them mount.

Where each product goes is declared in YAML, in `pkg/defaults/specs/cache`:

```text
/data/gnss/
├── table/                         static files: ATTATX, LEAP_SEC, SAT_PARAMS, OROGRAPHY
├── {YYYY}/{DDD}/
│   ├── products/                  ORBIT, CLOCK, ERP, BIA, ATTOBX
│   ├── rinex/                     RNX3_BRDC, RINEX_NAV, RINEX_MET, RINEX_OBS
│   ├── common/                    IONEX, VMF
│   └── leo/                       LEO_L1B
└── GIPSYX_GNSS_Products/{TTT}/{YYYY}/   JPL native GipsyX products
```

A product that no layout lists can be searched for but not downloaded. In the
built-in specifications that is the case for `SINEX`, `TROP`, `OROGRAPHY_1X1`
and `OROGRAPHY_5X5`; the download fails with "no layout stores ... locally".

A file published as `.gz` is expanded after download, and the expanded file
is what is kept. The JPL native GipsyX products are the exception: their
layout sets `keep_compressed`, so they are stored exactly as JPL publishes
them.

Each stored file has a provenance record beside it, named
`<file>_prov.json`. A stored file whose record names a different hash, or
that does not match the checksum its center declares, is removed and
downloaded again. A file with no record is used as it is, unless it fails a
checksum its center declares.

The module writes no lockfiles and no manifests. The directory itself is the
only state, apart from the optional health file described above.

---

## Architecture

```text
┌────────────────────────────────────────────────────────┐
│  Defaults                                              │
│  pkg/defaults: built-in specs, GNSSOMMELIER_SPECS      │
├────────────────────────────────────────────────────────┤
│  Composition                                           │
│  pkg/app: App · Query · Resolution                     │
├────────────────────────────────────────────────────────┤
│  Services                                              │
│  pkg/services/resolve: Resolver · Choose · Family      │
│  pkg/services/search:  Finder · Rank · Lister          │
│  pkg/services/fetch:   Fetcher                         │
├────────────────────────────────────────────────────────┤
│  Adapters                                              │
│  pkg/adapters/network:    Manager (List, Stat, Fetch)  │
│  pkg/adapters/provenance: Check · Stage · Expand       │
├────────────────────────────────────────────────────────┤
│  Model                                                 │
│  pkg/model/catalog · pkg/model/query                   │
│  pkg/model/specifications · pkg/model/template         │
│  Data: pkg/defaults/specs, the embedded YAML           │
└────────────────────────────────────────────────────────┘
```

No package imports one from a layer above it. `app` wires the packages
together and adds no logic of its own, so each package is usable without it.
Which centers serve which products, under which filenames and directories,
is declared in the YAML specifications and compiled once into an immutable
`catalog.Catalog`. To add a center you write YAML, not Go. Setting the
environment variable `GNSSOMMELIER_SPECS` to a directory makes `defaults.App`
use the specifications in that directory in place of the built-in ones; the
built-in dependencies are then not added, since they name built-in products.

The local directory is searched as if it were a server, with the protocol
`file`. One finder and one ranking rule therefore serve both the local
directory and the remote servers, and "already on disk" is simply the
strongest ranking.

Full detail: [Architecture](architecture.md) ·
[Type Reference](type-reference.md) · [Package Graph](package-graph.md)

---

## Supported products

The built-in catalog has 27 products. The table lists them by the name a
query or a dependency uses. For products named with the IGS long filename
convention, the file ending is its `FMT` field.

| Product | File ending | Description |
|---|---|---|
| `ORBIT` | `SP3` | Precise satellite orbits |
| `CLOCK` | `CLK` | Precise satellite and receiver clocks |
| `ERP` | `ERP` | Earth rotation parameters |
| `BIA` | `BIA` | Code and phase biases |
| `ATTOBX` | `OBX` | Satellite attitude, in ORBEX format |
| `IONEX` | `INX` | Global ionosphere TEC maps |
| `SINEX` | `SNX` | Weekly station coordinate solutions |
| `TROP` | `TRO` | Zenith total delay and gradient estimates for each station |
| `ATTATX` | `atx` | Antenna phase center corrections (ANTEX) |
| `RNX3_BRDC` | `rnx` | RINEX 3 broadcast navigation files |
| `RINEX_OBS`, `RINEX_NAV`, `RINEX_MET` | RINEX 2, 3 and 4 names | Observation, navigation and meteorological files |
| `LEAP_SEC` | none | Leap second table |
| `SAT_PARAMS` | none | Satellite metadata table |
| `VMF` | none | Vienna Mapping Function grids |
| `OROGRAPHY`, `OROGRAPHY_1X1`, `OROGRAPHY_5X5` | none | Terrain height grids for the Vienna Mapping Functions |
| `LEO_L1B` | none | Level-1B instrument data from GRACE and GRACE-FO |
| `JPL_GNSS_POS`, `JPL_GNSS_TDP`, `JPL_GNSS_EO`, `JPL_GNSS_PCM`, `JPL_GNSS_WLPB`, `JPL_GNSS_META`, `JPL_GNSS_DONE` | JPL's own names | JPL native GipsyX products: orbits, clocks, Earth orientation, antenna offsets, wide-lane phase biases, run metadata, and the marker that a day's rapid set is complete |

Full detail: [GNSS Products](gnss-products.md)

---

## Supported analysis centers

Each row is one center in `pkg/defaults/specs/centers`. The protocol and the
products are what the center's spec declares.

| Center | Institution | Protocol | Products |
|--------|-------------|----------|---------|
| [BKG](data-centers.md#bkg) | Federal Agency for Cartography and Geodesy | HTTPS | BIA, CLOCK, ERP, IONEX, ORBIT, RNX3\_BRDC, SINEX |
| [CAS](data-centers.md#cas) | Chinese Academy of Sciences, GNSS Research Center (GIPP) | FTP | BIA, IONEX |
| [CDDIS](data-centers.md#cddis) | NASA CDDIS | FTPS | ATTOBX, BIA, CLOCK, ERP, IONEX, ORBIT, RNX3\_BRDC, SINEX, TROP |
| [COD](data-centers.md#cod) | Center for Orbit Determination in Europe (AIUB) | S3 | ATTOBX, BIA, CLOCK, ERP, IONEX, ORBIT, SINEX, TROP |
| [ESA](data-centers.md#esa) | ESA/ESOC | FTP | BIA, CLOCK, ERP, IONEX, ORBIT, SINEX |
| [EUREF](data-centers.md#euref) | EUREF Permanent GNSS Network (EPN) | HTTPS | SINEX |
| [GFZ](data-centers.md#gfz) | GFZ Potsdam | SFTP | CLOCK, ERP, ORBIT, SINEX, TROP |
| [GRGS](data-centers.md#grgs) | Groupe de Recherche de Géodésie Spatiale (CNES/CLS) | FTP | ATTOBX, BIA, CLOCK, ERP, ORBIT, SINEX |
| [IGS](data-centers.md#igs) | International GNSS Service (via IGN France) | FTP / HTTPS | ATTATX, ATTOBX, BIA, CLOCK, ERP, IONEX, ORBIT, RNX3\_BRDC, SINEX, TROP |
| [JPL](data-centers.md#jpl) | NASA Jet Propulsion Laboratory | HTTPS | BIA, CLOCK, ERP, IONEX, ORBIT, SINEX, TROP, and the seven JPL\_GNSS\_\* products |
| [KASI](data-centers.md#kasi) | Korea Astronomy and Space Science Institute | FTP | ATTOBX, BIA, CLOCK, ERP, IONEX, ORBIT, RNX3\_BRDC, SINEX |
| [NGII](data-centers.md#ngii) | National Geographic Information Institute (Korea) | FTP | none: its one offering, RNX3\_BRDC, is declared unavailable |
| [NRCan](data-centers.md#nrcan) | Natural Resources Canada (CSRS) | FTP | BIA, CLOCK, ERP, ORBIT, SINEX |
| [TUG](data-centers.md#tug) | Graz University of Technology (ITSG) | FTPS, on the CDDIS server | ATTOBX, BIA, CLOCK, ERP, ORBIT |
| [VMF](data-centers.md#vmf) | TU Wien (Vienna) | HTTPS | OROGRAPHY\_1X1, OROGRAPHY\_5X5, VMF |
| [WUM](data-centers.md#wum) | Wuhan University GNSS Research Center | FTP | ATTOBX, BIA, CLOCK, ERP, IONEX, LEAP\_SEC, ORBIT, RNX3\_BRDC, SAT\_PARAMS |

Full detail: [Data Centers](data-centers.md)

---

## References

- [IGS Products](https://igs.org/products/): accuracy and latency specifications
- [IGS Long Filename Convention](https://igs.org/formats-and-standards/)
- [PRIDE-PPPAR](https://pride.whu.edu.cn/pppar/)
- [Vienna Mapping Functions](https://vmf.geo.tuwien.ac.at/)
