# Specs pending upstream

These specs are a vendored copy of gpm-specs (see `SOURCE`; base commit
`8758b874dd7fb6c7e0a29da658dbab7afe75433d`). The additions below are local and
have not yet been contributed upstream.

| Schema | Added key |
| --- | --- |
| cache layout collection (`cache/*.yaml`; upstream `local/*.yaml`) | `keep_compressed` (keep a collection's files as published, compressed) |
| center server (`centers/*.yaml`, `servers[]`) | `max_connections` (most connections to hold open to the server at once; 4 when absent) |

The JPL native GipsyX specs that use it are not from upstream. They sit in the
folder for their kind, each with `gipsyx` in its name: `meta/gipsyx_meta.yaml`,
`formats/gipsyx_format_spec.yaml`, `products/gipsyx_product_spec.yaml`,
`centers/jpl_gipsyx.yaml` (offerings added to the JPL center) and
`cache/gipsyx_cache.yaml`. `scripts/sync-specs.sh` keeps any file with `gipsyx`
in its name. `dependencies/` (the built-in dependencies, `gipsyx-final` and
`gipsyx-rapid`) is not from upstream either, and the sync does not touch it.

Upstream's `local/` directory is `cache/` here, and `local_config.yaml` is
`cache_config.yaml`; the sync script renames them as it copies. Upstream's
`products/format_spec.yaml` is `formats/format_spec.yaml` here; the sync script
moves it.

Some values are also changed locally:

| File | Change |
| --- | --- |
| `centers/cddis_config.yaml` | three offerings added for the IGS real-time combination that CDDIS archives: `cddis_orbit_rts`, `cddis_clock_rts`, `cddis_bia_rts` (`AAA: IGS`, `TTT: RTS`). |
| `centers/cddis_config.yaml` | three offerings added for the ultra-rapid products CDDIS mirrors: `cddis_orbit_ult` (ten centers), `cddis_clock_ult` (GRG, the only center with an ultra-rapid clock file) and `cddis_erp_ult`, all `TTT: ULT`, `PPP: OPS`. Only the issue at 00:00 is found for a date. |
| `products/product_spec.yaml` | `ORBIT` and `CLOCK` pin `LEN` to `0[12]D` where upstream pins `01D`, because ultra-rapid orbit and clock files span two days. Without this no ultra-rapid orbit matches at any center. |
| `centers/cod_config.yaml` | the offerings are upstream's, but the server is AIUB's S3-compatible bucket (`s3://aiub` at `zhw-b.s3.cloud.switch.ch`, id `code_s3`). Upstream declares `https://www.aiub.unibe.ch/download` with a `listing_url` key, which this implementation does not support. |

Three files also carry `TODO` comments that upstream does not have, recording
known gaps: `centers/wuhan_config.yaml` (LEAP_SEC and SAT_PARAMS have only a
plain-FTP source), `centers/vmf_config.yaml` (no offering for OROGRAPHY) and
`cache/cache_config.yaml` (no home for OROGRAPHY_1X1). `scripts/sync-specs.sh`
replaces these files, so the comments must be carried over by hand.

One directory is not from upstream at all: `query/`, which holds
`query_spec.yaml`, the readable names for parameters and their values
(`prodquality` for `TTT`, `FINAL` for `FIN`). `scripts/sync-specs.sh` does not
touch it. Upstream has a `query/query_config.yaml` of its own, which describes
search axes (`solution` → `TTT`, `campaign` → `PPP`, `sampling` → `SMP`) and
per-product profiles; it is not vendored and nothing here reads it.
