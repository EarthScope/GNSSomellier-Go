<!-- Adapted from EarthScope/GNSSommelier docs/config-reference.md at 93bc5d8; checked against pkg/model/specifications and pkg/defaults/specs. -->

# Spec Reference

The catalog is driven entirely by YAML specifications. Adding an analysis
center, a product or a Dependency needs a YAML file, not code.

The built-in specifications are embedded from
[`pkg/defaults/specs/`](../../pkg/defaults/specs/): a vendored copy of
upstream `gpm-specs` (EarthScope/GNSS-PPP-ETL at commit `8758b874`) plus
files local to this repository (the GipsyX products and the query names).
Setting `$GNSSOMMELIER_SPECS` to a directory with the same layout makes
`defaults.App` use it in place of the built-in specs.

```
pkg/defaults/specs/
├── meta/           parameter (field) declarations
├── products/       product types and the format variants that satisfy them
├── formats/        filename structure of each format
├── centers/        one file per analysis/data center: servers and offerings
├── cache/          Local storage layouts
├── dependencies/   one file per processing task
└── query/          readable names for parameters and their values
```

The structs that decode these files are in
[`pkg/model/specifications`](../../pkg/model/specifications/). **Decoding is
strict:** a key with no matching field is an error naming the file, so a
misspelt or unsupported key fails the load instead of being silently dropped.
Scalars that are sometimes quoted and sometimes bare (`"2"` vs `2`) are read as
strings, and several list fields also accept a single scalar.

---

## `meta/` — Parameters

**Files:** `meta_spec.yaml`, `gipsyx_meta.yaml`

The glossary of every field that appears in product filenames and directory
templates (`SSSS`, `YYYY`, `AAA`, `TTT`, `GPSWEEK`, …). Each field maps to a
*list of single-key maps*, not to one map:

```yaml
YYYY:
  - pattern: "\\d{4}"                 # 4-digit year
  - description: 4-digit year (e.g., "2024")
  - derivation: computed
```

| Key | Meaning |
|---|---|
| `pattern` | Regular expression for the field's values. It is anchored when compiled, and used both to match existing filenames and to validate values given in queries. |
| `description` | Plain-English explanation of the field. |
| `derivation` | `enum` (values are chosen) or `computed` (derived from the date). |

Any other key, or the same key given twice in one field, is an error.

### Computed fields

A computed field's value comes from the processing date. The Go catalog
computes them itself in
[`pkg/model/catalog/compute.go`](../../pkg/model/catalog/compute.go): `YYYY`,
`YY`, `MONTH`, `DAY`, `DDD`, `HH`, `MM`, `GPSWEEK` and `REFFRAME` (the IGS
ANTEX reference frame in effect on the date). A field declared
`derivation: computed` that has no compute function there is a load error. A
computed field cannot be given a readable name in `query/`, because the date
sets it.

---

## `products/` — Products

**Files:** `product_spec.yaml`, `gipsyx_product_spec.yaml`

The product *types* the catalog knows (`ORBIT`, `CLOCK`, `BIA`, `IONEX`,
`VMF`, `LEAP_SEC`, `JPL_GNSS_POS`, …). Each file has a `name` and a
`products` map:

```yaml
products:
  ORBIT:
    description: >
      Satellite orbit products providing precise ephemerides. ex: WMC0DEMFIN_20252270000_01D_05M_ORB.SP3

    formats:

      - format: PRODUCT
        version: "1"
        constraints:
          LEN: "0[12]D"
          CNT: "ORB"
          FMT: "SP3"
        variant: default
```

| Key | Meaning |
|---|---|
| `name` | Name of the product spec file. |
| `products.<ID>.description` | What the product is. |
| `products.<ID>.formats[]` | The format variants that can satisfy the product. |
| `formats[].format` / `version` / `variant` | Which variant in `formats/` this binding uses. |
| `formats[].constraints` | Field → value. Pins or narrows a field of the variant; a value containing regex metacharacters is a pattern (`T: \b[dot]\b`), otherwise a literal. |
| `formats[].file_templates` | Literal filenames, for formats with no filename template of their own (e.g. `TABLE`: `leap.sec`, `sat_parameters`). |

---

## `formats/` — Formats

**Files:** `format_spec.yaml`, `gipsyx_format_spec.yaml`

The filename structure of each format (`RINEX`, `PRODUCT`, `TABLE`,
`VIENNA_MAPPING_FUNCTIONS`, `ANTENNAE`, `JPL_GNSS_PRODUCTS`). The top-level key
is the format; under it are `versions`, and under each version `variants`:

```yaml
RINEX:
  name: RINEX
  versions:
    "2":
      name: "2"
      variants:
        observation:
          name: RINEX
          version: "2"
          variant: observation
          parameters:
            - name: SSSS
              description: 4 char station code
            - name: DDD
              description: day of year (001-366)
            - name: YY
              description: 2 digit year
            - name: T
              description: file type code
          filename: "{SSSS}{DDD}0.{YY}{T}"
```

