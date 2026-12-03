# GNSS PPP Product Reference

This document covers naming conventions, file formats, and product types used
in Global Navigation Satellite System (GNSS) Precise Point Positioning (PPP)
and PPP with Ambiguity Resolution (PPP-AR), and shows how each one is declared
in the built-in specifications of this module.

A *product* here is a kind of file an analysis center publishes (an orbit
file, a clock file, and so on). Each product has a name such as `ORBIT`, and
that name is what a query, a dependency, and the local cache all use. The
built-in declarations are YAML files embedded in the module under
`pkg/defaults/specs`:

| Folder | What it declares |
|---|---|
| `meta/` | The fields a filename is made of (`AAA`, `TTT`, `YYYY`, ...) and the pattern each must match |
| `formats/` | Filename templates built from those fields |
| `products/` | Product names, each bound to a format with some fields fixed |
| `centers/` | Which data center serves which product, and from which directory |
| `cache/` | Where each product is stored in the local cache |
| `query/` | Readable names for some fields (`prodquality` for `TTT`, ...) |
| `dependencies/` | Named lists of products needed together (`gipsyx-final`, `pride-pppar`, ...) |

See [Configuration Reference](config-reference.md) for the YAML itself and
[Data Centers](data-centers.md) for the centers.

---

## IGS Long Filename Convention

Most modern products follow the **IGS long filename convention** of the
International GNSS Service (IGS). The built-in
`PRODUCT` format (`pkg/defaults/specs/formats/format_spec.yaml`) declares it
as this template, where each `{NAME}` is a field from `meta/meta_spec.yaml`:

```text
{AAA}{V}{PPP}{TTT}_{YYYY}{DDD}{HH}{MM}_{LEN}_{SMP}_{CNT}.{FMT}.*
```

| Field | Description | Pattern | Example |
|---|---|---|---|
| `AAA` | Analysis center code | `[a-zA-Z0-9]{3}` | `IGS`, `COD`, `WUM` |
| `V` | Version / solution identifier | `[0-9]` | `0` |
| `PPP` | Campaign / project code | `[A-Z0-9]{3}` | `OPS`, `MGX`, `DEM` |
| `TTT` | Solution type | `[A-Z]{3}` | `FIN`, `RAP`, `ULT`, `RTS` |
| `YYYY` `DDD` `HH` `MM` | Start epoch: year, day of year, hour, minute | digits | `2025` `015` `00` `00` |
| `LEN` | Product length | `\d{2}[DHMS]` | `01D` (1 day), `07D` |
| `SMP` | Sampling interval | `\d{2}[DHMS]` | `05M`, `30S` |
| `CNT` | Content type | `[A-Z]{3}` | `ORB`, `CLK`, `OSB` |
| `FMT` | Format code | `[A-Z0-9]{3}` | `SP3`, `CLK`, `BIA` |

The trailing `.*` lets the template match a compression suffix such as `.gz`.

Example:

```text
WUM0MGXRAP_20250150000_01D_05M_ORB.SP3.gz
```

A second variant of the same format, `station`, adds a station identifier
block (`{SSSMRCCC_}`) before `{CNT}`. No built-in product uses it.

The date fields (`YYYY`, `YY`, `MONTH`, `DAY`, `DDD`, `HH`, `MM`, `GPSWEEK`,
`REFFRAME`) are computed from the date being asked for. All other fields are
chosen from the values a center declares, or matched against the pattern
above.

Four fields have readable names for use in queries and dependencies, declared
in `pkg/defaults/specs/query/query_spec.yaml`:

| Readable name | Field | Readable values |
|---|---|---|
| `prodquality` | `TTT` | `FINAL` = `FIN`, `RAPID` = `RAP`, `ULTRA` = `ULT` |
| `analysiscenter` | `AAA` | — |
| `agency` | `CCC` | — |
| `station` | `SSSS` | — |

