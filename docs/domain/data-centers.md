<!-- Adapted from EarthScope/GNSSommelier docs/data-centers.md at 93bc5d8; checked against pkg/model/specifications and pkg/defaults/specs. -->

# GNSS Data Center Catalog

Every center and server in the built-in specifications. Each center is one
YAML file under
[`pkg/defaults/specs/centers/`](../../pkg/defaults/specs/centers/); the keys
are described in [spec-reference.md](spec-reference.md#centers--analysis-and-data-centers).
Server facts below are taken from those files.

---

## Configured Centers

| ID | Full Name | Config File | Role |
|----|-----------|-------------|------|
| [BKG](#bkg) | Federal Agency for Cartography and Geodesy | [`bkg_config.yaml`](../../pkg/defaults/specs/centers/bkg_config.yaml) | IGS Global Data Center |
| [CAS](#cas) | Chinese Academy of Sciences (GIPP) | [`cas_config.yaml`](../../pkg/defaults/specs/centers/cas_config.yaml) | IGS Analysis Center |
| [CDDIS](#cddis) | NASA Crustal Dynamics Data Information System | [`cddis_config.yaml`](../../pkg/defaults/specs/centers/cddis_config.yaml) | IGS Global Data Center |
| [COD](#cod) | Center for Orbit Determination in Europe (AIUB) | [`cod_config.yaml`](../../pkg/defaults/specs/centers/cod_config.yaml) | IGS Analysis Center |
| [ESA](#esa) | European Space Agency / ESOC | [`esa_config.yaml`](../../pkg/defaults/specs/centers/esa_config.yaml) | IGS Analysis Center |
| [EUREF](#euref) | EUREF Permanent GNSS Network (EPN) | [`euref_config.yaml`](../../pkg/defaults/specs/centers/euref_config.yaml) | European Regional DC |
| [GFZ](#gfz) | GFZ German Research Centre for Geosciences | [`gfz_config.yaml`](../../pkg/defaults/specs/centers/gfz_config.yaml) | IGS Analysis Center |
| [GRGS](#grgs) | Groupe de Recherche de Géodésie Spatiale (CNES/CLS) | [`grgs_config.yaml`](../../pkg/defaults/specs/centers/grgs_config.yaml) | IGS Analysis Center |
| [IGS](#igs) | International GNSS Service | [`igs_config.yaml`](../../pkg/defaults/specs/centers/igs_config.yaml) | IGS Combined Products |
| [JPL](#jpl) | NASA Jet Propulsion Laboratory | [`jpl_config.yaml`](../../pkg/defaults/specs/centers/jpl_config.yaml), [`jpl_gipsyx.yaml`](../../pkg/defaults/specs/centers/jpl_gipsyx.yaml) | IGS Analysis Center |
| [KASI](#kasi) | Korea Astronomy and Space Science Institute | [`kasi_config.yaml`](../../pkg/defaults/specs/centers/kasi_config.yaml) | IGS Global Data Center |
| [NGII](#ngii) | National Geographic Information Institute (Korea) | [`ngii_config.yaml`](../../pkg/defaults/specs/centers/ngii_config.yaml) | IGS Regional Data Center |
| [NRCan](#nrcan) | Natural Resources Canada (CSRS) | [`nrcan_config.yaml`](../../pkg/defaults/specs/centers/nrcan_config.yaml) | IGS Analysis Center |
| [TUG](#tug) | Graz University of Technology (ITSG) | [`tug_config.yaml`](../../pkg/defaults/specs/centers/tug_config.yaml) | IGS Analysis Center |
| [VMF](#vmf) | TU Wien — Vienna Mapping Functions | [`vmf_config.yaml`](../../pkg/defaults/specs/centers/vmf_config.yaml) | Troposphere Products |
| [WUM](#wum) | Wuhan University GNSS Research Center | [`wuhan_config.yaml`](../../pkg/defaults/specs/centers/wuhan_config.yaml) | IGS Analysis Center |

---

## Server Reference

Every server declared across all centers. "Auth" is the server's
`auth_required`; every server declares `max_connections: 4`. "Products served"
lists the `product_name` of its offerings; those marked `available: false`
are in parentheses and are skipped by the catalog.

| Center | Server ID | Hostname | Protocol | Auth | Products Served |
|--------|-----------|----------|----------|------|-----------------|
| BKG | `bkg_https` | `https://igs.bkg.bund.de` | https | false | ORBIT, CLOCK, ERP, BIA, IONEX, SINEX, RNX3_BRDC |
| CAS | `cas_gipp_ftp` | `ftp://ftp.gipp.org.cn` | ftp | **true** | IONEX, BIA |
| CDDIS | `cddis_ftps` | `ftp://gdc.cddis.eosdis.nasa.gov` | ftps | false | ORBIT, CLOCK, ERP, BIA, SINEX, IONEX, ATTOBX, TROP, RNX3_BRDC, (LEAP_SEC) |
| COD | `code_s3` | `s3://aiub?endpoint=https://zhw-b.s3.cloud.switch.ch&…` | s3 | false | ORBIT, CLOCK, ERP, BIA, ATTOBX, IONEX, SINEX, TROP |
| ESA | `esa_ftp` | `ftp://gssc.esa.int` | ftp | false | ORBIT, CLOCK, ERP, BIA, IONEX, SINEX |
| EUREF | `euref_https` | `https://epncb.oma.be` | https | false | SINEX |
| GFZ | `gfz_sftp` | `sftp://anonymous:anonymous%40isdc-data.gfz.de@isdc-data.gfz.de` | sftp | false | ORBIT, CLOCK, ERP, TROP, SINEX, (BIA) |
| GRGS | `grgs_ftp` | `ftp://ftpsedr.cls.fr` | ftp | false | ORBIT, CLOCK, ERP, BIA, SINEX, ATTOBX |
| IGS | `ign_ftp` | `ftp://igs.ign.fr` | ftp | false | ORBIT, CLOCK, ERP, BIA, ATTOBX, SINEX, TROP, RNX3_BRDC, IONEX |
| IGS | `igs_http` | `https://files.igs.org` | https | false | ATTATX |
| JPL | `jpl_sideshow` | `https://sideshow.jpl.nasa.gov` | https | false | ORBIT, CLOCK, ERP, BIA, IONEX, TROP, SINEX; GipsyX: JPL_GNSS_META, JPL_GNSS_EO, JPL_GNSS_PCM, JPL_GNSS_POS, JPL_GNSS_TDP, JPL_GNSS_WLPB, JPL_GNSS_DONE |
| KASI | `kasi_ftp` | `ftp://nfs.kasi.re.kr` | ftp | false | ORBIT, CLOCK, ERP, BIA, ATTOBX, SINEX, IONEX, RNX3_BRDC |
| NGII | `ngii_ftp` | `ftp://nfs.kgps.go.kr` | ftp | false | (RNX3_BRDC) |
| NRCan | `nrcan_ftp` | `ftp://ftp.nrcan.gc.ca` | ftp | false | ORBIT, CLOCK, ERP, BIA, SINEX |
| TUG | `cddis_mirror` | `ftp://gdc.cddis.eosdis.nasa.gov` | ftps | false | ORBIT, CLOCK, ERP, BIA, ATTOBX |
| VMF | `vmf_https` | `https://vmf.geo.tuwien.ac.at` | https | false | VMF, OROGRAPHY_1X1, OROGRAPHY_5X5 |
| WUM | `wuhan_ftp` | `ftp://igs.gnsswhu.cn` | ftp | false | ORBIT, CLOCK, ERP, BIA, ATTOBX, IONEX, RNX3_BRDC, LEAP_SEC, SAT_PARAMS, (SINEX) |

The two `ftps` servers use an `ftp://` hostname: the declared protocol wins,
and FTPS here means FTP with explicit TLS. Credentials, where a server needs
them, are written into the hostname URL, as GFZ's anonymous SFTP login is.
HTTPS requests without them are sent the netrc entry (`$NETRC`, else
`~/.netrc`) for the host they go to, including a host they are redirected to.
FTP, FTPS and SFTP logins never read netrc.

---

## Center Details

### BKG

**Federal Agency for Cartography and Geodesy**
Website: <https://igs.bkg.bund.de/>

Full HTTPS mirror of the IGS combined product archive. No authentication
required. Serves IGS final, rapid, and ultra-rapid orbit/clock/ERP solutions
from GPS week 1 to present, merged RINEX 3 broadcast navigation organized by
year/DOY, SINEX, and ionosphere (GIM) files. Products use the IGS long filename
convention (AAA=`IGS`, V=0, PPP=`OPS`). Besides the daily `BRDC00IGS` file it
offers BKG's rolling current-day mixed-GNSS broadcast navigation file
(CCC=`WRD`), published before the daily file is available.

Directories: `root_ftp/IGS/products/{GPSWEEK}/`,
`root_ftp/IGS/products/ionex/{YYYY}/{DDD}/`, `root_ftp/IGS/BRDC/{YYYY}/{DDD}/`.

---

### CAS

**Chinese Academy of Sciences — GNSS Research Center (GIPP)**
Website: <https://www.gipp.org.cn/>

CAS is an IGS MGEX analysis center, primarily known for Global Ionosphere Maps
(IONEX, AAA=`CAS`) and multi-GNSS differential code biases (DCB/OSB). The CAS
GIM is one of the primary inputs to the IGS combined GIM. It is distinct from
WUM (Wuhan University) and SHA (Shanghai Astronomical Observatory).

The GIPP FTP server `ftp.gipp.org.cn` is declared `auth_required: true`, and
its spec notes that it has been unreachable from outside China since 2026-04
(FTP port 21 is silently dropped). The spec recommends the CDDIS or IGN mirrors
for CAS products.

---

### CDDIS

**NASA Crustal Dynamics Data Information System**
Website: <https://cddis.nasa.gov/>

NASA's archive for space geodesy data (GNSS, SLR, VLBI, DORIS) and the primary
IGS Global Data Center. Mirrors products from all IGS and MGEX Analysis Centers
in GPS-week subdirectories (`gnss/products/{GPSWEEK}/`), including the IGS
real-time combination (TTT=`RTS`) archived daily. Broadcast navigation is under
`gnss/data/daily/{YYYY}/{DDD}/{YY}p/`.

The server is declared `ftps` (explicit TLS) with `auth_required: false`:
anonymous login with an email address. Its description notes that some
products may require a NASA Earthdata login. The leap-second offering is
marked `available: false`. No CDDIS HTTPS server is declared: Earthdata
sign-in would need a netrc entry for `urs.earthdata.nasa.gov`, and without
one its copies would fail with `network.ErrDenied` and turn "missing" results
into "unreachable".

---

### COD

**Center for Orbit Determination in Europe (CODE / AIUB)**
Website: <https://www.aiub.unibe.ch/>

CODE is one of the original seven IGS Analysis Centers. Produces precise orbits,
clocks, ERP, ionosphere maps (one of the primary GIM producers), signal biases,
attitude, and troposphere delay products. AC code `COD`.

Products are read from an anonymously listable S3-compatible bucket (`aiub`)
at SWITCH, which is where `https://download.aiub.unibe.ch/CODE/` redirects. The
bucket is not on AWS; the region in the hostname only satisfies the client.
The former FTP server, `ftp.aiub.unibe.ch`, no longer resolves. Directories:
`CODE/` and `CODE/{YYYY}/`.

---

### ESA

**European Space Agency / ESOC**
Website: <https://www.esa.int/>

ESA's European Space Operations Centre in Darmstadt produces precise orbits,
clocks, ERP, biases, and GIM products (AC code `ESA`), and is the primary
producer for Galileo. ESA uses `CNT=BIA` instead of `CNT=OSB` in long
filenames. Anonymous FTP at `gssc.esa.int` (ESA GNSS Science Support Centre).

---

### EUREF

**EUREF Permanent GNSS Network (EPN)**
Website: <https://epncb.oma.be/>

EPN is a European regional network of continuously operating GNSS reference
stations, coordinated by the EUREF sub-commission and operated by the Royal
Observatory of Belgium. It provides RINEX observation data from 400+ European
stations and weekly SINEX coordinate solutions in ETRS89. HTTPS only — no FTP.
It does **not** host IGS combined orbit/clock products. The only offering
configured is SINEX, under `pub/product/referenceframe/A{GPSWEEK}/`.

---

### GFZ

**GFZ German Research Centre for Geosciences (Potsdam)**
Website: <https://www.gfz-potsdam.de/>

GFZ publishes OPS-only precise orbit, clock, ERP, troposphere, and SINEX
products under `/gnss/products/`, organized into `final/` and `rapid/` weekly
archives (`w{GPSWEEK}/`). The service is reached by anonymous SFTP; the
`anonymous` login and its password are written into the hostname URL. The bias
offering is marked `available: false`.

---

### GRGS

**Groupe de Recherche de Géodésie Spatiale (CNES/CLS)**
Website: <https://igsac-cnes.cls.fr/>

GRGS is a French IGS Analysis Center (AC code `GRG`) contributing to both IGS
and MGEX combinations. Produces precise orbits, clocks, ERP, signal biases, and
attitude ORBEX files. Orbits, clocks, and attitude files must be used together,
as radial orbit and attitude differences are compensated in the clock products.
Anonymous FTP at `ftpsedr.cls.fr`, under `pub/igsac/{GPSWEEK}/`; mirrored by
CDDIS and IGN.

---

### IGS

**International GNSS Service — combined products**
Website: <https://igs.org/>

The IGS Combined Products (AAA=`IGS`) are produced by the Analysis Center
Coordinator and distributed via IGN France FTP (`igs.ign.fr`), and mirrored at
CDDIS, BKG, and KASI. The `files.igs.org` HTTPS server serves ANTEX antenna
calibrations (ATTATX), both the current file and the `pcv_archive/` (format
version 1).

---

### JPL

**NASA Jet Propulsion Laboratory**
Website: <https://www.jpl.nasa.gov/>

JPL is one of the founding IGS Analysis Centers (AC code `JPL`) and the primary
contributor of ionosphere VTEC maps. Products include orbit, clock, ERP, bias,
ionosphere (GIM), troposphere, and SINEX, via HTTPS at
`sideshow.jpl.nasa.gov/pub/jpligsac/{GPSWEEK}/`. FTP access was discontinued
in 2019.

[`jpl_gipsyx.yaml`](../../pkg/defaults/specs/centers/jpl_gipsyx.yaml)
`extends: JPL` with JPL's native GipsyX products on the same `jpl_sideshow`
server: the meta, EO, PCM, POS, TDP and WLPB files, each offered as Final
(`pub/JPL_GNSS_Products/Final/{YYYY}/`) and as Rapid
(`pub/JPL_GNSS_Products/Rapid/{YYYY}/`), plus the marker file JPL publishes
once a day's Rapid products are complete (JPL_GNSS_DONE). These are not in
upstream gpm-specs.

---

### KASI

**Korea Astronomy and Space Science Institute**
Website: <https://gnss.kasi.re.kr/>

KASI is an IGS Global Data Center in Daejeon providing a full-parity anonymous
FTP mirror of IGS and MGEX products from all major Analysis Centers
(`nfs.kasi.re.kr`), organized under `gnss/products/{GPSWEEK}/`. It also archives
RINEX observation data under `gnss/data/`. KASI is a reliable alternative to
CDDIS when FTPS access is not available.

---

### NGII

**National Geographic Information Institute (Korea)**
Website: <https://www.ngii.go.kr/>

South Korea's national mapping agency, operating an IGS Regional Data Center
for the Korean GNSS network (KGPS). Hosts RINEX observation data from Korean
CORS stations, not IGS combined products. The FTP server (`nfs.kgps.go.kr`) is
not reachable from outside Korea, and its only offering is marked
`available: false`. For Korea-region IGS products use KASI instead.

---

### NRCan

**Natural Resources Canada — Canadian Spatial Reference System (CSRS)**
Website: <https://www.nrcan.gc.ca/home>

NRCan is one of the seven founding IGS Analysis Centers (AC code `EMR`) and the
originator of the Precise Point Positioning technique. Produces precise orbits,
clocks, ERP, biases, and SINEX solutions. Anonymous FTP at `ftp.nrcan.gc.ca`
under `gnss/products/{GPSWEEK}/`.

---

### TUG

**Graz University of Technology (ITSG)**
Website: <https://www.tugraz.at/institute/ifg/>

TUG (ITSG) is an IGS MGEX Analysis Center (AC code `TUG`) producing
multi-constellation orbit, clock, ERP, bias, and attitude products with the
GROOPS software; it is known for BDS and Galileo products. TUG does not host
IGS-format products on its own server, so its config declares a server
`cddis_mirror` pointing at CDDIS (`gnss/products/{GPSWEEK}/`). The spec
suggests the CDDIS center config for direct access.

---

### VMF

**TU Wien — Vienna Mapping Functions**
Website: <https://vmf.geo.tuwien.ac.at/>

TU Wien hosts the Vienna Mapping Functions troposphere grids used for precise
GNSS data reduction, over HTTPS at `vmf.geo.tuwien.ac.at`. Offerings: VMF1
(2.5×2° grid), VMF3 (1×1° and 5×5° grids), and the 1×1 and 5×5 orography grids
(in `station_coord_files`). The VMF1 orography grid (product OROGRAPHY, file
`orography_ell`) is not offered yet; see the TODO in the config.

---

### WUM

**Wuhan University GNSS Research Center**
Website: <http://www.igs.gnsswhu.cn/>

Wuhan University is an IGS Analysis Center (AC codes `WUM`, `WMC`) contributing
GNSS orbit, clock, ERP, bias, attitude, and ionosphere products, plus the
leap-second and satellite-parameter tables. Anonymous FTP at `igs.gnsswhu.cn`.
Products are organized under `pub/gps/products/{GPSWEEK}/` (weekly) and
`pub/whu/phasebias/{YYYY}/{orbit,clock,bias}/` (phase-bias products), with the
tables in `pub/whu/phasebias/table`. The SINEX offering is marked
`available: false`.
