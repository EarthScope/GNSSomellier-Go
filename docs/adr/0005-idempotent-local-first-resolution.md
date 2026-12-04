# ADR-0005: Resolution is idempotent; no manifests, leases or coordination

- **Status:** Accepted, 2026-12-02
- **Recorded in:** [`docs/layers-and-abstractions.md`](../layers-and-abstractions.md) §1.6, §6; `pkg/services/resolve` package doc

## Context

An earlier design kept per-date manifests, leases and set digests, and
published to a blob store, so that runs could tell whether a date was already
done and processes could coordinate. It was a large surface, and every manifest
on disk became wrong whenever its digest's inputs changed.

## Decision

- Each requirement is looked for in local storage first. A file already there
  satisfies it.
- That is the whole of the "is it already done?" logic: resolving a complete
  date lists local directories and contacts no server.
- There are no manifests, leases, stores or coordination between processes.
  The manifest API in `provenance` was deleted on 2026-12-03.

## Consequences

- Re-runs are free and need no state beyond the files and their sidecars.
- Two processes resolving the same date may both download a file. Each
  download is staged and renamed into place
  ([ADR-0011](0011-files-enter-local-storage-verified.md)), so neither sees a
  partial file, but the work is repeated.
- There is no record of what satisfied a dependency; each resolve re-derives
  it from disk.
- Coordination, if needed, is to be handled outside this module.
