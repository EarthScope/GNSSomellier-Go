# YAML Configuration Reference

The module is driven by YAML specification files ("specs"). They say which
fields a product filename is made of, which products exist, which data centers
serve them and from where, and where a downloaded file is stored. This
separates data from code: adding an analysis center or a product needs a new
YAML file, not new Go code. The one exception is a new date-derived parameter,
whose function lives in Go (see [Computed parameter values](#computed-parameter-values)).

> Source path: `pkg/defaults/specs/`

The built-in specs are embedded in the compiled program (`specs.FS` in
`pkg/defaults/specs/embed.go`), so nothing has to be on disk at run time. Most
files are a vendored copy of the Python project's spec data; the files with
`gipsyx` in their name, the `query/` folder and the `dependencies/` folder
belong to this module.

```text
pkg/defaults/specs/
├── meta/           parameters: the fields filenames and directories are made of
├── query/          readable names for parameters and their values
├── formats/        the filename structure of each format
├── products/       product types and the formats they come in
├── centers/        one file per data center: its servers and what it offers
├── cache/          where products are stored in the local cache directory
└── dependencies/   one file per processing task: the products it needs
```

---

## How the files are read

**The folder decides the kind.** Every `*.yaml` file in a folder is read, in
sorted order, as the kind of spec that folder holds. File names carry no
meaning, so a second file in `products/` simply adds more products. Each folder
is optional when adding a tree to existing specs.

**Decoding is strict.** The structs that decode the files are in
`pkg/model/specifications`. A key with no matching struct field is an error
that names the file, so a misspelled or unsupported key fails the load instead
of being silently ignored. In the key tables below, *yes* in the Required
column means the loader or the compiler rejects a file without the key;
*expected* means nothing checks for it, but the entry is of no use without it.
Scalars that are sometimes quoted and sometimes bare
(`"2"` and `2`) are both read as strings, and several list fields also accept a
single value.

**Loading has two steps.** The files are first decoded one at a time into a
`catalog.Sources`. `catalog.Compile` then checks them against each other (a
center naming a product, a layout naming a field) and returns a read-only
`catalog.Catalog`. Compile reports every fault it can find in one error, one
per line, each starting with the file of the entry at fault and, where it is
known, its line.

`dependencies/` is the exception: a dependency is not part of the catalog. Each
file is loaded on its own with `specifications.LoadDependency` and added to an
`app.App` with `AddDependency`.

### Using your own specs

The entry points for supplying specs are all in `pkg/defaults`:

| Entry point | What it does |
|---|---|
| `defaults.App(o)` | Uses the built-in specs and adds the built-in dependencies. |
| `$GNSSOMMELIER_SPECS` | When this environment variable names a directory, `defaults.App` uses the specs in that directory *instead of* the built-in ones, and adds no dependencies. |
| `defaults.LoadCatalog(dir)` | Compiles the tree in `dir` on its own. The tree must hold at least one file in each of `meta/`, `formats/` and `products/`. |
| `defaults.Sources()` | Returns the built-in specs decoded but not compiled, so more files can be added before compiling. |

Adding a tree of your own on top of the built-in specs:

```go
package main

import (
	"log"
	"os"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

func main() {
	// Start from the built-in specifications and add a tree of your own.
	src, err := defaults.Sources()
	if err != nil {
		log.Fatal(err)
	}
	if err := src.AddTreeFS(os.DirFS("my-specs"), "my-specs"); err != nil {
		log.Fatal(err)
	}
	cat, err := catalog.Compile(src)
	if err != nil {
		log.Fatal(err) // every fault found, each with its file and line
	}

	a, err := app.New(cat, app.Options{BaseDir: "/data/gnss"})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	// Dependencies are not part of the catalog; add each one by hand.
	dep, err := specifications.LoadDependency("my-specs/dependencies/my-products.yaml")
	if err != nil {
		log.Fatal(err)
	}
	if err := a.AddDependency(dep); err != nil {
		log.Fatal(err)
	}
}
```

`AddTreeFS` reads `meta/`, `query/`, `formats/`, `products/`, `centers/` and
`cache/`. It does not read a `dependencies/` folder. A name declared twice
(a parameter, a product, a center `id`, a layout `name`) is a compile error,
so an added tree extends the built-in specs and cannot redefine them.

There is no user configuration file. Everything else is set in code, through
`app.Options`.

---

## `meta/` — Parameter Specifications

**Files:** `meta_spec.yaml`, `gipsyx_meta.yaml`

The glossary of every *parameter*: a named field that appears in a product
filename or directory (`SSSS`, `YYYY`, `AAA`, `TTT`, `FMT`, `GPSWEEK`, and so
on). The top-level key is the parameter's name. Each parameter maps to a *list
of single-key entries*, not to one mapping:

```yaml
YYYY:
  - pattern: "\\d{4}"                 # 4-digit year
  - description: 4-digit year (e.g., "2024")
  - derivation: computed

TTT:
  - pattern: "[A-Z]{3}"                # solution type (FIN, RAP, ULT, …)
  - derivation: enum
```

| Key | Required | Meaning |
|---|---|---|
| `pattern` | no | Regular expression a value of the parameter matches. It must match the whole value. It is used to recognize the parameter in existing filenames and to check values given in queries. With no pattern, any value is accepted. |
| `description` | no | Plain-English explanation of what the parameter represents. |
| `derivation` | no | `enum` (chosen from a set) or `computed` (derived from the date). Only `computed` is checked: the parameter must then be one the module can compute (see below). |

Any other key, or the same key given twice for one parameter, is an error. A
file that declares no parameters is an error.

### Computed parameter values

A computed parameter gets its value from the date being asked for, so a query
never supplies it. Whether a parameter is computed is decided by its name, not
by its `derivation` key: a parameter is computed when
`pkg/model/catalog/compute.go` has a function for that name. Those names are:

| Parameter | Value |
|---|---|
| `YYYY` | 4-digit year |
| `YY` | 2-digit year |
| `MONTH` | 2-digit month |
| `DAY` | 2-digit day of month |
| `DDD` | 3-digit day of year |
| `HH` | 2-digit hour |
| `MM` | 2-digit minute |
| `GPSWEEK` | GPS (Global Positioning System) week number, counted from 6 January 1980 |
| `REFFRAME` | The IGS (International GNSS Service) reference frame in effect on the date (`igs05`, `igs08`, `igs14` or `igs20`) |

Dates are taken in UTC (Coordinated Universal Time). A parameter declared
`derivation: computed` whose name is not in this list is a compile error.

---

## `query/` — Readable Parameter Names

**File:** `query_spec.yaml`

Gives parameters, and some of their values, names that are easier to read than
the three-letter codes. A readable name is accepted wherever a parameter is
named: in a query's filters, and in a dependency's preferences, bundle
coherence fields and constraints.

```yaml
names:

  prodquality:
    field: TTT
    description: Solution quality, by latency tier
    values:
      FINAL: FIN      # highest quality, about two weeks behind
      RAPID: RAP      # next day
      ULTRA: ULT      # ultra-rapid, hours behind

  agency:
    field: CCC
    description: The agency/country providing the data, i.e. IGS or USA
```

| Key | Required | Meaning |
|---|---|---|
| `names.<name>` | no | The readable name. A file may declare none. |
| `names.<name>.field` | yes | The parameter the name stands for. It must be declared in `meta/` and must not be computed. |
| `names.<name>.description` | no | Free text. |
| `names.<name>.values` | no | Readable value → code. Each code must match the parameter's pattern. |

Names and readable values match in any case. A code that fits the parameter's
pattern is always accepted too, so `prodquality=FINAL` and `TTT=FIN` mean the
same thing. A readable name may not be the same as a parameter's own name or
as another readable name.

The names shipped are:

| Readable name | Parameter | Readable values |
|---|---|---|
| `prodquality` | `TTT` | `FINAL` (`FIN`), `RAPID` (`RAP`), `ULTRA` (`ULT`) |
| `agency` | `CCC` | none |
| `analysiscenter` | `AAA` | none |
| `station` | `SSSS` | none |

The data center a file is downloaded from (`CDDIS`, `BKG`, …) is not a
parameter and has no readable name. It is the `id` of a center file.

This folder is specific to this module. The Python project's `query_config.yaml`,
with its axis definitions and per-product query profiles, is not used.

---

## `formats/` — Format Specifications

**Files:** `format_spec.yaml`, `gipsyx_format_spec.yaml`

The concrete filename structure of each *format*. The top-level key is the
format name; under it are `versions`, and under each version `variants`. A
variant is one filename shape. The built-in formats are `RINEX`, `PRODUCT`,
`TABLE`, `VIENNA_MAPPING_FUNCTIONS`, `LEO_L1B`, `ANTENNAE` and
`JPL_GNSS_PRODUCTS`.

```yaml
PRODUCT:
  name: PRODUCT
  versions:
    "1":
      name: "1"
      variants:
        default:
          name: PRODUCT
          version: "1"
          variant: default
          parameters:
            - name: AAA
            - name: V
            - name: PPP
            - name: TTT
            - name: YYYY
            - name: DDD
            - name: HH
            - name: MM
            - name: LEN
            - name: SMP
            - name: CNT
            - name: FMT
          filename: "{AAA}{V}{PPP}{TTT}_{YYYY}{DDD}{HH}{MM}_{LEN}_{SMP}_{CNT}.{FMT}.*"
```

| Key | Meaning |
|---|---|
| `<FORMAT>.name` | Format name. |
| `<FORMAT>.versions.<v>.name` | Version name. |
| `…variants.<variant>.name` / `version` / `variant` | The variant's identity, repeated. |
| `…variants.<variant>.parameters[]` | The parameters the filename uses, in order. |
| `parameters[].name` | Normally a parameter declared in `meta/`. An undeclared name is accepted, but a filename field that is neither declared nor given a pattern (here or by a product's constraints) is a compile error. |
| `parameters[].pattern` | Optional. Replaces the parameter's declared pattern for this variant only. |
| `parameters[].description` | Optional. Replaces the declared description for this variant only. |
| `…variants.<variant>.filename` | Filename template. Each `{NAME}` placeholder is filled with that parameter's value. |

A variant is identified by the map keys it sits under, as
`format/version/variant` (for example `PRODUCT/1/default`). That is the key a
product binding refers to.

A pattern override looks like this, from the `VIENNA_MAPPING_FUNCTIONS` format:

```yaml
            - name: VMFHH
              pattern: "H(?:00|06|12|18)"
          filename: "{PRODUCT}_{YYYY}{MONTH}{DAY}.{VMFHH}"
```

A top-level entry with no `versions` block is skipped. A file with no formats
at all is an error.

---

## `products/` — Product Specifications

**Files:** `product_spec.yaml`, `gipsyx_product_spec.yaml`

The catalog of recognized GNSS (Global Navigation Satellite System) product
*types* (`ORBIT`, `CLOCK`, `BIA`, `IONEX`, `VMF`, `LEAP_SEC`, `JPL_GNSS_POS`,
…). Each product lists the format variants its files come in, and narrows them
with constraints.

```yaml
name: default

products:

  ORBIT:
    description: >
      Satellite orbit products providing precise ephemerides. ex: WMC0DEMFIN_20252270000_01D_05M_ORB.SP3

    formats:

      - format: PRODUCT
        version: "1"
        constraints:
          # One day for final and rapid orbits, two for ultra-rapid ones
          # (a day observed and a day predicted). Upstream pins "01D".
          LEN: "0[12]D"
          CNT: "ORB"
          FMT: "SP3"
        variant: default
```

| Key | Required | Meaning |
|---|---|---|
| `name` | no | Name of this set of products. |
| `products.<ID>` | yes, at least one | The product's name, used everywhere else to refer to it. |
| `products.<ID>.description` | no | What the product is. |
| `products.<ID>.formats[]` | expected | The format variants that can satisfy the product. A product with none is left out of the catalog. |
| `formats[].format` | yes | A format from `formats/`. |
| `formats[].version` | no | Version of that format. Defaults to `1`. |
| `formats[].variant` | no | Variant of that version. Defaults to `default`. |
| `formats[].constraints` | no | Parameter → value. A plain value pins the parameter (`CNT: "ORB"`). A value containing regular-expression characters narrows it to a pattern (`LEN: "0[12]D"`). |
| `formats[].file_templates` | no | A filename template to use in place of the variant's own. Only the first entry is used. |

`file_templates` is how fixed-name files are declared. The `TABLE` format has
an empty filename template, and each product supplies the name:

```yaml
  LEAP_SEC:
    description: >
      Leap second table providing scheduled and historical leap second information.

    formats:

      - format: TABLE
        version: "1"
        file_templates:
          - "leap.sec"
```

A binding that names an unknown format variant, or that ends up with no
filename template, is a compile error. So is a product name declared twice.

See [gnss-products.md](gnss-products.md) for what each product is.

---

## `centers/` — Data Center Configurations

**Files:** one YAML per center (for example `igs_config.yaml`,
`gfz_config.yaml`, `wuhan_config.yaml`), plus `jpl_gipsyx.yaml`, which extends
the JPL center.

Each file describes one *center*: an organization that serves product files.
It lists the center's servers and its *offerings*, that is, which products it
serves, with which parameter values, from which server and directory. The
built-in specs declare 16 centers. See [data-centers.md](data-centers.md) for
what each one serves.

### Center keys

| Key | Required | Meaning |
|---|---|---|
| `id` | one of `id` / `extends` | Short identifier (`COD`, `CDDIS`). |
| `extends` | one of `id` / `extends` | The `id` of a center declared in another file. This file adds servers and offerings to it. |
| `name` | no | Long name. |
| `description` | no | Background. |
| `website` | no | Documentation link. |
| `servers[]` | no | Endpoints; see below. |
| `products[]` | no | Offerings; see below. |

A file must set exactly one of `id` and `extends`. A center and the files that
extend it share one set of server IDs and one set of offering IDs; a duplicate
in either is a compile error. An extension may use a server its base declares,
as `jpl_gipsyx.yaml` does:

```yaml
extends: JPL

products:
  # ── Final ────────────────────────────────────────────────────────
  - id: jpl_gnss_meta_final
    product_name: JPL_GNSS_META
    server_id: jpl_sideshow
    available: true
    description: JPL native GipsyX meta file, Final solution
    parameters:
      - {name: TTT, value: FIN}
    directory: {pattern: "pub/JPL_GNSS_Products/Final/{YYYY}/"}
```

### Server keys

```yaml
servers:
  - id: cddis_ftps
    name: CDDIS FTPS
    hostname: "ftp://gdc.cddis.eosdis.nasa.gov"
    protocol: ftps
    auth_required: false
    max_connections: 4
```

(From `cddis_config.yaml`; the `description` is left out.)

| Key | Required | Meaning |
|---|---|---|
| `id` | expected | Server ID, referred to by an offering's `server_id`. |
| `name` | no | Human-readable name. |
| `hostname` | yes | A URL, `scheme://[user:password@]host[/base][?options]`, or a bare host name. For `s3` the host is the bucket name and the options configure the client. For `file` it is a directory path. |
| `protocol` | see meaning | `ftp`, `ftps`, `sftp`, `http`, `https`, `s3` or `file`. It may be left out when the hostname has a scheme; one of the two must give the protocol. When both are given they must agree, except that `ftps` may be written with an `ftp://` hostname, as CDDIS is. |
| `auth_required` | no | `true` when the server refuses anonymous access. Only `s3` servers use it: a bucket is read anonymously unless this is `true`, in which case the S3 client takes credentials from its provider's default chain. Other protocols ignore it. |
| `max_connections` | no | The most connections held open to the server at once. Absent or `0` means the default, 4. A negative number is an error. |
| `listing` | no | `false` for a server that cannot list its directories, such as an HTTP API with no index pages. A search then asks it for the file by exact name (a `HEAD` request over HTTP): the template's name, then that name with `.gz`, `.Z`, `.bz2` and `.zip` in turn; the first that exists is the match. A file whose name the query leaves open cannot be looked for there and fails with `search.ErrUnlistable`. Absent means `true`. No built-in server sets it. |
| `description` | no | Free text. |

### Authentication

For `ftp`, `ftps` and `sftp` servers, credentials come only from the
`hostname` URL. When the hostname carries no user name they are logged in to
as `anonymous`. GFZ's SFTP server writes its anonymous login into the URL
(`%40` is an encoded `@`):

```yaml
    hostname: "sftp://anonymous:anonymous%40isdc-data.gfz.de@isdc-data.gfz.de"
    protocol: sftp
```

For `https` servers, a user and password in the `hostname` URL win. Any other
HTTPS request is sent the credential that `network.Options.Credentials` gives
for the host it goes to, named without its port. This includes hosts a server
redirects to, and a cookie jar keeps the session cookie they set. A token is
sent as `Authorization: Bearer`; otherwise the user and password are sent as
basic authentication. Plain `http` requests are never sent a looked-up
credential.

`app.New` fills `Options.Credentials` from `network.DefaultNetrc()` when it is
nil: the file `$NETRC` names, otherwise `~/.netrc`. A missing file means no
credentials; a malformed one makes `app.New` fail. `network.Netrc(path)` reads
another file and `network.Static(map)` takes a map. A `default` entry in the
file is sent to every HTTPS host that has no `machine` entry of its own.

This is how NASA Earthdata sign-in works. The archive redirects to
`urs.earthdata.nasa.gov`, which is sent its own entry:

```
machine urs.earthdata.nasa.gov login <user> password <password>
```

The archive itself is never sent that credential. A refusal (HTTP 401 or 403,
or a redirect to another host that answers with a web page, which is a
sign-in form) fails with `network.ErrDenied` and is not retried.

CDDIS is declared as FTPS (explicit TLS) with no user name, so it is logged in
to anonymously. No CDDIS HTTPS server is declared: without a netrc entry its
copies would fail with `ErrDenied` and turn "missing" results into
"unreachable". For `s3` servers, see `auth_required` above.

### S3 servers

S3 appears here only as a protocol for *reading* from a data center. A bucket
outside AWS gives its endpoint in the hostname's options, as COD's does:

```yaml
    hostname: "s3://aiub?endpoint=https://zhw-b.s3.cloud.switch.ch&region=us-east-1&use_path_style=true&response_checksum_validation=when_required"
    protocol: s3
    auth_required: false
```

### Offering (`products[]`) keys

```yaml
  - id: cddis_orbit
    product_name: ORBIT
    server_id: cddis_ftps
    available: true
    description: Precise orbits (mirrors all IGS ACs)
    parameters:
      - {name: AAA, value: IGS}
      - {name: AAA, value: WUM}
      - {name: TTT, value: FIN}
      - {name: TTT, value: RAP}
      - {name: PPP, value: OPS}
      - {name: SMP, value: "05M"}
    directory: {pattern: "gnss/products/{GPSWEEK}/"}
```

(Shortened from `cddis_config.yaml`, which lists more values.)

| Key | Required | Meaning |
|---|---|---|
| `id` | expected | Offering ID, unique within the center. |
| `product_name` | yes | The product (from `products/`) offered. |
| `server_id` | yes | The server the files are on. |
| `available` | no | Defaults to `true`. An offering set to `false` is not compiled; its `id` still counts toward duplicates. |
| `description` | no | Free text. |
| `product_version` | no | One format version or a list. Limits the offering to those versions of the product's format. Absent means all. |
| `parameters[]` | no | The parameter values the center serves. Each entry has a `name` and either a `value` or a `pattern`. Repeating a `name` lists several values. A `pattern` replaces the parameter's pattern for this offering. |
| `directory.pattern` | yes | Directory template on the server, such as `gnss/products/{GPSWEEK}/`. |
| `checksum` | no | A digest of the file as served, written `sha256:<hex>`, that a downloaded file is checked against. No built-in center sets it. |

An offering that names an unknown server or product, or has no directory
pattern, is a compile error.

---

## `cache/` — Local Storage Layouts

**Files:** `cache_config.yaml`, `gipsyx_cache.yaml`

Dictates how downloaded products are organized in the local cache directory.
The directory itself is not in these files: it is given in code, as
`app.Options.BaseDir` (for example `/data/gnss`). A *layout* only says what
goes where beneath it, in named *collections*.

```yaml
name: gipsyx
description: >
  Where JPL native GipsyX products are stored.

collections:
  jpl_gnss:
    directory: "GIPSYX_GNSS_Products/{TTT}/{YYYY}"
    temporal: daily
    keep_compressed: true
    description: "JPL native GipsyX products and Rapid completion markers"
    items:
      - JPL_GNSS_META
      - JPL_GNSS_EO
```

(Shortened from `gipsyx_cache.yaml`, which lists seven items.)

| Key | Required | Meaning |
|---|---|---|
| `name` | yes | Layout name. It must be unique across layouts. |
| `description` | no | Free text. |
| `collections.<name>.directory` | expected | Directory template, relative to the cache directory. Every `{NAME}` in it must be a parameter declared in `meta/`. |
| `collections.<name>.temporal` | no | `daily`, `hourly` or `static`: how often the products change. |
| `collections.<name>.description` | no | Free text. |
| `collections.<name>.items` | no | The products stored in this collection, by name. A product may be listed in at most one collection across all layouts. |
| `collections.<name>.keep_compressed` | no | `true` stores `.gz` files as published. The default, `false`, stores them expanded, under the name without `.gz`. |

The collections in `cache_config.yaml` (its layout name is `local_config`):

| Collection | Directory | Contents |
|---|---|---|
| `products` | `{YYYY}/{DDD}/products` | `ORBIT`, `CLOCK`, `ERP`, `BIA`, `ATTOBX` |
| `rinex` | `{YYYY}/{DDD}/rinex` | `RNX3_BRDC`, `RINEX_NAV`, `RINEX_MET`, `RINEX_OBS` |
| `common` | `{YYYY}/{DDD}/common` | `IONEX`, `VMF` |
| `table` | `table` | `ATTATX`, `LEAP_SEC`, `SAT_PARAMS`, `OROGRAPHY` |
| `lockfiles` | `dependency_lockfiles` | none |
| `leo` | `{YYYY}/{DDD}/leo` | `LEO_L1B` |

`gipsyx_cache.yaml` adds one collection, `jpl_gnss`, at
`GIPSYX_GNSS_Products/{TTT}/{YYYY}`, for the seven `JPL_GNSS_*` products.

A product that no collection lists has nowhere to be stored, so it can be
searched for but not downloaded. `OROGRAPHY_1X1`, `OROGRAPHY_5X5`, `SINEX` and
`TROP` are in that position in the built-in specs.

The `lockfiles` collection is carried over from the vendored file and has no
items. This module writes no lockfiles. It records where each file came from
in a `<file>_prov.json` file next to the product.

### Cloud storage

The local cache is a directory on the local filesystem. `app.New` rejects a
`BaseDir` that contains `://`, so an S3 or other object-store URI cannot be
used as the cache.

---

## `dependencies/` — Product Dependency Specifications

**Files:** one YAML per processing task: `gipsyx-final.yaml`,
`gipsyx-rapid.yaml`, `pride-pppar.yaml`, `pride-pppar-final.yaml`,
`pride-pppar-realtime.yaml`

A *dependency* bundles all the GNSS products one processing task needs
together for a date, and says how to choose between sources when more than one
has them. The file is used as written; nothing is compiled from it ahead of
time. From `pride-pppar.yaml`:

```yaml
name: pride-pppar
description: >
  PRIDE-PPPAR kinematic PPP-AR processing with the best products available:
  final, else real-time, else rapid, else ultra-rapid.
package: PRIDE
task: PPP

preferences:
  - parameter: TTT
    sorting: [FIN, RTS, RAP, ULT]
    description: >
      Prefer final solutions, then real-time, then rapid and ultra-rapid.
  - parameter: AAA
    sorting: [WUM, COD, GFZ, ESA]
    description: Prefer Wuhan, then CODE, GFZ, ESA.

bundles:
  - name: precise-products
    members: [ORBIT, CLOCK, ERP, BIA, ATTOBX]
    coherence: [AAA, TTT, PPP]

dependencies:
  - spec: ORBIT
    required: true
    description: Precise satellite orbits (SP3)

  - spec: ATTOBX
    required: false
    description: Satellite attitude quaternions (OBX)
```

(Shortened. The file's first preference is on `CCC`, and it lists nine
products.)

| Key | Required | Meaning |
|---|---|---|
| `name` | yes | The name the dependency is added and resolved under. |
| `description` | no | What the dependency covers. |
| `package` / `task` | no | The software the products are for, and what it does with them. |
| `preferences[]` | no | A cascade of choices used to rank sources, the first one first. |
| `preferences[].parameter` | expected | The parameter to rank by, as a code or a readable name (`TTT` or `prodquality`). |
| `preferences[].sorting` | expected | That parameter's values, most preferred first. A value not listed ranks last. |
| `preferences[].description` | no | Free text. |
| `bundles[]` | no | Groups of products that must come from one *family*: files that agree on every coherence parameter. |
| `bundles[].name` | expected | Identifies the bundle in results and messages. |
| `bundles[].members` | expected | Product names. Each must be a product the dependency lists, and a product may be in at most one bundle. |
| `bundles[].coherence` | no | The parameters the members must agree on. Empty means `AAA`, `TTT`, `PPP`. |
| `dependencies[]` | expected | The list of products needed. |
| `dependencies[].spec` | expected | A product name from `products/`. |
| `dependencies[].required` | no | Defaults to `true`. `false` marks a product the task can do without. |
| `dependencies[].description` | no | Free text. |
| `dependencies[].constraints` | no | Parameter → one value or a list of values. Limits the product to those values. |

Nothing is checked when the file is loaded beyond the strict decode and the
`name`. The rest is checked when the dependency is resolved. A preference
whose parameter or values the catalog cannot name, or a bundle member the
dependency does not list, stops the whole resolution. An unknown product or a
bad constraint fails only that product, and a bad coherence field only that
bundle.

A constraint with one value and one with a list:

```yaml
  - spec: ORBIT
    constraints: {TTT: FIN}          # pride-pppar-final.yaml
```

```yaml
  - spec: ORBIT
    constraints: {TTT: [RTS, ULT]}   # pride-pppar-realtime.yaml
```

Decoding is strict here too. The Python project's dependency files carry a key
this module does not implement, `refresh_on_force`; a file that has it fails
to load instead of resolving differently from what its author wrote.

The built-in dependencies are added by `defaults.App` and resolved by name:
`a.Dependency("gipsyx-final").On(day).Resolve(ctx, resolve.Options{})`. A
dependency of your own is loaded with `specifications.LoadDependency` and
added with `AddDependency`, as in the example near the top of this page.
