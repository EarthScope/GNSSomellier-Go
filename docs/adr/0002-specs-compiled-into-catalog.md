# ADR-0002: Specifications are data, compiled in stages into an immutable catalog

- **Status:** Accepted, 2026-12-02
- **Recorded in:** `docs/superpowers/specs/2026-12-02-spec-compiler-design.md` (removed in b6f7be8; `git show cde495a:docs/superpowers/specs/2026-12-02-spec-compiler-design.md`)

## Context

Which centers serve which products, under which filename templates and
directory layouts, is domain knowledge that changes more often than the code.
The YAML comes from upstream gpm-specs and must stay in sync with it. Before
this decision, the path from YAML to usable objects was spread over ad-hoc
functions in three packages, and the same structs served as both parse result
and compiled result.

## Decision

- Spec files are vendored into `pkg/defaults/specs` and embedded in the
  binary. Adding a center is a YAML change, not a Go change.
- **Spec types** (`pkg/model/specifications`) only decode YAML, strictly: an
  unknown key is an error. Each named entry records its file and line.
- **Compiled types** (`pkg/model/catalog`) are immutable and fully resolved.
  One compile function per kind (parameters, formats, products, centers,
  layouts) runs in dependency order against the registries before it.
- One generic `Registry[T]` owns lookup, declaration order and duplicate
  detection. `catalog.Compile` is the driver. A stage runs only when the
  stages it depends on produced no diagnostics, and every fault in a stage is
  reported with its position.
- Compiled objects compute, render and match. They never touch the network or
  the disk, and nothing date-specific is evaluated at compile time.

## Alternatives considered

1. Keep the existing link functions and only split the types. Rejected: it
   keeps the ad-hoc maps and the compile work spread over three packages.
2. One monolithic `Compile` function. Rejected: the same problem, bigger.

## Consequences

- "The compiled catalog is the program": planning, searching and fetching
  take compiled values and do no compiling of their own.
- Strict decoding rejects keys the Go port does not implement, such as
  Python's `refresh_on_force`, instead of silently resolving a different spec.
- Re-syncing from upstream replaces the files, so local changes must be
  re-applied. The sync script and the list of local changes were removed in
  b6f7be8; both are still at `cde495a` (`scripts/sync-specs.sh`,
  `pkg/defaults/specs/UPSTREAM-PENDING.md`).
- Dependencies are deliberately not part of the catalog; see
  [ADR-0006](0006-dependencies-bound-not-compiled.md).