> The legacy short names (`igsWWWWD.sp3`, `igsWWWWD.clk`, `igsgDDD0.YYi`, ...)
> are not declared for the precise products. The built-in specifications
> match long filenames only.

---

## Product Types

Each section names the product as the catalog knows it and lists the fields
its declaration fixes. A field that is not fixed is left to the center's
declaration or to the query.

### Precise Orbit (SP3)

High-accuracy satellite positions replacing broadcast ephemerides.

| Product | Fixed fields | Example |
|---|---|---|
| `ORBIT` | `CNT=ORB`, `FMT=SP3`, `LEN` matches `0[12]D` | `WMC0DEMFIN_20252270000_01D_05M_ORB.SP3` |

`LEN` is one day for final and rapid orbits and two days for ultra-rapid ones
(a day observed and a day predicted).

### Precise Clock (CLK)

Satellite clock error corrections.

| Product | Fixed fields | Example |
|---|---|---|
| `CLOCK` | `CNT=CLK`, `FMT=CLK`, `LEN` matches `0[12]D` | `SHA0MGXRAP_20182700000_01D_05M_CLK.CLK.gz` |

### Earth Rotation Parameters (ERP)

Encodes polar motion (x_p, y_p), UT1-UTC, and length-of-day (LOD) for the
transformation between the International Terrestrial Reference Frame (ITRF)
and the International Celestial Reference Frame (ICRF). Required for orbit
integration and precise coordinate transformation in PPP.

| Product | Fixed fields | Example |
|---|---|---|
| `ERP` | `CNT=ERP`, `FMT=ERP` | `WUM0MGXRAP_20250150000_01D_01D_ERP.ERP.gz` |

### Bias Products (BIA)

Three distinct bias types are used in modern GNSS processing:

| Type | Abbreviation | Purpose | Required for |
|---|---|---|---|
| Observable-Specific Bias | OSB | Signal-specific hardware delay (multi-GNSS, multi-frequency) | Float PPP, PPP-AR |
| Fractional Cycle Bias | FCB / phase bias | Fractional part of ambiguity — enables integer fixing | PPP-AR only |
| Differential Code Bias | DCB | Legacy inter-frequency code delay | Ionosphere modeling (legacy) |

OSB supersedes DCB for modern multi-GNSS processing. FCB (or its equivalent under
the integer recovery clock / decoupled clock models) is required to fix carrier-phase
ambiguities to integers in PPP-AR. Without it, PPP produces a float solution.

The catalog has one bias product for all of them:

| Product | Fixed fields | Example |
|---|---|---|
| `BIA` | `FMT=BIA`, `LEN=01D` | `WMC0DEMFIN_20252240000_01D_01D_OSB.BIA` |

`CNT` is not fixed, so `BIA` matches any content code a center publishes
under the `.BIA` format (`OSB` in the example above; the offerings for analysis center `ESA`
declare `CNT=BIA`). Constrain `CNT` in a query or dependency to select one
kind.

### Ionosphere Products (IONEX)

Global ionosphere maps (GIM) providing total electron content (TEC) models.

| Product | Fixed fields | Example |
|---|---|---|
| `IONEX` | `CNT=GIM`, `FMT=INX`, `LEN=01D` | `COD0OPSFIN_20250150000_01D_01H_GIM.INX.gz` |

### Troposphere Products

Atmospheric delay estimates improving vertical accuracy. Two kinds are
declared.

Troposphere SINEX files hold zenith total delay and horizontal gradient
estimates per station:

| Product | Fixed fields | Example |
|---|---|---|
| `TROP` | `CNT=TRO`, `FMT=TRO` | `IGS0OPSFIN_20250010000_01D_05M_TRO.TRO.gz` |

Vienna Mapping Functions (VMF) are gridded mapping-function coefficients
published four times a day. They and two of the orography grids use their own
format, `VIENNA_MAPPING_FUNCTIONS`:

