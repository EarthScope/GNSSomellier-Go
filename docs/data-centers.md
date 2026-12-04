# GNSS Data Center Catalog

All data centers and servers in the specifications built into this module.
A *center* is an organization that publishes or mirrors GNSS (Global
Navigation Satellite System) products; a
*server* is one endpoint it serves files from; an *offering* is one product a
center serves from one server and directory. Each center has a YAML file under
`pkg/defaults/specs/centers/`, embedded in the binary and compiled into the
catalog that `defaults.Catalog()` returns. The keys of those files are
described in [config-reference.md](config-reference.md), and the products
themselves in [gnss-products.md](gnss-products.md).

The tables on this page were generated from the compiled catalog. The built-in
catalog holds 16 centers and 17 servers, and the center files declare 128
available offerings. One product, `ATTATX`, comes in two format variants, so
its two offerings compile to four `catalog.Offering` values and
`Catalog.Offerings("", "")` returns 130.

---

## Configured Centers

"Full Name" is the center's `name` in its config file, which
`Center.Name()` returns.

| ID | Full Name | Config File |
|----|-----------|-------------|
| [BKG](#bkg) | Federal Agency for Cartography and Geodesy (BKG) | `bkg_config.yaml` |
| [CAS](#cas) | Chinese Academy of Sciences — GNSS Research Center (GIPP) | `cas_config.yaml` |
| [CDDIS](#cddis) | NASA CDDIS | `cddis_config.yaml` |
| [COD](#cod) | Center for Orbit Determination in Europe (AIUB) | `cod_config.yaml` |
| [ESA](#esa) | ESA/ESOC | `esa_config.yaml` |
| [EUREF](#euref) | EUREF Permanent GNSS Network (EPN) | `euref_config.yaml` |
| [GFZ](#gfz) | GFZ Potsdam | `gfz_config.yaml` |
| [GRGS](#grgs) | Groupe de Recherche de Géodésie Spatiale (CNES/CLS) | `grgs_config.yaml` |
| [IGS](#igs) | International GNSS Service (via IGN France) | `igs_config.yaml` |
| [JPL](#jpl) | NASA Jet Propulsion Laboratory | `jpl_config.yaml`, `jpl_gipsyx.yaml` |
| [KASI](#kasi) | Korea Astronomy and Space Science Institute (KASI) | `kasi_config.yaml` |
| [NGII](#ngii) | National Geographic Information Institute (NGII) | `ngii_config.yaml` |
| [NRCan](#nrcan) | Natural Resources Canada (CSRS) | `nrcan_config.yaml` |
| [TUG](#tug) | Graz University of Technology (ITSG) | `tug_config.yaml` |
| [VMF](#vmf) | TU Wien (Vienna) | `vmf_config.yaml` |
| [WUM](#wum) | Wuhan University GNSS Research Center | `wuhan_config.yaml` |

Center IDs are case-sensitive as written here (`NRCan`, not `NRCAN`); a query
that names a center the catalog does not have fails with an error listing the
known IDs. A center may be spread over several files: `jpl_gipsyx.yaml` has
no `id` of its own but `extends: JPL`, so its offerings are merged into the
JPL center.

---

## Server Reference

Every server declared across all centers, as the catalog compiles it
(`catalog.Server`). "Protocol" is `Server.Protocol`, "Host" is `Server.Host`
(for an `s3` server, the bucket name), and "Auth" is `Server.Auth`, the spec's
`auth_required`. `Server.Base`, the path under the host that directories are
relative to, is empty for every built-in server, and every one declares
`max_connections: 4`. "Products Served" lists the products of the server's
available offerings, in the order the config file declares them.

| Center | Server ID | Protocol | Host | Auth | Products Served |
|--------|-----------|----------|------|------|-----------------|
| BKG | `bkg_https` | `https` | `igs.bkg.bund.de` | false | ORBIT, CLOCK, ERP, BIA, IONEX, SINEX, RNX3_BRDC |
| CAS | `cas_gipp_ftp` | `ftp` | `ftp.gipp.org.cn` | true | IONEX, BIA |
| CDDIS | `cddis_ftps` | `ftps` | `gdc.cddis.eosdis.nasa.gov` | false | ORBIT, CLOCK, ERP, BIA, SINEX, IONEX, ATTOBX, TROP, RNX3_BRDC |
| COD | `code_s3` | `s3` | `aiub` | false | ORBIT, CLOCK, ERP, BIA, ATTOBX, IONEX, SINEX, TROP |
| ESA | `esa_ftp` | `ftp` | `gssc.esa.int` | false | ORBIT, CLOCK, ERP, BIA, IONEX, SINEX |
| EUREF | `euref_https` | `https` | `epncb.oma.be` | false | SINEX |
| GFZ | `gfz_sftp` | `sftp` | `isdc-data.gfz.de` | false | ORBIT, CLOCK, ERP, TROP, SINEX |
| GRGS | `grgs_ftp` | `ftp` | `ftpsedr.cls.fr` | false | ORBIT, CLOCK, ERP, BIA, SINEX, ATTOBX |
| IGS | `ign_ftp` | `ftp` | `igs.ign.fr` | false | ORBIT, CLOCK, ERP, BIA, ATTOBX, SINEX, TROP, RNX3_BRDC, IONEX |
| IGS | `igs_http` | `https` | `files.igs.org` | false | ATTATX |
| JPL | `jpl_sideshow` | `https` | `sideshow.jpl.nasa.gov` | false | ORBIT, CLOCK, ERP, BIA, IONEX, TROP, SINEX, JPL_GNSS_META, JPL_GNSS_EO, JPL_GNSS_PCM, JPL_GNSS_POS, JPL_GNSS_TDP, JPL_GNSS_WLPB, JPL_GNSS_DONE |
| KASI | `kasi_ftp` | `ftp` | `nfs.kasi.re.kr` | false | ORBIT, CLOCK, ERP, BIA, ATTOBX, SINEX, IONEX, RNX3_BRDC |
| NGII | `ngii_ftp` | `ftp` | `nfs.kgps.go.kr` | false | none (its one offering is switched off) |
| NRCan | `nrcan_ftp` | `ftp` | `ftp.nrcan.gc.ca` | false | ORBIT, CLOCK, ERP, BIA, SINEX |
| TUG | `cddis_mirror` | `ftps` | `gdc.cddis.eosdis.nasa.gov` | false | ORBIT, CLOCK, ERP, BIA, ATTOBX |
| VMF | `vmf_https` | `https` | `vmf.geo.tuwien.ac.at` | false | VMF, OROGRAPHY_1X1, OROGRAPHY_5X5 |
| WUM | `wuhan_ftp` | `ftp` | `igs.gnsswhu.cn` | false | ORBIT, CLOCK, ERP, BIA, ATTOBX, IONEX, RNX3_BRDC, LEAP_SEC, SAT_PARAMS |

Notes on reading the table:

- **Protocols.** The catalog knows `ftp`, `ftps`, `http`, `https`, `sftp`,
  `s3` and `file`. `ftps` is FTP with explicit TLS. `http` and `https` servers
  are read through their directory index pages. `s3` is an object-store
  bucket, used here only to *read* from a center. `file` is a local directory
  standing in for a server, for test bundles and offline mirrors; no built-in
  center uses it.
- **Declared protocol.** A server's protocol is its `protocol` key, or the
  scheme of its `hostname` when the key is absent. When both are given they
  must agree, with one exception: `protocol: ftps` may be written with an
  `ftp://` hostname. Both built-in `ftps` servers are written that way and
  are reached over FTPS.
- **Credentials.** FTP, FTPS and SFTP servers are logged into anonymously
  unless the `hostname` URL carries a user and password, as GFZ's does
  (`anonymous`, with an email-style password). An HTTPS server is sent the
  user and password its `hostname` URL carries. Without them, each HTTPS
  request is sent the netrc entry (`$NETRC`, else `~/.netrc`) for the host it
  goes to, including a host it is redirected to; plain HTTP requests never
  are. An `s3` server is read anonymously unless it sets
  `auth_required: true`, in which case the S3 client's default credential
  chain is used. The `s3` reader is the only one that acts on
  `auth_required`; for the other protocols the flag is recorded in the
  catalog and nothing more. A refusal fails with `network.ErrDenied`.
- **Listing.** Every built-in server can list its directories. A server
  declared `listing: false` is asked for each file by exact name instead.
- **Switched-off offerings.** An offering with `available: false` stays in the
  config file but is left out of the catalog, so it is never searched. There
  are four: `cddis_leap_seconds` (LEAP_SEC at CDDIS), `gfz_bia` (BIA at GFZ),
  `ngii_nav` (RNX3_BRDC at NGII) and `wuhan_sinex` (SINEX at WUM).

---

## Products by Center

Which centers have an available offering for each product. A query that names
no center asks every center in the product's row, except those a `Where`
filter rules out because they serve none of the requested values.

| Product | Centers |
|---------|---------|
| `ATTATX` | IGS |
| `ATTOBX` | CDDIS, COD, GRGS, IGS, KASI, TUG, WUM |
| `BIA` | BKG, CAS, CDDIS, COD, ESA, GRGS, IGS, JPL, KASI, NRCan, TUG, WUM |
| `CLOCK` | BKG, CDDIS, COD, ESA, GFZ, GRGS, IGS, JPL, KASI, NRCan, TUG, WUM |
| `ERP` | BKG, CDDIS, COD, ESA, GFZ, GRGS, IGS, JPL, KASI, NRCan, TUG, WUM |
| `IONEX` | BKG, CAS, CDDIS, COD, ESA, IGS, JPL, KASI, WUM |
| `JPL_GNSS_META`, `JPL_GNSS_EO`, `JPL_GNSS_PCM`, `JPL_GNSS_POS`, `JPL_GNSS_TDP`, `JPL_GNSS_WLPB`, `JPL_GNSS_DONE` | JPL |
| `LEAP_SEC` | WUM |
| `ORBIT` | BKG, CDDIS, COD, ESA, GFZ, GRGS, IGS, JPL, KASI, NRCan, TUG, WUM |
| `OROGRAPHY_1X1`, `OROGRAPHY_5X5` | VMF |
| `RNX3_BRDC` | BKG, CDDIS, IGS, KASI, WUM |
| `SAT_PARAMS` | WUM |
| `SINEX` | BKG, CDDIS, COD, ESA, EUREF, GFZ, GRGS, IGS, JPL, KASI, NRCan |
| `TROP` | CDDIS, COD, GFZ, IGS, JPL |
| `VMF` | VMF |

Five products are declared in the catalog but offered by no center:
`LEO_L1B`, `OROGRAPHY`, `RINEX_MET`, `RINEX_NAV` and `RINEX_OBS`. A remote
search for one of them plans no targets and returns no results, without an
error.

---

## Using the Catalog from Go

The catalog is read-only and does no I/O; listing it contacts no server.

```go
cat, err := defaults.Catalog()
if err != nil {
	log.Fatal(err)
}

// Every center and its servers.
for _, c := range cat.Centers() {
	for _, s := range c.Servers() {
		fmt.Println(c.ID(), s.ID, s.Protocol, s.Host)
	}
}

// What one center offers for one product.
for _, o := range cat.Offerings("CDDIS", "ORBIT") {
	fmt.Println(o.ID(), o.Server().URL(), o.Directory().Raw(), o.Values("TTT"))
}
```

The second loop prints:

```text
cddis_orbit ftps://gdc.cddis.eosdis.nasa.gov gnss/products/{GPSWEEK}/ [FIN RAP]
cddis_orbit_rts ftps://gdc.cddis.eosdis.nasa.gov gnss/products/{GPSWEEK}/ [RTS]
cddis_orbit_ult ftps://gdc.cddis.eosdis.nasa.gov gnss/products/{GPSWEEK}/ [ULT]
```

A query chooses its centers by ID with `FromHostSources`. With none, every
center that offers the product is asked, and `Search` waits for every one of
them, so a slow or unreachable server costs its timeout.

```go
a, err := defaults.App(app.Options{BaseDir: "/data/gnss"})
if err != nil {
	log.Fatal(err)
}
defer a.Close()

ctx := context.Background()
day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
report, err := a.Query().
	ForProduct("ORBIT").
	On(day).
	Where("prodquality", "FINAL").
	Where("analysiscenter", "JPL").
	FromHostSources("JPL").
	Search(ctx, app.RemoteOnly)
if err != nil {
	log.Fatal(err)
}
for _, file := range report.Results {
	fmt.Println(file.Filename, "at", file.URI())
}
```

```text
JPL0OPSFIN_20250150000_01D_05M_ORB.SP3.gz at https://sideshow.jpl.nasa.gov/pub/jpligsac/2349/JPL0OPSFIN_20250150000_01D_05M_ORB.SP3.gz
```

Note the two different ideas of "center" in that query. `FromHostSources`
names the center whose *servers* are asked (the host). `analysiscenter` is a
readable name for the filename field `AAA`, the center that *produced* the
file. They differ whenever a mirror is involved: CDDIS hosts orbits produced
by COD, GFZ, JPL and others. More runnable programs are in
[examples.md](examples.md).

---

## Center Details

Directories are written as the config files declare them, relative to the
server root. `{GPSWEEK}`, `{YYYY}`, `{DDD}` and `{YY}` are filled in from the
date of the query: GPS week, four-digit year, day of year and two-digit year.
`AAA` is the analysis-center code in a product filename and `TTT` its solution
type (`FIN` final, `RAP` rapid, `ULT` ultra-rapid, `RTS` real-time).

### BKG

**Federal Agency for Cartography and Geodesy**
Website: <https://igs.bkg.bund.de/>

An HTTPS mirror of the IGS (International GNSS Service) combined product
archive. Offers IGS final, rapid and ultra-rapid orbits, final and rapid
clocks, Earth rotation parameters (ERP) and biases, weekly SINEX,
ionosphere maps (IONEX, from IGS, COD, JPL, ESA and CAS), and merged RINEX 3
broadcast navigation. Combined products use `AAA=IGS`. Besides the daily
`BRDC00IGS` navigation file it offers BKG's rolling current-day file
(`bkg_nav_wrd`), published before the daily one is available.

Directories: `root_ftp/IGS/products/{GPSWEEK}/`,
`root_ftp/IGS/products/ionex/{YYYY}/{DDD}/`, `root_ftp/IGS/BRDC/{YYYY}/{DDD}/`.

---

### CAS

**Chinese Academy of Sciences — GNSS Research Center (GIPP)**
Website: <https://www.gipp.org.cn/>

CAS is an analysis center of the IGS Multi-GNSS Experiment (MGEX), known for
Global Ionosphere Maps and multi-GNSS code biases. Its three offerings are
daily IONEX (`product/ionex/{YYYY}/{DDD}/`), a 15-minute IONEX series
(`product/ionex/15min/{YYYY}/{DDD}/`) and biases (`product/dcb/mgex/`), all
with `AAA=CAS`.

The server is the only one declared `auth_required: true`. Its config file
records the FTP server as inaccessible from outside China as of 2026-04 and
recommends the CDDIS or IGN mirrors instead. In this catalog the CDDIS
center offers `AAA=CAS` orbits, clocks, biases and ionosphere maps, and the
IGS center (IGN) offers `AAA=CAS` ionosphere maps.

---

### CDDIS

**NASA Crustal Dynamics Data Information System**
Website: <https://cddis.nasa.gov/>

NASA's archive for space geodesy data. It hosts products from the IGS
combination and from many analysis centers
(`AAA` = IGS, GBM, WUM, WMC, COD, GFZ, ESA, JPL, GRG, SHA, CAS, EMR, TUG for
final and rapid orbits). Reached over FTPS (explicit TLS) with an anonymous
login. CDDIS also serves HTTPS behind a NASA Earthdata sign-in, which the
network layer can use with a netrc entry for `urs.earthdata.nasa.gov`, but no
HTTPS server is declared for it: without that entry its copies would fail with
`network.ErrDenied` and turn "missing" results into "unreachable".

Beyond final and rapid products it offers the IGS real-time combination
archived daily (`TTT=RTS`: orbits, clocks, biases) and ultra-rapid orbits,
clocks and ERP (`TTT=ULT`). Ultra-rapid orbits are issued every six hours; a
query is for a date, so an ultra-rapid search looks for the file issued at
00:00 that day and cannot name the later issues.

Directories: `gnss/products/{GPSWEEK}/` for most products,
`gnss/products/ionex/{YYYY}/{DDD}/` for IONEX,
`gnss/products/troposphere/zpd/{YYYY}/` for TROP, and
`gnss/data/daily/{YYYY}/{DDD}/{YY}p/` for broadcast navigation. The leap-second
offering is switched off; WUM is the source for `LEAP_SEC`.

---

### COD

**Center for Orbit Determination in Europe (AIUB)**
Website: <https://www.aiub.unibe.ch/>

CODE's own products (`AAA=COD`): orbits, clocks, ERP, biases, satellite
attitude (ATTOBX), ionosphere maps, SINEX and troposphere. They are read from
an S3-compatible bucket named `aiub`, anonymously. The config file describes
the bucket as hosted at SWITCH, not on AWS; its endpoint is given in the
server's `hostname` URL. The config file also notes that the former FTP
server, `ftp.aiub.unibe.ch`, no longer resolves.

Final products are in `CODE/{YYYY}/`. Rapid orbits, clocks, ERP and biases,
and the rapid and predicted (`TTT=RAP`, `PRD`) ionosphere maps, are in
`CODE/`. Attitude, SINEX and troposphere are offered as final only.

---

### ESA

**European Space Agency / ESOC**
Website: <https://www.esa.int/>

ESA's European Space Operations Centre. The catalog offers its orbits,
clocks, ERP, biases and ionosphere maps (`AAA=ESA`), final and rapid, and its
final SINEX, served by FTP from `gssc.esa.int`.

Directories: `gnss/products/{GPSWEEK}/` and
`gnss/products/ionex/{YYYY}/{DDD}/`.

---

### EUREF

**EUREF Permanent GNSS Network (EPN)**
Website: <https://epncb.oma.be/>

EPN is a network of GNSS reference stations across Europe, coordinated by
EUREF and operated by the Royal Observatory of Belgium. It is not an orbit or
clock analysis center. The catalog has one offering for it: the weekly SINEX
station coordinate solutions (`AAA=EPN`), over HTTPS, in
`pub/product/referenceframe/A{GPSWEEK}/`.

---

### GFZ

**GFZ Potsdam**
Website: <https://www.gfz-potsdam.de/>

GFZ's own products (`AAA=GFZ`) from its ISDC archive over SFTP: final and
rapid orbits, clocks and ERP, plus final troposphere and SINEX. The login is
anonymous and is written into the server's `hostname` URL. The bias offering
is switched off; the config file says GFZ does not publish bias files on this
endpoint.

Directories: `/gnss/products/final/w{GPSWEEK}/` and
`/gnss/products/rapid/w{GPSWEEK}/`.

---

### GRGS

**Groupe de Recherche de Géodésie Spatiale (CNES/CLS)**
Website: <https://igsac-cnes.cls.fr/>

Described in its config file as a French geodesy research group and IGS
analysis center (`AAA=GRG`). Offers
orbits, clocks, ERP, biases, SINEX and attitude (ATTOBX), final and rapid, by
FTP from `ftpsedr.cls.fr` under `pub/igsac/{GPSWEEK}/`. Its config file notes
that the orbit, clock and attitude files must be used together.

---

### IGS

**International GNSS Service**
Website: <https://igs.org/>

The IGS combined products, served from two servers. `ign_ftp` (IGN France,
`igs.ign.fr`) carries combined orbits, clocks, ERP, biases, SINEX and
troposphere (`AAA=IGS`), attitude files from WUM, COD, GRG and JPL, ionosphere
maps, and broadcast navigation. `igs_http` (`files.igs.org`) carries the ANTEX
antenna calibration file (`ATTATX`): the current one in `pub/station/general/`
and older ones in `pub/station/general/pcv_archive/`.

Directories on `ign_ftp`: `pub/igs/products/{GPSWEEK}/`,
`pub/igs/products/ionex/{YYYY}/{DDD}/`,
`pub/igs/products/troposphere/zpd/{YYYY}/` and `pub/igs/data/{YYYY}/{DDD}/`.

---

### JPL

**NASA Jet Propulsion Laboratory**
Website: <https://www.jpl.nasa.gov/>

JPL's own products over HTTPS from `sideshow.jpl.nasa.gov`, in two groups.

IGS-format products (`AAA=JPL`), from `jpl_config.yaml`: orbits, clocks, ERP,
biases and ionosphere maps (final and rapid), plus final troposphere and
SINEX, in `pub/jpligsac/{GPSWEEK}/`.

JPL's native GipsyX products, from `jpl_gipsyx.yaml`: `JPL_GNSS_META`,
`JPL_GNSS_EO`, `JPL_GNSS_PCM`, `JPL_GNSS_POS`, `JPL_GNSS_TDP` and
`JPL_GNSS_WLPB`, each offered as Final (`pub/JPL_GNSS_Products/Final/{YYYY}/`)
and as Rapid (`pub/JPL_GNSS_Products/Rapid/{YYYY}/`), plus `JPL_GNSS_DONE`, a
Rapid-only offering in the Rapid directory. These are what the built-in
`gipsyx-final` and `gipsyx-rapid` dependencies are made of.

---

### KASI

**Korea Astronomy and Space Science Institute**
Website: <https://gnss.kasi.re.kr/>

Described in its config file as an IGS Global Data Center in Daejeon, South
Korea, with an anonymous FTP mirror of IGS and MGEX products from the major
analysis centers. Offers orbits (final, rapid and ultra-rapid), clocks, ERP,
biases, attitude, SINEX, ionosphere maps and broadcast navigation, over plain
FTP.

Directories: `gnss/products/{GPSWEEK}/`, `gnss/products/ionex/{YYYY}/{DDD}/`
and `gnss/data/daily/{YYYY}/{DDD}/{YY}p/`.

---

### NGII

**National Geographic Information Institute (Korea)**
Website: <https://www.ngii.go.kr/>

Described in its config file as South Korea's national mapping agency, which
archives observation data from the Korean GNSS network. The center and its
FTP server are declared, but its only offering (broadcast navigation) is
switched off, because the config file records the server as not reachable
from outside Korea. NGII therefore contributes nothing to a search. The
config file points to KASI for IGS products in the region.

---

### NRCan

**Natural Resources Canada — Canadian Spatial Reference System (CSRS)**
Website: <https://www.nrcan.gc.ca/home>

Described in its config file as one of the founding IGS analysis centers; its
analysis-center code is `EMR`. Offers orbits, clocks, ERP and biases (final
and rapid) and final SINEX by anonymous FTP from `ftp.nrcan.gc.ca`, under
`gnss/products/{GPSWEEK}/`.

---

### TUG

**Graz University of Technology (ITSG)**
Website: <https://www.tugraz.at/institute/ifg/>

Described in its config file as an MGEX analysis center (`AAA=TUG`) that
does not host its IGS-format products on a server of its own. The file
therefore declares a server named `cddis_mirror` that points at the CDDIS
host, and offers final orbits, clocks, ERP, biases and attitude from
`gnss/products/{GPSWEEK}/` there. TUG's orbits,
clocks and attitude are also reachable through the CDDIS center, whose
orbit, clock and attitude offerings include `AAA=TUG`; CDDIS's ERP and bias
offerings do not list TUG.

---

### VMF

**TU Wien — Vienna Mapping Functions**
Website: <https://vmf.geo.tuwien.ac.at/>

Vienna Mapping Functions (VMF) troposphere grids, over HTTPS. The `VMF` product
has three offerings: VMF1 on a 2.5x2 degree grid
(`trop_products/GRID/2.5x2/VMF1/VMF1_OP/{YYYY}/`) and VMF3 on 1x1 and 5x5
degree grids (`trop_products/GRID/1x1/VMF3/VMF3_OP/{YYYY}/`,
`trop_products/GRID/5x5/VMF3/VMF3_OP/{YYYY}/`). The orography grids
`OROGRAPHY_1X1` and `OROGRAPHY_5X5` are in `station_coord_files`. The
`OROGRAPHY` product (the VMF1 grid) has no offering yet, so a dependency that
requires it reports it missing.

---

### WUM

**Wuhan University GNSS Research Center**
Website: <http://www.igs.gnsswhu.cn/>

Wuhan University's own products (`AAA` = WUM, WMC): orbits, clocks, ERP,
biases and attitude, by anonymous FTP from `igs.gnsswhu.cn` (the attitude
offering in the weekly directory also lists `AAA=COD`). The same server
offers ionosphere maps mirrored from other centers (`AAA` = COD, IGS, JPL) and
broadcast navigation. It is also the only center offering the two reference
tables, `LEAP_SEC` (leap seconds) and `SAT_PARAMS` (satellite parameters),
both in `pub/whu/phasebias/table`. The SINEX offering is switched off; the
config file says WUM does not publish its own SINEX solutions.

Products are laid out two ways: IGS-style weekly directories under
`pub/gps/products/{GPSWEEK}/`, and Wuhan's phase-bias tree under
`pub/whu/phasebias/{YYYY}/` with `orbit/`, `clock/` and `bias/` subdirectories
(ERP and attitude files are in `orbit/`). Ionosphere maps are in
`pub/gps/products/ionex/{YYYY}/{DDD}/` and broadcast navigation in
`pub/gps/data/daily/{YYYY}/{DDD}/{YY}p/`.

---

## Adding or Changing a Center

The built-in catalog is fixed at build time, but a program is not limited to
it:

- Set the environment variable `GNSSOMMELIER_SPECS` to a directory of
  specifications and `defaults.App` uses that tree in place of the built-in
  one, with none of the built-in dependencies added. The tree replaces the
  built-in specifications whole; `defaults.LoadCatalog` compiles such a
  directory directly.
- Or start from `defaults.Sources()`, add spec files of your own (for
  example with `Sources.AddCenterFS`), compile with `catalog.Compile`, and
  pass the catalog to `app.New`. A center file with `extends:` adds servers and
  offerings to an existing center, the way `jpl_gipsyx.yaml` extends JPL.

See [config-reference.md](config-reference.md) for the file format.
