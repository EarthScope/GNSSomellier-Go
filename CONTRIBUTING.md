# Contributing

## Contents

- [Setup](#setup)
- [Part 1 — Expanding product and server availability](#part-1--expanding-product-and-server-availability)
  - [Where the specs live](#where-the-specs-live)
  - [Scenario 1 — Add an analysis center](#scenario-1--add-an-analysis-center)
  - [Scenario 2 — Add a server](#scenario-2--add-a-server)
  - [Scenario 3 — Add a product type](#scenario-3--add-a-product-type)
  - [Scenario 4 — Add a filename format](#scenario-4--add-a-filename-format)
  - [Scenario 5 — Add a parameter](#scenario-5--add-a-parameter)
  - [Scenario 6 — Add a readable query name](#scenario-6--add-a-readable-query-name)
  - [Scenario 7 — Add a cache layout entry](#scenario-7--add-a-cache-layout-entry)
  - [Scenario 8 — Add a dependency](#scenario-8--add-a-dependency)
  - [Trying a spec outside the source tree](#trying-a-spec-outside-the-source-tree)
  - [Spec PR checklist](#spec-pr-checklist)
- [Part 2 — Code contributions](#part-2--code-contributions)
  - [Bug reports](#bug-reports)
  - [Suggesting features](#suggesting-features)
  - [Making a code change](#making-a-code-change)
  - [Code style](#code-style)
  - [Code PR checklist](#code-pr-checklist)

---

## Setup

The module needs Go 1.26 or later; `go.mod` names the go1.26.11 toolchain.

```bash
git clone https://github.com/EarthScope/GNSSomellier-Go.git
cd GNSSomellier-Go
go build ./...
```

Run the test suite:

```bash
go test ./...
```

The tests need no network. The only tests that contact real servers are the
network adapter's live tests (`pkg/adapters/network/live_test.go`), which are
skipped unless `GNSSOMMELIER_LIVE` is set:

```bash
GNSSOMMELIER_LIVE=1 go test ./pkg/adapters/network/
```

Two scripts in `dev/` check the module against the real servers. Both need a
network, and both are `//go:build ignore` files run with `go run`:

```bash
# Resolves a built-in PRIDE-PPPAR dependency for one day as a dry run and
# prints where each product would come from. It lists directories on the
# servers but downloads nothing. Defaults: today, pride-pppar-realtime.
go run dev/pride_dependency.go -date 2025-01-15 -name pride-pppar-final

# Resolves a built-in GipsyX dependency for one day, downloading what is
# missing from JPL into the cache directory, then resolves it again with
# LocalOnly and prints where each file is. The -cache directory must
# already exist. Defaults: 2025-01-15, gipsyx-final.
go run dev/gipsyx_dependency.go -cache /data/gnss -dependency gipsyx-rapid
```

---

## Part 1 — Expanding product and server availability

Everything the module knows about GNSS (Global Navigation Satellite System)
products, analysis centers and servers is declared in YAML specifications
("specs"). The specs are compiled into a *catalog*: a
read-only set of products, centers, servers and offerings that the rest of the
code asks questions of. The eight scenarios below cover the usual spec
extensions. None of them needs a change to Go code, except a new parameter
computed from the date (Scenario 5).

### Where the specs live

The built-in specs are in `pkg/defaults/specs/`, one folder per kind:

| Folder | Holds | Scenario |
|---|---|---|
| `centers/` | One file per center: its servers and its *offerings* (a product served from one server and directory) | 1, 2 |
| `products/` | Product types, and the formats each one comes in | 3 |
| `formats/` | Filename templates | 4 |
| `meta/` | Parameters: the fields filenames and directories are made of | 5 |
| `query/` | Readable names for parameters and their values | 6 |
| `cache/` | Layouts: where each product is stored in the local cache directory | 7 |
| `dependencies/` | One file per processing task: the products it needs together | 8 |

Three rules apply to every folder:

- **Every `*.yaml` file in a folder is read** as the kind of spec that folder
  holds. There is no manifest to update, and one kind can be split over
  several files. The folders are embedded in the binary with `go:embed`
  (`pkg/defaults/specs/embed.go`), so a new file is picked up by the next
  build.
- **Decoding is strict.** A key the decoder does not know is an error, so a
  misspelt key fails the load instead of being ignored. For the center file
  of Scenario 1 with `hostname` misspelt, in a tree added under the label
  `my-specs` (see [Trying a spec outside the source tree](#trying-a-spec-outside-the-source-tree)):

  ```text
  my-specs: centers/exa_config.yaml: yaml: unmarshal errors:
    line 12: field hostnme not found in type specifications.Server
  ```

- **A definition is made once.** A second parameter, format variant, product,
  center, server, offering or layout with the same name is a compile error
  that names both places:

  ```text
  my-specs/centers/cod2.yaml:1: duplicate center id "COD" (first defined at embedded/centers/cod_config.yaml:1)
  ```

The structs that decode the files are in `pkg/model/specifications`, and the
compile checks are in `pkg/model/catalog`. [docs/config-reference.md](docs/config-reference.md)
lists every key.

#### Vendored files and local files

Most of the built-in files are a vendored copy of `gpm-specs`, the spec data
of the Python packages. The rest are this module's own:

| Files | Origin |
|---|---|
| `meta/meta_spec.yaml`, `formats/format_spec.yaml`, `products/product_spec.yaml`, `cache/cache_config.yaml`, `centers/*_config.yaml` | Vendored from upstream |
| Every file with `gipsyx` in its name (`meta/gipsyx_meta.yaml`, `formats/gipsyx_format_spec.yaml`, `products/gipsyx_product_spec.yaml`, `centers/jpl_gipsyx.yaml`, `cache/gipsyx_cache.yaml`) | Local |
| `query/` | Local |
| `dependencies/` | Local |

The vendored files were copied by a script, `scripts/sync-specs.sh`, which
also moved the format spec out of `products/` into `formats/` and renamed
upstream's `local/` folder to `cache/`. The script and the list of local
changes it kept (`pkg/defaults/specs/UPSTREAM-PENDING.md`) are no longer in
the source tree; `pkg/defaults/specs/embed.go` records where the copy came
from. The sync replaced the vendored files and left the local ones alone, so
a refresh from upstream done the same way would do the same.

Two things follow for a contributor:

- **Prefer a new file to an edit of a vendored one.** A new product goes in
  its own file in `products/`, as the GipsyX products do, and extra offerings
  for an existing center go in a file that *extends* it (Scenario 2). A
  refresh from upstream cannot overwrite a file upstream does not have.
- **When a vendored file must be edited**, say so in a comment beside the
  change, as the existing local changes do (for example the `LEN` constraint
  of `ORBIT` and `CLOCK` in `products/product_spec.yaml`, commented
  `Upstream pins "01D"`), so the change can be re-applied after a refresh.

---

### Scenario 1 — Add an analysis center

**Who needs this:** A geodesist whose preferred center is not in the built-in
specs, or a developer integrating a private product server.

The spec goes in `pkg/defaults/specs/centers/`, one file per center. The
built-in files are named `<name>_config.yaml`, but the name is a convention:
every `*.yaml` file in the folder is read.

#### Step 1: Create the center file

```yaml
# pkg/defaults/specs/centers/exa_config.yaml

id: EXA
name: Example Analysis Center
description: >
  A made-up center, to show the shape of a center file.
website: https://www.example.org/gnss

servers:
  - id: exa_https
    name: Example product archive
    hostname: "https://products.example.org"
    protocol: https
    auth_required: false
    max_connections: 4

products:
  - id: exa_orbit
    product_name: ORBIT
    server_id: exa_https
    available: true
    description: Example precise orbits
    parameters:
      - {name: AAA, value: EXA}
      - {name: TTT, value: FIN}
      - {name: TTT, value: RAP}
      - {name: PPP, value: OPS}
      - {name: SMP, value: 05M}
      - {name: SMP, value: 15M}
    directory: {pattern: "gnss/products/{GPSWEEK}/"}

  - id: exa_clock
    product_name: CLOCK
    server_id: exa_https
    available: true
    description: Example precise clocks
    parameters:
      - {name: AAA, value: EXA}
      - {name: TTT, value: FIN}
      - {name: TTT, value: RAP}
      - {name: PPP, value: OPS}
      - {name: SMP, value: 30S}
    directory: {pattern: "gnss/products/{GPSWEEK}/"}
```

What the keys mean:

- `id` is the name a query selects the center by. The built-in IDs are
  `BKG`, `CAS`, `CDDIS`, `COD`, `ESA`, `EUREF`, `GFZ`, `GRGS`, `IGS`, `JPL`,
  `KASI`, `NGII`, `NRCan`, `TUG`, `VMF` and `WUM`.
- `product_name` must be a product declared in `products/`, and `server_id` a
  server of the same center.
- `parameters` lists the values the center serves for each filename field.
  Repeating a `name` lists several values. The planner expands them into every
  combination, so `exa_orbit` above is four filename patterns (two `TTT`
  values times two `SMP` values). A field that is not listed is left open and
  matched by its pattern.
- `directory.pattern` is required. It is relative to the server, and its
  `{FIELD}` placeholders are filled in from the date (`{GPSWEEK}`, `{YYYY}`,
  `{DDD}`, …) and from the listed values.
- `available` defaults to `true`. An offering with `available: false` is
  skipped, though its `id` is still taken.

List only what the center actually publishes. Each extra `TTT` or `SMP` value
is another pattern to match.

#### Step 2: Verify

Compiling the catalog checks the file against everything else, and planning a
query shows what would be asked of the server. Neither contacts a server:

```go
package main

import (
	"fmt"
	"log"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
)

func main() {
	// Compiles the built-in specs. A fault is reported with file and line.
	a, err := defaults.App(app.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	// What the catalog now says the center offers.
	for _, o := range a.Catalog().Offerings("EXA", "") {
		fmt.Println(o.ID(), o.Product.ID(), o.Server().URL(), o.Values("TTT"))
	}

	// What a search would look for, and where.
	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
	targets, err := a.Query().
		ForProduct("ORBIT").
		On(day).
		FromHostSources("EXA").
		Targets()
	if err != nil {
		log.Fatal(err)
	}
	for _, t := range targets {
		fmt.Println(t.Server.URL(), t.Dir, t.File)
	}
}
```

For the file above it prints the two offerings, then four targets like this
one:

```text
https://products.example.org gnss/products/2349/ \AEXA(?P<V>[0-9])OPSFIN_20250150000_(?P<LEN>0[12]D)_05M_ORB\.SP3(?:\.gz|\.Z|\.bz2|\.zip)?\z
```

Once the plan looks right, replace `Targets()` with
`Search(context.Background())` to ask the real server. The report it returns
has the files found in `Results` and the directories that could not be listed
in `Failures`.

A compile fault names the file, the line and the problem, and every fault
found is reported at once. For the file above with `ORBIT` misspelt as
`ORBITS` and the clock's `server_id` changed to `exa_ftp`, added under the
label `my-specs`:

```text
my-specs/centers/exa_config.yaml:18: offering "exa_orbit" references unknown product "ORBITS"
my-specs/centers/exa_config.yaml:32: offering "exa_clock" references unknown server "exa_ftp"
```

---

### Scenario 2 — Add a server

**Who needs this:** Anyone adding a mirror of a center, or moving a center to
a new host or protocol.

A server is an entry in a center's `servers` list. An offering refers to it by
`server_id`. To add one to a center you are writing, append it to the list in
the center's own file. To add one to a center whose file is vendored, write a
second file that *extends* the center, as `centers/jpl_gipsyx.yaml` does for
JPL:

```yaml
# pkg/defaults/specs/centers/exa_mirror.yaml

extends: EXA

servers:
  - id: exa_sftp
    name: Example product archive (SFTP mirror)
    hostname: "sftp://anonymous:anonymous@mirror.example.org/pub"
    protocol: sftp
    auth_required: false
    max_connections: 2

products:
  - id: exa_orbit_mirror
    product_name: ORBIT
    server_id: exa_sftp
    available: true
    description: Example precise orbits, from the mirror
    parameters:
      - {name: AAA, value: EXA}
      - {name: TTT, value: FIN}
      - {name: PPP, value: OPS}
      - {name: SMP, value: 05M}
    directory: {pattern: "gnss/products/{GPSWEEK}/"}
```

A file has exactly one of `id` and `extends`. The base center and the files
that extend it share one set of server IDs and one set of offering IDs, so an
extension may use the base's servers, and a repeated ID is an error.

Server keys:

| Key | Meaning |
|---|---|
| `id` | Server ID, unique within the center. |
| `name`, `description` | Free text. |
| `hostname` | A URL, `scheme://[user:password@]host[/base][?options]`, or a bare host. For `s3` the host is the bucket and the options configure the client; for `file` it is a directory path. |
| `protocol` | `ftp`, `ftps`, `http`, `https`, `sftp`, `s3` or `file`. It may be left out when the hostname has a scheme. When both are given they must agree, except that `ftps` may use an `ftp://` hostname. |
| `auth_required` | `true` when the server refuses anonymous access. |
| `max_connections` | The most connections held open to the server at once. Absent or `0` means 4. |

For `ftp`, `ftps`, `sftp`, `http` and `https`, credentials come only from the
hostname URL; FTP and SFTP log in anonymously when it has none. An `s3`
server is read anonymously unless `auth_required` is `true`, in which case the
credentials come from the object-store SDK's default chain. Servers that name
the same protocol and host share one entry in the network manager, and so one
connection limit, whichever centers declare them.

A server nothing refers to is harmless, but it is not searched either: a
search asks a server only through an offering.

---

### Scenario 3 — Add a product type

**Who needs this:** A developer adding a product the catalog does not have
yet. The built-in ones are listed in [docs/gnss-products.md](docs/gnss-products.md).

A product type needs up to four things:

1. a format for its filenames (`formats/`), if no existing one fits;
2. the product itself (`products/`);
3. at least one offering in a center file (`centers/`);
4. a place in a cache layout (`cache/`), so it can be downloaded.

#### Step 1: Check the formats

Most products of the IGS (International GNSS Service) follow the long filename
convention and reuse the `PRODUCT` format in `formats/format_spec.yaml`:

```text
{AAA}{V}{PPP}{TTT}_{YYYY}{DDD}{HH}{MM}_{LEN}_{SMP}_{CNT}.{FMT}.*
```

If the new product's filenames have this shape, go to Step 2. If not, add a
format first ([Scenario 4](#scenario-4--add-a-filename-format)).

#### Step 2: Add the product

```yaml
# pkg/defaults/specs/products/example_product_spec.yaml

name: example

products:

  DCB:
    description: >
      Daily differential code biases in Bias-SINEX.
      ex: EXA0MGXRAP_20250150000_01D_01D_DCB.BSX.gz

    formats:

      - format: PRODUCT        # a key in formats/
        version: "1"
        variant: default
        constraints:
          LEN: "01D"
          CNT: "DCB"
          FMT: "BSX"

  LEO_ORBIT:
    description: >
      Orbits of a low Earth orbiter, one file per mission and day.

    formats:

      - format: MISSION_PRODUCT
        version: "1"
        variant: default
        constraints:
          CNT: "ORB"
          FMT: "SP3"
```

(`LEO_ORBIT` uses the format added in Scenario 4.)

`format`, `version` and `variant` together name one filename template in
`formats/`. `constraints` fix fields of that template for this product. They
are what tells `DCB` from `ORBIT` when both use the `PRODUCT` template. A
constraint value is a literal (`"DCB"`) or, when it contains regular
expression characters, a pattern (`"0[12]D"`).

A product may list several entries under `formats`, one per filename shape it
comes in, as `RINEX_OBS` does for RINEX 2, 3 and 4. An entry that leaves out
`version` or `variant` gets `"1"` or `default`.

#### Step 3: Offer it at a center

Append an offering to the center's `products` list, or to a file that extends
the center:

```yaml
# pkg/defaults/specs/centers/exa_extra.yaml

extends: EXA

products:
  - id: exa_dcb
    product_name: DCB
    server_id: exa_https
    available: true
    description: Example daily differential code biases
    parameters:
      - {name: AAA, value: EXA}
      - {name: TTT, value: RAP}
      - {name: PPP, value: MGX}
    directory: {pattern: "gnss/products/{GPSWEEK}/"}
```

#### Step 4: Give it a place in the local cache

A product with no place in a layout can be searched for but not downloaded.
See [Scenario 7](#scenario-7--add-a-cache-layout-entry).

#### Step 5: Add it to a dependency (optional)

If a processing task should get the product automatically, add a requirement
for it to the task's file in `dependencies/`:

```yaml
  - spec: DCB
    required: false           # leave out, or set true, if the task cannot run without it
```

See [Scenario 8](#scenario-8--add-a-dependency).

---

### Scenario 4 — Add a filename format

**Who needs this:** Anyone adding a product whose filenames do not fit an
existing template.

A format is a top-level key in a file in `pkg/defaults/specs/formats/`. Under
it are `versions`, and under each version `variants`. A variant is one
filename template with the list of fields it uses:

```yaml
# pkg/defaults/specs/formats/example_format_spec.yaml

MISSION_PRODUCT:
  name: MISSION_PRODUCT
  versions:
    "1":
      name: "1"
      variants:
        default:
          name: MISSION_PRODUCT
          version: "1"
          variant: default
          parameters:
            - name: MISSION
            - name: YYYY
            - name: DDD
            - name: CNT
            - name: FMT
          filename: "{MISSION}_{YYYY}{DDD}_{CNT}.{FMT}.*"
```

- A product refers to the variant as `format: MISSION_PRODUCT`,
  `version: "1"`, `variant: default`. These are the map keys (the top-level
  key, the key under `versions` and the key under `variants`); the `name`,
  `version` and `variant` values inside are not what is matched.
- Each entry in `parameters` names a field declared in `meta/`. An entry may
  carry its own `pattern` or `description`, which replaces the declared one
  for this variant only.
- `filename` is the template. Every `{FIELD}` in it must be a declared
  parameter, or be given a pattern by the format's `parameters` entry or the
  product's constraints; otherwise compiling a product that uses the format
  fails. A trailing `.*` stands for an optional compression suffix (`.gz`,
  `.Z`, `.bz2` or `.zip`).

`MISSION` is not a built-in parameter, so this format also needs
[Scenario 5](#scenario-5--add-a-parameter). An offering of a product in this
format then lists the missions the center serves:

```yaml
  # appended to the products list in exa_extra.yaml

  - id: exa_leo_orbit
    product_name: LEO_ORBIT
    server_id: exa_https
    available: true
    description: Example LEO orbits, one file per mission and day
    parameters:
      - {name: MISSION, value: GRACE}
      - {name: MISSION, value: SWARM}
    directory: {pattern: "leo/{YYYY}/{DDD}/"}
```

---

### Scenario 5 — Add a parameter

**Who needs this:** Anyone whose filenames or directories carry a field the
catalog does not track yet.

A *parameter* is one field of a filename or directory template, such as `AAA`
or `GPSWEEK`. Parameters are declared in `pkg/defaults/specs/meta/`.

#### Existing parameters

The fields of the IGS long filename, as `meta/meta_spec.yaml` declares them:

| Parameter | Pattern | Derivation | Meaning |
|---|---|---|---|
| `AAA` | `[a-zA-Z0-9]{3}` | enum | Analysis center code (WUM, COD, …) |
| `V` | `[0-9]` | enum | Version or solution identifier |
| `PPP` | `[A-Z0-9]{3}` | enum | Campaign or project code (OPS, MGX, DEM) |
| `TTT` | `[A-Z]{3}` | enum | Solution type (FIN, RAP, ULT, RTS, …) |
| `YYYY` | `\d{4}` | computed | 4-digit year |
| `DDD` | `\d{3}` | computed | Day of year (001–366) |
| `HH` | `\d{2}` | computed | Hour of day |
| `MM` | `\d{2}` | computed | Minute of hour |
| `LEN` | `\d{2}[DHMS]` | enum | Product length (01D) |
| `SMP` | `\d{2}[DHMS]` | enum | Sampling interval (30S, 05M, 15M) |
| `CNT` | `[A-Z]{3}` | enum | Content type (ORB, CLK, ERP, …) |
| `FMT` | `[A-Z0-9]{3}` | enum | Format code (SP3, CLK, BIA, …) |
| `GPSWEEK` | `\d{4}` | computed | GPS week number |

The file also declares the station and RINEX fields (`SSSS`, `MONUMENT`, `R`,
`CCC`, `S`, `D`, `T`, `DDU`, `FRU`, …), the other date fields (`YY`, `MONTH`,
`DAY`), the VMF fields, the LEO fields and `REFFRAME`, the IGS reference
frame. `meta/gipsyx_meta.yaml` adds `GNSSEXT`.

#### Adding a new parameter

Each parameter is a list of single-key entries, not one map:

```yaml
# pkg/defaults/specs/meta/example_meta.yaml

MISSION:
  - pattern: "[A-Z0-9]{3,6}"
  - description: Mission identifier for a low Earth orbiter (e.g., "GRACE", "SWARM")
  - derivation: enum
```

| Key | Meaning |
|---|---|
| `pattern` | Regular expression for the field's values. It matches filenames and checks values given in queries. |
| `description` | Free text. |
| `derivation` | `enum`: the value is chosen (listed in center files, given in queries). `computed`: the value comes from the date. |

Any other key, or the same key twice in one parameter, is an error.

A `computed` parameter needs a function that derives it from a date. Those are
Go code, in `pkg/model/catalog/compute.go`, and exist for `YYYY`, `YY`,
`MONTH`, `DAY`, `DDD`, `HH`, `MM`, `GPSWEEK` and `REFFRAME`. Declaring any
other parameter `computed` is a compile error, so a new date-derived field is
a code change (Part 2), not a spec change.

After declaring the parameter, use it in a format's `parameters` list and
`filename`, and in center files' `parameters` entries, exactly as you would
`AAA` or `TTT`.

---

### Scenario 6 — Add a readable query name

**Who needs this:** Anyone who wants callers to write `campaign` instead of
`PPP`, or `MGEX` instead of `MGX`.

A *readable name* stands for a parameter, and may also name some of its
values. It is accepted wherever a parameter is named: the `Where` and `Prefer`
methods of a query, and a dependency's preferences, constraints and coherence
fields. Readable names are declared in `pkg/defaults/specs/query/`. The
built-in file, `query_spec.yaml`, declares `prodquality` (for `TTT`, with the
values `FINAL`, `RAPID` and `ULTRA`), `agency` (`CCC`), `analysiscenter`
(`AAA`) and `station` (`SSSS`).

```yaml
# added under names: in pkg/defaults/specs/query/query_spec.yaml,
# or as a file of its own in the same folder

names:

  campaign:
    field: PPP
    description: The campaign or project a solution belongs to
    values:
      OPERATIONAL: OPS
      MGEX: MGX
```

| Key | Meaning |
|---|---|
| `names.<name>` | The readable name. |
| `field` | The parameter it stands for. Required. |
| `description` | Free text. |
| `values` | Readable value → code. Optional. A code that is not listed is still accepted if it fits the parameter's pattern. |

The rules the compiler checks:

- `field` must be a declared parameter, and not a computed one: the date sets
  those.
- Each code under `values` must match the parameter's pattern.
- Names match in any case, and a name may not be the same as a parameter or
  as another readable name. `mission` cannot name `MISSION`, for instance.

With the entry above, these two filters mean the same:

```go
q.Where("campaign", "MGEX")
q.Where("PPP", "MGX")
```

---

### Scenario 7 — Add a cache layout entry

**Who needs this:** Anyone adding a product that should be downloadable.

The local cache is a directory, given as `app.Options.BaseDir`. A *layout*
says where under that directory each product is stored. A layout is a file in
`pkg/defaults/specs/cache/` with named *collections*; each collection is one
directory template and the products kept there.

```yaml
# pkg/defaults/specs/cache/example_cache.yaml

name: example
description: >
  Where the example products are stored.

collections:
  bias:
    directory: "{YYYY}/{DDD}/bias"
    temporal: daily
    description: "Differential code biases"
    items:
      - DCB

  leo_orbit:
    directory: "{YYYY}/{DDD}/leo/{MISSION}"
    temporal: daily
    keep_compressed: true
    description: "LEO orbits, kept as published"
    items:
      - LEO_ORBIT
```

With `BaseDir` set to `/data/gnss`, a `DCB` file for 15 January 2025 is stored
in `/data/gnss/2025/015/bias/`.

| Key | Meaning |
|---|---|
| `name` | Layout name. Required, and unique across layout files. |
| `collections.<name>.directory` | Directory template, relative to the cache directory. Every `{FIELD}` must be a declared parameter. |
| `collections.<name>.items` | The products stored there, by name. |
| `collections.<name>.keep_compressed` | `true` keeps `.gz` files as published. The default, `false`, stores them expanded. |
| `collections.<name>.temporal` | `daily`, `hourly` or `static`. Descriptive only. |
| `collections.<name>.description` | Free text. |

A product belongs to at most one collection across all layouts, and listing
it twice is a compile error. To store a new product beside existing ones, add
it to the `items` of a collection in `cache/cache_config.yaml` instead of
writing a new layout; that file is vendored, so comment the change.

A product that no collection lists can still be searched for, but a download
of it fails with `fetch: no layout stores <PRODUCT> locally`.

---

### Scenario 8 — Add a dependency

**Who needs this:** Anyone defining the products one processing task needs
together, or encoding which sources a campaign prefers.

A *dependency* is one YAML file: a named list of products (its
*requirements*), the order of preference between sources, and optionally the
groups of products that must match each other. The built-in ones are
`gipsyx-final`, `gipsyx-rapid`, `pride-pppar`, `pride-pppar-final` and
`pride-pppar-realtime`.

```yaml
# pkg/defaults/specs/dependencies/my-processor.yaml

name: my-processor
description: Orbit, clock and bias for one day, final if there is one.
package: EXAMPLE
task: PPP

preferences:
  - parameter: prodquality          # a readable name; TTT works too
    sorting: [FINAL, RAPID, ULTRA]
    description: Prefer final solutions, then rapid, then ultra-rapid.
  - parameter: analysiscenter
    sorting: [WUM, COD, GFZ, ESA]

bundles:
  - name: precise-products
    members: [ORBIT, CLOCK, BIA]
    coherence: [AAA, TTT, PPP]      # the default when the key is left out

dependencies:
  - spec: ORBIT
    required: true
    description: Precise satellite orbits (SP3)

  - spec: CLOCK
    required: true
    description: Precise satellite clocks (CLK)

  - spec: BIA
    required: false                 # optional for float PPP
    description: Observable-specific signal biases

  - spec: ATTATX
    description: Antenna phase center corrections (ANTEX)

  - spec: RNX3_BRDC
    required: false
    constraints: {agency: [IGS, IGN]}   # one value, or any of a list
```

| Key | Meaning |
|---|---|
| `name` | The name the dependency is resolved under. Required. |
| `description`, `package`, `task` | What it is for. Free text. |
| `preferences[]` | `parameter` and `sorting`: the parameter's values, best first. A preference ranks candidates and never excludes one; a value that is not listed ranks last. |
| `bundles[]` | `name`, `members` (product names) and `coherence` (the parameters the members' files must agree on). |
| `dependencies[]` | The requirements: `spec` (a product name), `required` (default `true`), `description` and `constraints` (parameter → one value or a list). |

How the file is used:

- A dependency is used as written. Nothing compiles it, and loading it checks
  only its keys and its `name`. A product or parameter the catalog does not
  have is reported when the dependency is resolved, against the requirement
  that names it.
- Only the first preference is tried one value at a time to narrow which
  servers are asked. Put the one that matters most first.
- The members of a bundle are taken from one *family*: files that agree on
  every coherence parameter, such as the same center, solution type and
  campaign. A bundle resolves whole, to the best-ranked family that has every
  required member, or not at all.
- Keys the Python packages use but this module does not implement, such as
  `refresh_on_force`, are load errors.

A file in `pkg/defaults/specs/dependencies/` is built in: `defaults.App` adds
it, and `a.Dependency("my-processor")` finds it by name. A file kept anywhere
else is loaded and added by the caller. (Do not do both: adding a second
dependency with a name already added is an error.)

```go
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
)

func main() {
	a, err := defaults.App(app.Options{BaseDir: "/data/gnss"})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	dep, err := specifications.LoadDependency("my-processor.yaml")
	if err != nil {
		log.Fatal(err)
	}
	if err := a.AddDependency(dep); err != nil {
		log.Fatal(err)
	}

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// DryRun finds every requirement and downloads nothing.
	res, err := a.Dependency("my-processor").On(day).Resolve(context.Background(), resolve.Options{DryRun: true})
	for _, item := range res.Items {
		fmt.Printf("%-8s %-10s %s\n", item.Status, item.Requirement.Product, item.URI())
	}
	if err != nil {
		log.Fatal(err) // a required product was not found; the items say which
	}
}
```

Without `DryRun`, the same call downloads what is missing into the cache
directory, and `res.Path("ORBIT")` returns where a product's file is.
There are no lockfiles: resolving again finds the files already in the cache
directory and asks no server for them.

---

### Trying a spec outside the source tree

A spec does not have to be in `pkg/defaults/specs/` to be tried. Put the files
in a directory of your own with the same folder names, and add that tree on
top of the built-in specs:

```text
my-specs/
├── meta/example_meta.yaml
├── query/campaign.yaml
├── formats/example_format_spec.yaml
├── products/example_product_spec.yaml
├── centers/exa_config.yaml
├── centers/exa_mirror.yaml
├── centers/exa_extra.yaml
└── cache/example_cache.yaml
```

The files depend on each other: `products/example_product_spec.yaml` declares
`LEO_ORBIT` in the `MISSION_PRODUCT` format, which uses the `MISSION`
parameter, so those three go together, as do the center and cache files that
name `DCB` and `LEO_ORBIT`.

```go
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
)

func main() {
	src, err := defaults.Sources() // the built-in specs, not yet compiled
	if err != nil {
		log.Fatal(err)
	}
	if err := src.AddTreeFS(os.DirFS("my-specs"), "my-specs"); err != nil {
		log.Fatal(err) // a file that does not decode
	}
	cat, err := catalog.Compile(src)
	if err != nil {
		log.Fatal(err) // every fault found, with file and line
	}

	a, err := app.New(cat, app.Options{BaseDir: "/data/gnss"})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	for _, o := range a.Catalog().Offerings("EXA", "") {
		fmt.Println(o.ID(), o.Product.ID(), o.Server().URL())
	}
}
```

Each folder in the tree is optional. An added tree may only add definitions,
never redefine a built-in one; it reaches an existing center with `extends`.
`AddTreeFS` does not read a `dependencies/` folder: dependencies are not part
of a catalog, and are loaded with `specifications.LoadDependency` as in
Scenario 8.

`app.New` adds no dependencies. A program that wants the built-in ones on a
catalog of its own gets them from `defaults.Dependencies()` and adds each with
`AddDependency`.

Every YAML example in this guide was compiled this way, as the one tree above
on top of the built-in specs, with the Scenario 6 name in a file of its own,
`query/campaign.yaml`.

The other way in is the `GNSSOMMELIER_SPECS` environment variable, read by
`defaults.App`. It names a directory that *replaces* the built-in specs whole,
so it must be a complete tree, with at least one file in each of `meta/`,
`formats/` and `products/`. No dependencies are added in that case.

---

### Spec PR checklist

- [ ] New files are in the right folder of `pkg/defaults/specs/` and end in `.yaml`
- [ ] Additions are in a new file where possible; an edit to a vendored file carries a comment saying what was changed
- [ ] Keys and indentation follow the existing files; a new parameter has `pattern` and `derivation`
- [ ] A new product has an offering in at least one center and a place in a cache layout
- [ ] `go build ./...` and `go test ./...` pass (see the note below)
- [ ] Manual spot-check: `a.Query().ForProduct(...).On(day).FromHostSources(...).Search(ctx)` returns the expected files

**A note on the golden tests.** `pkg/model/catalog` has two tests,
`TestOfferingsMatchGolden` and `TestProductsMatchGolden`, that compare the
compiled built-in catalog with data frozen in `pkg/model/catalog/testdata`.
A new built-in center, offering or product changes what they compare, so they
fail. The repository's rule is that this data is not edited just to make a
test pass (`docs/adr/0015-tests-need-no-network.md`). Say in the pull
request which entries the change adds, so the update to the golden data can be
reviewed as part of it. A new parameter, format, readable name, cache
collection or dependency on its own does not touch them.

---

## Part 2 — Code contributions

### Bug reports

Open an issue in the module's repository, `github.com/EarthScope/GNSSomellier-Go`,
and include:

- The smallest Go program that reproduces the problem
- The full error text. Spec faults carry a file and line; keep them
- The Go version (`go version`) and the module version (`go list -m github.com/EarthScope/GNSSomellier-Go`, run in the module that imports it)
- For search and download failures: the date, the product name and the center ID

If the failure is specific to a server or protocol (a timeout, a refused
login), print the search report's failures. Each one names the center, the
server, the directory and the cause:

```go
report, err := q.Search(ctx)
for _, f := range report.Failures {
	fmt.Println(f.Source, f.Server.URL(), f.Dir, f.Err)
}
```

An empty `Results` with a non-empty `Failures` means "could not tell", not
"nothing there". If the program sets `app.Options.Network.HealthFile`, say so:
a server remembered there as down is skipped without being asked.

### Suggesting features

Open an issue describing:

1. **The workflow** — what processing scenario needs this? Name the IGS
   product, center or filename convention if there is one.
2. **What you tried** — a query with `Where` and `Prefer`, a dependency file
   of your own, or a spec added as in Part 1?
3. **The gap** — what cannot be said with the current API or the YAML keys?

A suggestion backed by a concrete use case moves faster than an abstract API
request. If you are unsure whether something is a spec (a YAML file) or a code
change, describe the use case and we will help find the right layer.

### Making a code change

The code is arranged in layers by folder, and imports point down only:
`pkg/defaults` → `pkg/app` → `pkg/services` → `pkg/adapters` → `pkg/model`.
Packages in the same folder may import each other. Most changes land in one
package:

| What you are changing | Where it lives |
|---|---|
| A center, server, product, format, parameter, readable name, layout or dependency | YAML in `pkg/defaults/specs/` — no code needed |
| How a YAML key is decoded, or a new key | `pkg/model/specifications` |
| A compile check, or a new computed parameter | `pkg/model/catalog` (`compute.go` for the date functions) |
| How a query becomes directories and filename patterns | `pkg/model/query` |
| A protocol, connection limits, retries, server health | `pkg/adapters/network` |
| Provenance files written beside downloads | `pkg/adapters/provenance` |
| Walking mirrors, matching filenames, ranking results | `pkg/services/search` |
| Downloading, verifying and storing a file | `pkg/services/fetch` |
| Dependency resolution, bundles and families | `pkg/services/resolve` |
| The fluent query and resolution builders (`Where`, `Prefer`, `OnRange`) | `pkg/app` |
| The built-in catalog and `GNSSOMMELIER_SPECS` | `pkg/defaults` |

[docs/architecture.md](docs/architecture.md) describes the layers, and the
decisions behind them are recorded in `docs/adr/`.

Before opening a pull request (PR) for a code change:

1. **Check the issue tracker** — a related issue may already exist or be in
   progress.
2. **Open an issue first** for non-trivial changes (a new protocol, a new
   YAML key, a change to how resolution ranks or cascades). A short discussion
   first avoids wasted effort.
3. **Read the decision record** for the area you are changing. A decision in
   `docs/adr/` is not re-argued without new information; to change one, add a
   record that supersedes it.
4. **Keep the scope narrow.** A PR that changes retry behaviour should not
   also refactor the connection pool. Separate concerns into separate PRs.

### Code style

- Formatting: `gofmt` (`gofmt -l .` prints nothing)
- Static checks: `go vet ./...` and staticcheck
  (`go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...`)
- Doc comments on every exported package, type, function and field, starting
  with the name they describe
- A package goes in the folder of its layer and imports only its own folder
  and the folders below (`docs/adr/0001-layers-by-folder.md`). Nothing
  enforces this yet, so check it when adding an import
- An interface is added only when a second implementation exists. Until then
  a service takes the concrete type (`docs/adr/0012-interfaces-need-two-adapters.md`)
- A new protocol is a value of `catalog.Protocol` in
  `pkg/model/catalog/server.go` and a backend in `pkg/adapters/network`. No
  other package branches on the protocol to talk to a server; the search
  only ranks by it, as a tiebreak, in the protocol order in
  `pkg/services/search/rank.go`
- Every package under `pkg/` has tests, and no test needs a network: a
  scripted `search.Lister` stands in for the servers in `search`, and a
  temporary directory served as a `file` server in `fetch`. Checks that need
  the real servers stay as `//go:build ignore` scripts in `dev/`
  (`docs/adr/0015-tests-need-no-network.md`)

### Code PR checklist

Continuous integration (CI), in `.github/workflows/go.yml`, runs the first five checks on every pull
request and every push to `main`.

- [ ] `gofmt -l .` prints nothing
- [ ] `go vet ./...` passes
- [ ] staticcheck passes
- [ ] `go test -race ./...` passes, and new behaviour comes with a test that needs no network
- [ ] govulncheck (`go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`) passes
- [ ] New exported names have doc comments
- [ ] No new upward import between layers
- [ ] No change to the YAML keys without an issue that discusses it. Decoding is strict, so a renamed or removed key breaks existing spec files
- [ ] A change that reverses a recorded decision adds a record in `docs/adr/`