| Product | Template | Example |
|---|---|---|
| `VMF` | `{PRODUCT}_{YYYY}{MONTH}{DAY}.{VMFHH}` | `VMF3_20250115.H06` |
| `OROGRAPHY_1X1` | `orography_ell_{RESOLUTION}` with `RESOLUTION=1x1` | `orography_ell_1x1` |
| `OROGRAPHY_5X5` | `orography_ell_{RESOLUTION}` with `RESOLUTION=5x5` | `orography_ell_5x5` |

`PRODUCT` is `VMF1` or `VMF3` in the VMF center's offerings, and `VMFHH` is
one of `H00`, `H06`, `H12`, `H18`. The orography files are the ellipsoidal
terrain height grids needed to interpolate VMF values.

A third grid, `OROGRAPHY`, is declared in the `TABLE` format with the fixed
filename `orography_ell`. No built-in center offers it.

### Antenna Calibration (ANTEX)

Phase center offset (PCO) and phase center variation (PCV) models for both
receiver and satellite antennas. Must be consistent with the reference frame
(ITRF realization) used for the orbit and clock products.

| File        | Frame       | Status |
|-------------|-------------|--------|
| `igs14.atx` | IGS14/ITRF2014 | Superseded — deprecated since IGS Repro3 (late 2022) |
| `igs20.atx` | IGS20/ITRF2020 | Current — required when using IGS Repro3 or later products |

> Using `igs14.atx` with Repro3 or post-Repro3 orbit/clock products
> introduces a frame inconsistency of order 1–2 cm. Always match the
> ANTEX to the reference frame of the orbit solution.

The product is `ATTATX`, in the `ANTENNAE` format, with two variants:

| Variant | Template | Example |
|---|---|---|
| `default` | `{REFFRAME}.atx` | `igs20.atx` |
| `archive` | `{REFFRAME}_{GPSWEEK}.atx` | `igs20_2349.atx` |

`REFFRAME` must match `igs[0-9A-Z]{2}`. Only the `IGS` center offers
`ATTATX`, and both of its offerings declare `igs20`.

### Reference Frame / SINEX

Weekly station coordinate solutions and Earth orientation estimates.

| Product | Fixed fields | Example |
|---|---|---|
| `SINEX` | `CNT=SOL`, `FMT=SNX` | `IGS0OPSFIN_20250010000_07D_07D_SOL.SNX.gz` |

### Satellite Attitude (OBX)

Satellite attitude quaternions in ORBEX format, used when processing low Earth orbit (LEO) data
or when applying precise antenna orientation corrections beyond the nominal
yaw-steering model.

| Product | Fixed fields | Example |
|---|---|---|
| `ATTOBX` | `CNT=ATT`, `FMT=OBX`, `LEN=01D`, `SMP=30S` | `WMC0DEMFIN_20252240000_01D_30S_ATT.OBX` |

### Reference Tables

Two static tables used by PRIDE-PPPAR. Each is a fixed filename in the `TABLE`
format, with no date in the name. Only the `WUM` center offers them (the
`CDDIS` center declares `LEAP_SEC` but marks it unavailable).

| Product | Filename | Content |
|---|---|---|
| `LEAP_SEC` | `leap.sec` | Scheduled and historical leap seconds |
| `SAT_PARAMS` | `sat_parameters` | Satellite metadata (antenna types, signal frequencies) |

### LEO Level-1B Data

Instrument data from the GRACE and GRACE-FO satellites.

| Product | Template | Fields |
|---|---|---|
| `LEO_L1B` | `{INSTRUMENT}_{YYYY}-{MONTH}-{DAY}_{SPACECRAFT}_{RELNUM}` | `INSTRUMENT` such as `GNV1B` or `ACC1B`; `SPACECRAFT` is `C` or `D` |

The product is declared, but no built-in center offers it.

> Note: Real-time State Space Representation (SSR) correction streams
> (NTRIP/RTCM) are not supported by this module.

---

## JPL GipsyX Products

