# gnssommelier (Go)

A Go port sketch of `gnss-product-management` + `gpm-cli`. See
[`docs/go-migration.md`](../docs/go-migration.md) for the design rationale,
benchmarks, and what is deliberately missing.

`pride-ppp` is out of scope.

## Build

```bash
go test ./... && go build -o gnssommelier ./cmd/gnssommelier
```

Requires Go 1.25+. Three dependencies: `gopkg.in/yaml.v3`,
`golang.org/x/sync`, `github.com/jlaffaye/ftp`.

## Specifications

The YAML specs are **not** copied into this tree. `gpm-specs` stays the single
source of truth, so adding a center needs no Go change. Discovery order:

1. `$GNSSOMMELIER_SPECS`
2. `packages/gpm-specs/src/gpm_specs/configs`, found by walking up from the
   working directory

Check what was loaded with `gnssommelier catalog`.

## Commands

```
search     find products across analysis centers
download   find products and fetch them into a workspace
centers    list configured analysis centers
products   list known product types
classify   parse a product filename into its metadata
catalog    show resolved catalog statistics
```

`gnssommelier <command> -h` lists flags.

### Examples

```bash
# What did resolution produce, and from where?
gnssommelier catalog

# Final orbits for one day, preferring CODE then Wuhan
gnssommelier search ORBIT -date 2025-01-15 -where TTT=FIN -prefer AAA=COD,WUM

# A date range, restricted to two centers, as JSON
gnssommelier search CLOCK -date 2025-01-01 -to 2025-01-07 \
    -center COD -center GFZ -json

# Is it already on disk? No network at all.
gnssommelier search ORBIT -date 2025-01-15 -base-dir /data/gnss -local-only

# Fetch the best match into a workspace
gnssommelier download ORBIT -date 2025-01-15 -where TTT=FIN -base-dir /data/gnss

# What is this file?
gnssommelier classify WUM0MGXRAP_20250150000_01D_05M_ORB.SP3
```

### Flags worth knowing

| Flag | Notes |
|---|---|
| `-base-dir` | Workspace root. Without it, search is remote-only and download refuses to run. Also read from `$GNSSOMMELIER_BASE_DIR`. |
| `-where K=V` | Hard filter. Repeatable. `-where TTT=FIN,RAP` means either. |
| `-prefer F=V1,V2` | Ranks without excluding. Repeatable; earlier flags outrank later ones. |
| `-center ID` | Restrict remote centers. Repeatable. Does not disable local lookup — use `-remote-only` for that. |
| `-per-host` | Concurrent operations per server. Keep at 2–4 for CDDIS, which throttles anonymous FTPS; 6–8 is fine for COD, WUM, GFZ. |
| `-local-only` / `-remote-only` | Skip remote / skip workspace. |

Exit codes: `0` found, `1` nothing found or a transfer failed, `2` usage,
`130` interrupted. A search that found nothing distinguishes "every source
answered and none had it" from "some sources were unreachable" in both the
message and stderr.

## Layout

```
cmd/gnssommelier      CLI
internal/tmpl         compiled {FIELD} templates — render and match
internal/spec         YAML decoding, nothing else
internal/catalog      one-pass resolution, indexes, filename classification
internal/workspace    storage roots, exposed as ordinary offerings
internal/plan         query -> directories to list + filename matchers
internal/transport     FTP/FTPS/HTTP(S)/file drivers, pooling, cached listings
internal/discover     execute a plan, match, rank
internal/fetch        verified download, decompress, sidecar
internal/lock         lockfile models (wire-compatible with Python)
internal/app          wiring
```

Each package depends only on those above it.

## Interoperability

Lockfile sidecars are wire-compatible with
`gnss_product_management.lockfile`, verified in both directions: a sidecar
written by this binary parses and hash-validates under the Python
implementation. The two can share a workspace during a phased migration.

## Tests

40 tests across `tmpl`, `catalog`, `plan`, `discover` and `fetch`; clean under
`-race`. They run against the real bundled specs rather than fixtures, so a
spec change that breaks resolution fails the build. End-to-end tests use the
local file driver and contact no center.

```bash
go test -race ./...
go test ./internal/plan/ -run XXX -bench . -benchmem
```

## Not implemented

SFTP, cloud (`s3://`, `gs://`) workspaces, dependency-spec resolution, the
TOML user config, and the `probe` subcommand. Details and effort estimates in
[`docs/go-migration.md`](../docs/go-migration.md#what-is-not-built).
