# ADR-0009: Mirrors are walked one at a time and hedged; a search waits, a resolution is greedy

- **Status:** Accepted, 2026-11-02; greedy rule amended 2026-11-03
- **Recorded in:** `docs/superpowers/specs/2026-11-02-mirror-ordered-discovery.md` (removed in b6f7be8; `git show cde495a:docs/superpowers/specs/2026-11-02-mirror-ordered-discovery.md`); `pkg/services/search`

## Context

Centers mirror each other, and each was planned as an independent source, so
one product was listed on every mirror and the slowest or deadest host set the
pace. In the benchmark, ATTOBX asked four servers when one would do and took
10.9 s.

## Decision

- Targets that look for the same file (same product key and filename pattern)
  form a **copy set**. Nothing in the specs marks mirrors; the filename
  identifies the file.
- Copies are tried one at a time, in order: local first, then hosts not marked
  down, then by protocol, then by center and address.
- A miss or failure moves on to the next copy at once.
- A copy that has not answered within the hedge delay (default 2 s) is joined
  by the next; the first match wins.
- `greedy` is an argument to `Finder.Find`:
  - off for `Query.Search` and inside a bundle: it waits for every server and
    reports everything available;
  - on for a single requirement: once a file is found on a server, servers
    that have never answered are abandoned (`ErrAbandoned`).

## Consequences

- When a filename leaves a field unbound, the first copy that matches anything
  wins, and a later mirror's better-ranked file is not consulted.
- A greedy resolution can return before a slow preferred center answers.
- Search reaches the network through `search.Lister`, so this behaviour is
  tested without a network (`pkg/services/search/search_test.go`, see
  [ADR-0012](0012-interfaces-need-two-adapters.md)).