JPL publishes products in the native format of its GipsyX software, outside
the IGS naming convention: one set of files per day and per solution, named by
calendar date. This module declares them in
`pkg/defaults/specs/products/gipsyx_product_spec.yaml`. They share one format,
`JPL_GNSS_PRODUCTS`:

```text
{YYYY}-{MONTH}-{DAY}.{GNSSEXT}.gz
```

Each file type is a product of its own, differing only in the value fixed for
`GNSSEXT`:

| Product | `GNSSEXT` | Content | Example |
|---|---|---|---|
| `JPL_GNSS_META` | `meta` | Run metadata for the day's solution | `2025-01-15.meta.gz` |
| `JPL_GNSS_EO` | `eo` | Earth orientation parameters | `2025-01-15.eo.gz` |
| `JPL_GNSS_PCM` | `pcm` | Satellite antenna phase-center offsets | `2025-01-15.pcm.gz` |
| `JPL_GNSS_POS` | `pos` | Satellite positions (orbits) | `2025-01-15.pos.gz` |
| `JPL_GNSS_TDP` | `tdp` | Time-dependent parameters (satellite clocks) | `2025-01-15.tdp.gz` |
| `JPL_GNSS_WLPB` | `wlpb` | Wide-lane phase biases | `2025-01-15.wlpb.gz` |
| `JPL_GNSS_DONE` | — | Marker published once a day's Rapid products are complete | `2025-01-15.done` |

`JPL_GNSS_DONE` uses the format's `done` variant,
`{YYYY}-{MONTH}-{DAY}.done`.

The filename carries no solution type. The JPL center declares each file type
twice, once with `TTT=FIN` from `pub/JPL_GNSS_Products/Final/{YYYY}/` and once
with `TTT=RAP` from `pub/JPL_GNSS_Products/Rapid/{YYYY}/`, so the solution is
chosen the same way as for any other product. The completion marker is
declared for Rapid only.

Two built-in dependencies name these products for one day: `gipsyx-final`
lists the six data products with `TTT=FIN`, and `gipsyx-rapid` lists the same
six with `TTT=RAP` plus `JPL_GNSS_DONE`.

---

## Observation Data (RINEX)

RINEX (Receiver Independent Exchange Format) is declared as one format with
versions `2`, `3` and `4`, each with `observation`, `navigation` and
`meteorological` variants.

### RINEX 2

```text
{SSSS}{DDD}0.{YY}{T}
```

`SSSS` is the 4-character station code and `T` is the file type code. For
example, `ssssDDD0.YYo` is an observation file and `ssssDDD0.YYd` is its
Hatanaka-compressed form.

| Product | Allowed `T` |
|---|---|
| `RINEX_OBS` | `d`, `o`, `t` |
| `RINEX_NAV` | `n`, `g`, `h` |
| `RINEX_MET` | `m` |

### RINEX 3+

Versions 3 and 4 share the long station filename:

```text
{SSSS}{MONUMENT}{R}{CCC}_{S}_{YYYY}{DDD}{HH}{MM}_{DDU}_{FRU}_{D}O.rnx    (observation)
{SSSS}{MONUMENT}{R}{CCC}_{S}_{YYYY}{DDD}{HH}{MM}_{DDU}_{D}N.rnx          (navigation)
{SSSS}{MONUMENT}{R}{CCC}_{S}_{YYYY}{DDD}{HH}{MM}_{DDU}_{D}M.rnx          (meteorological)
```

| Field | Description |
|---|---|
| `SSSS` | 4-character station code |
| `MONUMENT` | 1-character monument or marker number |
| `R` | Receiver number |
| `CCC` | 3-character data center or agency code |
| `S` | Data source (`R` = receiver, `S` = stream) |
| `DDU` | File period (`01D`, `01H`, `15M`) |
| `FRU` | Sampling rate (`30S`, `01S`) |
| `D` | Satellite system identifier; the RINEX products allow `G`, `R`, `E`, `C`, `J`, `S`, `M` |

