# ADR-0001: Layers by folder, imports point down only

- **Status:** Accepted, 2026-12-02. Not yet enforced (see Consequences).
- **Recorded in:** [`docs/layers-and-abstractions.md`](../layers-and-abstractions.md) §1, §2, §5

## Context

The port moved from a root package with many internal packages into `pkg/`.
Readers and callers needed to know where a concern lives, and which package
may import which. Without that, I/O creeps into the domain model and policy
creeps into the wiring.

## Decision

A package's parent folder is its layer, and imports point down only:

| Rank | Folder | Holds |
|---|---|---|
| 4 | `pkg/defaults` | The built-in catalog, an `App` over it, the default health file |
| 3 | `pkg/app` | Wiring and the fluent `Query` and `Resolution`; no policy |
| 2 | `pkg/services` | `search`, `fetch`, `resolve` |
| 1 | `pkg/adapters` | `network`, `provenance`: one outside system each |
| 0 | `pkg/model` | `specifications`, `catalog`, `query`, `template`; no network I/O |

Packages in the same folder may import each other. `pkg/app` is the front
door, not the only door: every package beneath it is usable on its own.

## Consequences

- Where a new package goes is decided by which folder it is put in.
- The domain model can be checked without a network.
- **Nothing enforces the rule today.** The `internal/archtest` check the
  layers document describes was never committed. `go list` confirms the rule holds,
  but only by convention. Restoring the check is open work.
- The model is not entirely free of I/O: `specifications.LoadDependency(path)`
  opens a directory on disk, and `Planner.PlanLocal` resolves a path against
  the working directory.

See [the architecture](../architecture.md#layer-definitions) for the layer
definitions and the rules between them.