| Key | Meaning |
|---|---|
| `<FORMAT>.name` | Format name. |
| `<FORMAT>.versions.<v>.name` | Version name. |
| `...variants.<variant>.name` / `version` / `variant` | The variant's identity. |
| `...variants.<variant>.parameters[]` | The fields its filenames use. Each `name` refers to a field declared in `meta/`; an optional `pattern` or `description` overrides the declaration for this variant only. |
| `...variants.<variant>.filename` | Filename template; `{FIELD}` placeholders are filled from the parameters. |

A top-level entry with no `versions` block is ignored rather than treated as a
format.

---

## `centers/` — Analysis and Data Centers

**Files:** one YAML per center (e.g. `igs_config.yaml`, `cod_config.yaml`),
plus `jpl_gipsyx.yaml`, which extends the JPL center. See
[data-centers.md](data-centers.md) for what each center serves.

### Center keys

| Key | Meaning |
|---|---|
| `id` | Short identifier (`COD`, `CDDIS`). |
| `extends` | Instead of `id`: the ID of a center this file adds servers and offerings to. Exactly one of `id` and `extends` must be set. |
| `name` | Long name. |
| `description` | Background. |
| `website` | Documentation link. |
| `servers[]` | Endpoints; see below. |
| `products[]` | Offerings; see below. |

A center and the files that extend it share one namespace for server IDs and
one for offering IDs; a duplicate is an error.

### Server keys

```yaml
servers:
  - id: gfz_sftp
    name: GFZ ISDC SFTP
    hostname: "sftp://anonymous:anonymous%40isdc-data.gfz.de@isdc-data.gfz.de"
    protocol: sftp
    auth_required: false
    max_connections: 4
```

| Key | Meaning |
|---|---|
| `id` | Server ID, referenced by offerings' `server_id`. |
| `name` | Human-readable name. |
| `hostname` | A URL (`scheme://[user:password@]host[/base][?options]`) or a bare host. For `s3` the host is the bucket and the query holds client options; for `file` it is a directory path. |
| `protocol` | `ftp`, `ftps`, `http`, `https`, `sftp`, `s3` or `file`. May be omitted when the hostname has a scheme. When both are given the protocol wins, but they must agree, except that `ftps` may use an `ftp://` hostname (explicit TLS). |
| `auth_required` | The server refuses anonymous access. An `s3` server is read anonymously unless this is `true`. |
| `max_connections` | Most connections held open to the server at once. Absent or `0` means the default, 4; negative is an error. |
| `listing` | `false` for a server that cannot list its directories. A search asks it for the file by exact name: the template's name, then with `.gz`, `.Z`, `.bz2` and `.zip`. A filename the query leaves open fails there with `search.ErrUnlistable`. Absent means `true`; no built-in server sets it. |
| `description` | Free text. |

**Credentials** for FTP, FTPS and SFTP come only from the hostname URL, as
GFZ's anonymous SFTP login above shows. HTTPS requests also use the hostname
URL's credentials when it has them; otherwise each is sent the netrc entry
(`$NETRC`, else `~/.netrc`) for the host it goes to, including a host it is
redirected to. Plain HTTP requests never are.

An S3-compatible bucket outside AWS is declared with its endpoint in the
hostname's query, as COD's is:

```yaml
    hostname: "s3://aiub?endpoint=https://zhw-b.s3.cloud.switch.ch&region=us-east-1&use_path_style=true&response_checksum_validation=when_required"
    protocol: s3
```

There is no `listing_url` key: directories are listed through the server
itself.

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

(Shortened from [`cddis_config.yaml`](../../pkg/defaults/specs/centers/cddis_config.yaml).)

| Key | Meaning |
|---|---|
| `id` | Offering ID. |
| `product_name` | The product (from `products/`) offered. |
| `server_id` | The server it is fetched from. |
| `available` | Defaults to `true`. An offering with `false` is skipped entirely. |
| `product_version` | One version or a list. Restricts which format versions of the product this center serves; absent means all. |
| `parameters[]` | Pins: `name` plus a `value` the center serves, or a `pattern` overriding the field's pattern for this offering. Repeating a `name` lists several values. |
| `directory.pattern` | Directory template, relative to the server's base. Required. |
| `checksum` | Checksum setting recorded on the offering. No vendored center sets it. |
| `description` | Free text. |

---

## `cache/` — Local storage layouts

**Files:** `cache_config.yaml`, `gipsyx_cache.yaml`

Where resolved products are kept in Local storage. Local storage itself is a
directory argument (`app.Options.BaseDir`); these files only lay out what goes
where under it.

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