### Broadcast Navigation

`RNX3_BRDC` is the merged broadcast ephemeris file: the RINEX 3 navigation
variant with `SSSS=BRDC`, `DDU=01D` and `S=R`.

```text
BRDC00IGN_R_20252530000_01D_EN.rnx.gz
```

### Availability

`RINEX_OBS`, `RINEX_NAV` and `RINEX_MET` are declared as products and have a
place in the local cache, but no built-in center offers them. Only
`RNX3_BRDC` can be found and downloaded with the built-in specifications.
The module has no RINEX processing package.

---

## Complete Product Summary

The first column is the product name in the built-in catalog. Sampling and
latency describe what analysis centers generally publish, not a guarantee of
this module.

| Product | Category | Purpose in PPP | Format | Sampling | Latency |
|---|---|---|---|---|---|
| `RINEX_OBS` | Observations | Raw code and carrier-phase measurements | RINEX OBS | 1–30 s | — |
| `RNX3_BRDC` | Broadcast Navigation | Broadcast ephemerides and clock parameters | RINEX NAV | — | Daily |
| `ORBIT` | Precise Orbits | Satellite positions in ITRF (replaces broadcast ephemeris) | SP3 | 5–15 min | ULT ≤3 h / RAP ≤17 h / FIN ≥13 d |
| `CLOCK` | Precise Clocks | Satellite and receiver clock corrections at RMS < 100 ps (FIN) | RINEX CLK | 30 s (FIN/RAP) / 5 min (ULT) | ULT ≤3 h / RAP ≤17 h / FIN ≥13 d |
| `BIA` | Observable-Specific Bias (OSB) | Signal-level hardware delays; supersedes DCB for multi-GNSS/multi-freq | SINEX BIAS | Daily | RAP / FIN |
| `BIA` | Fractional Cycle Bias (FCB / phase bias) | Fractional ambiguity terms enabling PPP-AR integer fixing | SINEX BIAS | Daily / 30 s | RAP / FIN |
| `ERP` | Earth Rotation Parameters | Polar motion (x_p, y_p), UT1-UTC, LOD for ITRF↔ICRF | ERP | Daily | RAP / FIN |
| `IONEX` | Ionosphere (GIM) | Global TEC grid for single-frequency or ionosphere-constrained PPP | IONEX | 1–2 h | RAP / FIN |
| `VMF` | Troposphere (VMF1/VMF3) | Vienna Mapping Function grids (superior to Saastamoinen for high accuracy) | GRID | 6 h | FIN |
| `TROP` | Troposphere SINEX | Zenith total delay and gradients per station | SINEX TRO | 5 min | FIN |
| `ATTATX` | Antenna Calibration | PCO/PCV for receiver and satellite antennas; must match orbit frame (igs20) | ANTEX | Static | FIN |
| `ATTOBX` | Satellite Attitude | Attitude quaternions for LEO processing or precise antenna orientation | ORBEX | 30 s | RAP / FIN |
| `SINEX` | Reference Frame | Weekly station coordinates and Earth orientation estimates | SINEX | Weekly | FIN |
| `LEAP_SEC`, `SAT_PARAMS` | Reference Tables | Leap seconds and satellite metadata | Text table | Static | — |
| `JPL_GNSS_*` | JPL GipsyX | Orbits, clocks, Earth orientation, antenna offsets and wide-lane biases in GipsyX native format | GipsyX | Daily | RAP / FIN |

---

## Typical PPP Processing Directory

Downloaded products are stored in a local cache directory. The module does
not create a per-run working directory with observations and outputs; it
fills the cache and hands back file paths. Where each product goes is set by
the built-in cache layouts (`pkg/defaults/specs/cache`). For a cache at
`/data/gnss` and the day 2025-01-15 (day of year 015) the layouts give:

