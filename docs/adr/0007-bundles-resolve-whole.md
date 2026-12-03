# ADR-0007: A bundle resolves whole to one family, chosen without I/O

- **Status:** Accepted; `Choose` and `Result.Bundles` added 2026-12-03
- **Recorded in:** `pkg/services/resolve/bundle.go`, `family.go`; [`docs/domain/CONTEXT.md`](../domain/CONTEXT.md)

## Context

Products a processing engine uses together must agree. PRIDE-PPPAR needs its
orbit, clock, ERP, bias and attitude from one analysis center, solution type
and project; mixing them gives a silently wrong position. The rule and its
ranking were spread over closures in `resolveBundle`, and the chosen family was
an internal string that callers re-derived, incorrectly.

## Decision

- A **bundle** names requirements that must agree on its **coherence** fields
  (default `AAA, TTT, PPP`). A **family** is one assignment of those values.
- Every member is searched for all its candidates (not greedily), candidates
  are grouped by family, and the families every required member has are
  ranked by the dependency's preferences. The first family that can be had
  whole is taken; if a required member fails to download, the next is tried.
- A bundle resolves whole or not at all.
- A family already whole in local storage is used without asking a server,
  even if the servers now hold a higher-ranked one.
- The selection is `resolve.Choose`, a pure function with no I/O.
  `Result.Bundles` reports the chosen `Family`, or the `Closest` one and what
  it `Lacks`.

## Consequences

- Callers read the family from the result instead of rebuilding it.
- Family choice is tested with made-up candidates
  (`pkg/services/resolve/family_test.go`).
- When no family is whole, every member reports the same failure, even members
  some source has.