| Key | Meaning |
|---|---|
| `name` | Layout name; must be unique across layouts. (`cache_config.yaml` is named `local_config`.) |
| `description` | Free text. |
| `collections.<name>.directory` | Directory template relative to Local storage. Every `{FIELD}` must be declared in `meta/`. |
| `collections.<name>.temporal` | `daily`, `hourly` or `static`. Descriptive. |
| `collections.<name>.description` | Free text. |
| `collections.<name>.items` | Product names stored here. A product may be listed in at most one collection across all layouts. |
| `collections.<name>.keep_compressed` | Store `.gz` files as published instead of expanding them. Default `false`. |

The collections in `cache_config.yaml`:

| Collection | Directory | Items |
|---|---|---|
| `products` | `{YYYY}/{DDD}/products` | ORBIT, CLOCK, ERP, BIA, ATTOBX |
| `rinex` | `{YYYY}/{DDD}/rinex` | RNX3_BRDC, RINEX_NAV, RINEX_MET, RINEX_OBS |
| `common` | `{YYYY}/{DDD}/common` | IONEX, VMF |
| `table` | `table` | ATTATX, LEAP_SEC, SAT_PARAMS, OROGRAPHY |
| `lockfiles` | `dependency_lockfiles` | none (vendored from upstream; nothing is stored here) |
| `leo` | `{YYYY}/{DDD}/leo` | LEO_L1B |

OROGRAPHY_1X1 and OROGRAPHY_5X5 are offered by VMF but have no collection, so
they cannot be stored locally (see the TODO in `cache_config.yaml`).

**Provenance** is written per file, as a `<file>_prov.json` sidecar next to
the product. There are no dependency lockfiles, and Local storage is a local
directory, not an S3 `base_dir`.

---

## `dependencies/` — Dependencies

**Files:** one YAML per processing task: `pride-pppar.yaml`,
`pride-pppar-final.yaml`, `pride-pppar-realtime.yaml`, `gipsyx-final.yaml`,
`gipsyx-rapid.yaml`.

A Dependency names the products one processing task needs together for a date,
and how to choose between sources. It is used as written, never compiled. From
[`pride-pppar.yaml`](../../pkg/defaults/specs/dependencies/pride-pppar.yaml):

```yaml
name: pride-pppar
package: PRIDE
task: PPP

preferences:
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
    description: Precise satellite orbits (SP3)
  - spec: ATTOBX
    required: false
    description: Satellite attitude quaternions (OBX)
```

(Shortened; the file's first preference is on `CCC`.)

| Key | Meaning |
|---|---|
| `name` | Dependency name. Required. |
| `description` | What it covers. |
| `package` / `task` | The processing package and task it serves. |
| `preferences[]` | Preferences, in order: `parameter` (a field), `sorting` (its values, best first) and `description`. |
| `bundles[]` | Bundles: `name`, `members` (product names) and `coherence` (fields the members must agree on; empty means `AAA, TTT, PPP`). |
| `dependencies[]` | Requirements: `spec` (product name), `required` (default `true`), `description`, and `constraints`. |

A constraint limits a field to one value or to any of a list, for example
`constraints: {TTT: FIN}` in `pride-pppar-final.yaml` and
`constraints: {TTT: [RTS, ULT]}` in `pride-pppar-realtime.yaml`.

How the resolver reads these (see [CONTEXT.md](CONTEXT.md)):

- A Preference ranks candidates and never excludes them. Values not listed rank
  after every listed value, and values compare without regard to case.
- Only the first preference cascades: it is tried one value at a time to narrow
  which servers are contacted.
- A Bundle resolves to exactly one Family, the best-ranked one in which every
  required member can be had, or not at all.

Because decoding is strict, keys that upstream dependency files carry but this
resolver does not implement (such as `refresh_on_force`) are load errors.

---

## `query/` — Query names

**File:** `query_spec.yaml` (local to this repository; upstream's
`query_config.yaml` is not used)

Readable names for parameters and, optionally, for some of their values. A
readable name is accepted wherever a parameter is named: query filters,
preferences, bundle coherence fields and requirement constraints.

```yaml
names:

  prodquality:
    field: TTT
    description: Solution quality, by latency tier
    values:
      FINAL: FIN      # highest quality, about two weeks behind
      RAPID: RAP      # next day
      ULTRA: ULT      # ultra-rapid, hours behind
```

| Key | Meaning |
|---|---|
| `names.<name>` | The readable name. |
| `names.<name>.field` | The parameter it stands for. Required; must be declared in `meta/` and not computed. |
| `names.<name>.description` | Free text. |
| `names.<name>.values` | Readable value → code. Each code must match the field's pattern. Codes that are not listed are accepted too. |

Names and readable values match in any case. A name may not equal another
parameter's name or another readable name. The names shipped are
`prodquality` (TTT), `agency` (CCC), `analysiscenter` (AAA) and `station`
(SSSS). The host center (CDDIS, BKG, …) is not a parameter. It is a center's
`id`.