```text
/data/gnss/
├── 2025/
│   └── 015/
│       ├── products/                        ORBIT, CLOCK, ERP, BIA, ATTOBX
│       │   ├── WUM0MGXRAP_20250150000_01D_05M_ORB.SP3
│       │   ├── WUM0MGXRAP_20250150000_01D_05M_ORB.SP3_prov.json
│       │   ├── WUM0MGXRAP_20250150000_01D_30S_CLK.CLK
│       │   └── ...
│       ├── rinex/                           RNX3_BRDC, RINEX_OBS, RINEX_NAV, RINEX_MET
│       │   └── BRDC00IGS_R_20250150000_01D_MN.rnx
│       ├── common/                          IONEX, VMF
│       │   ├── COD0OPSFIN_20250150000_01D_01H_GIM.INX
│       │   └── VMF3_20250115.H06
│       └── leo/                             LEO_L1B
├── table/                                   ATTATX, LEAP_SEC, SAT_PARAMS, OROGRAPHY
│   ├── igs20.atx
│   ├── leap.sec
│   ├── sat_parameters
│   └── orography_ell
└── GIPSYX_GNSS_Products/
    └── FIN/                                 one directory per solution type (TTT)
        └── 2025/                            JPL_GNSS_* products (JPL_GNSS_DONE only under RAP/)
            ├── 2025-01-15.pos.gz
            ├── 2025-01-15.tdp.gz
            └── ...
```

The filenames are examples; the directories are what the layouts produce.

| Collection | Directory | Products |
|---|---|---|
| `products` | `{YYYY}/{DDD}/products` | `ORBIT`, `CLOCK`, `ERP`, `BIA`, `ATTOBX` |
| `rinex` | `{YYYY}/{DDD}/rinex` | `RNX3_BRDC`, `RINEX_NAV`, `RINEX_MET`, `RINEX_OBS` |
| `common` | `{YYYY}/{DDD}/common` | `IONEX`, `VMF` |
| `table` | `table` | `ATTATX`, `LEAP_SEC`, `SAT_PARAMS`, `OROGRAPHY` |
| `leo` | `{YYYY}/{DDD}/leo` | `LEO_L1B` |
| `jpl_gnss` | `GIPSYX_GNSS_Products/{TTT}/{YYYY}` | `JPL_GNSS_META`, `JPL_GNSS_EO`, `JPL_GNSS_PCM`, `JPL_GNSS_POS`, `JPL_GNSS_TDP`, `JPL_GNSS_WLPB`, `JPL_GNSS_DONE` |

Things to know about the cache:

- **Files are stored expanded.** A file served as `.gz` is decompressed and
  kept without the `.gz` suffix. The `jpl_gnss` collection is the exception:
  it sets `keep_compressed: true`, so GipsyX files stay as published.
- **Each file has a sidecar.** A sidecar is a small JSON record written
  beside a downloaded file, named `<file>_prov.json`, that records the
  URL the file came from, its SHA-256 hash and its size. A cached file whose
  hash no longer matches its sidecar is discarded and downloaded again.
- **Some products have no place in the cache.** `SINEX`, `TROP`,
  `OROGRAPHY_1X1` and `OROGRAPHY_5X5` are not listed in any built-in
  collection. They can be searched for on the centers, but a download fails
  with `no layout stores <product> locally`. Add a cache spec that lists
  them to store them.
- **The cache is a local directory.** There are no dependency lockfiles and
  no cloud-hosted cache. The built-in layout declares a `lockfiles`
  collection (`dependency_lockfiles`), but it lists no products and nothing
  is written there.

---

## References

- [IGS File Naming Convention](https://igs.org/formats-and-standards/)
- [RINEX 3 Specification](https://files.igs.org/pub/data/format/)
- [IONEX Format Specification](https://igs.org/formats-and-standards/)
- [SINEX Format Specification](https://www.iers.org/IERS/EN/Organization/AnalysisCoordinator/SinexFormat/sinex.html)
