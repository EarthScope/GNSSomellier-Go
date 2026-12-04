# ADR-0008: Ranking puts local first, then preferences; only the first preference cascades

- **Status:** Accepted
- **Recorded in:** `pkg/services/search/rank.go`; `pkg/services/resolve` package doc

## Context

Several files can satisfy one request: different centers, solution types and
protocols. The ranking must honour what the caller prefers without letting
transport details outrank data quality.

## Decision

- `search.Rank` orders results by:
  1. already in local storage;
  2. each preference in turn;
  3. protocol, as a tiebreak only;
  4. source and filename, so the order is total.
- A preference ranks and never excludes. A value it does not list ranks after
  every value it does, and values compare without regard to case.
  `Preference.Position` is the single implementation, used by both result
  ranking and family ranking.
- In dependency resolution, only the first preference cascades: it is tried
  one value at a time (`AAA=COD`, then `AAA=GFZ`), stopping at the first that
  finds anything, then without it. It is the one that decides which servers
  are contacted at all. Later preferences only rank among files already found.

## Consequences

- A rapid orbit on plain FTP never beats a final orbit on FTPS because of its
  protocol.
- A preference on a field the product's filename lacks cannot narrow anything,
  so it does not cascade.
