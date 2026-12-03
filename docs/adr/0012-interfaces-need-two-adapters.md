# ADR-0012: An interface is added only when a second adapter exists

- **Status:** Accepted, 2026-12-02; first application 2026-12-03
- **Recorded in:** [`docs/layers-and-abstractions.md`](../layers-and-abstractions.md) §5

## Context

An interface with one implementation is a hypothetical seam: it widens the
surface without letting anything vary. `search.Lister` was removed for exactly
that reason. But some behaviour (hedging, abandonment, skipping down servers)
cannot be checked against a `file` server, because file servers keep no
health record.

## Decision

- Services take concrete types until a second adapter is actually written.
- `search.Finder` takes a `search.Lister` (`List`, `Down`, `AnsweredSince`).
  `network.Manager` is one adapter; the scripted fake in
  `pkg/services/search/search_test.go` is the second.
- `fetch` and `app` still take the concrete `*network.Manager`, and `fetch`
  calls `provenance` directly. Fetch is checked against a `file` server in a
  temporary directory (`pkg/services/fetch/fetch_test.go`).

## Consequences

- Dependency inversion is partial: the services still import `network` for
  `Entry` and its error values.
- The next candidate for an interface is fetch's use of the network, when a
  fake for it is needed.
