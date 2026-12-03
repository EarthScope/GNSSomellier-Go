# ADR-0004: Local storage is a directory, searched as a file server

- **Status:** Accepted, 2026-12-02
- **Recorded in:** [`docs/layers-and-abstractions.md`](../layers-and-abstractions.md) §1.4, §1.5, §3

## Context

"Is it already on disk?" and "which center has it?" are the same question
asked of different places. Earlier designs modelled local storage as its own
type (a multi-root workspace), which needed its own search, its own ranking
and its own path rules, and drifted from the remote ones.

## Decision

- Local storage has no type. It is a directory path passed as an argument:
  `Planner.PlanLocal(query, dir)`, `Fetcher.One(ctx, result, dir)`,
  `resolve.Options.Dir`. `App` holds one, from `Options.BaseDir`.
- `PlanLocal` plans the same files as a remote search, against a synthetic
  `catalog.Server` with protocol `file` whose base is the directory.
- Where a product lives under the directory is the layout's answer:
  `catalog.Home.Dir(values)` and `Home.Stored(filename)`.

## Consequences

- One finder and one ranking rule serve local and remote lookups, and
  "already local" is simply the strongest rank
  ([ADR-0008](0008-ranking-and-cascade.md)).
- `File` is special-cased in a few places: file servers keep no health record
  and no listing cache.
- An object store cannot be the local directory; `BaseDir` must be a local
  path.
