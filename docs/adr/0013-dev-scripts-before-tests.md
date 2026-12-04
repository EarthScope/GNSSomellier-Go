# ADR-0013: On feature branches, new behaviour is checked with dev scripts, not tests

- **Status:** Superseded by [ADR-0015](0015-tests-need-no-network.md), 2026-12-03
- **Recorded in:** `CLAUDE.md` (removed in b6f7be8; `git show cde495a:CLAUDE.md`)

## Context

While a feature is still being shaped, tests written against its first
interface get rewritten with it. Disposable scripts let the interface settle
first.

## Decision

- On a feature branch, new behaviour is checked with runnable scripts in
  `dev/` (`//go:build ignore`, `go run dev/<name>.go`), each printing one line
  per check and exiting non-zero on a failure.
- Tests are written once the design has settled.
- Existing tests stay green, and the frozen golden data in
  `pkg/model/catalog/testdata` is not edited to make them pass.

## Consequences

- `search`, `fetch`, `resolve`, `provenance`, `query` and `app` have no tests
  yet.
- Three scripts need no network (`family_choice`, `local_storage`,
  `search_seam`) and are the nearest thing to their tests. Turning them into
  tests is the expected next step once the branch settles.
