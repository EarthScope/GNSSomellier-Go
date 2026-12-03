# ADR-0011: Files enter local storage only staged and verified; provenance owns trust

- **Status:** Accepted; provenance deepened 2026-12-03
- **Recorded in:** `pkg/services/fetch` package doc; `pkg/adapters/provenance`

## Context

The Python client streamed downloads straight to their destination, so an
interrupted transfer left a truncated file that later runs trusted as a
satisfied product. Decompression in place had the same risk. The rules for
trusting a file were spread between fetch and provenance.

## Decision

- A file reaches local storage only through `provenance`:
  - `Stage(dest)` writes beside the destination;
  - `Commit` checks that it is not empty, its size matches what the server
    reported, and any checksum the center declares matches. It then renames
    the file into place and writes a `_prov.json` sidecar;
  - `Expand` gunzips the same way.
- `provenance.Check` decides whether a file already there may be used:
  - a file with no sidecar is used;
  - a file that contradicts its sidecar, or a declared checksum, is evicted;
  - a checksum declared by the center outranks the sidecar.
- A `.gz` is expanded unless its layout says `keep_compressed`.
- `fetch` decides what to download and bounds concurrency by staging disk
  (`StagingBytes`), not by the network; network concurrency is the network
  layer's job.
- Sidecar JSON stays wire-compatible with the Python lockfile product record.

## Consequences

- A truncated or corrupt file is never visible at a product's path.
- `fetch.Outcome` reports cached, downloaded or evicted, and whether the file
  was expanded; `resolve.Item.Fetch` carries it.
- Python's default lookup expects `_lock.json`, so it does not find these
  sidecars on its own.
