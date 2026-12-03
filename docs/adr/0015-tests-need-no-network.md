# ADR-0015: Every package is tested without a network; live checks stay as scripts

- **Status:** Accepted, 2026-12-03. Supersedes [ADR-0013](0013-dev-scripts-before-tests.md).
- **Recorded in:** this record; the tests under `pkg/`

## Context

ADR-0013 deferred tests while the design settled, and checked new behaviour
with scripts in `dev/`. The design has settled enough to be released as a Go
module, and a module others import needs tests that run anywhere, in CI
included. The rule ADR-0013 came from, in `CLAUDE.md`, was removed in
b6f7be8.

## Decision

- Every package under `pkg/` has tests, and no test needs a network. Where a
  package talks to the outside world, a stand-in replaces it:
  - `search` gets a scripted `search.Lister`;
  - `fetch` gets a temporary directory served as a `file` server;
  - `network` gets local `httptest` servers for HTTP index-page parsing,
    retries, refusals, Earthdata-style sign-in redirects and netrc reading.
- Tests that depend on time run under `testing/synctest`, so they check exact
  durations without waiting. Tests that start goroutines check with `goleak`
  that none is left running.
- Checks that need the real servers stay as scripts in `dev/`
  (`//go:build ignore`, run with `go run`). The network adapter's live tests
  run only when `GNSSOMMELIER_LIVE` is set.
- The three offline dev scripts became tests and were removed:
  `family_choice.go` became `resolve/family_test.go`, `local_storage.go`
  became the `fetch` and `provenance` tests, and `search_seam.go` became
  `search/search_test.go`.
- CI runs gofmt, `go vet`, staticcheck, `go test -race ./...` and govulncheck
  on every push and pull request.

## Consequences

- A refactor that changes behaviour fails `go test` instead of waiting for
  someone to rerun a script.
- The frozen golden data in `pkg/model/catalog/testdata` still is not edited to
  make a test pass.
- What the real servers do (throttling, and listing formats beyond the HTTP
  index pages the `network` tests copy) is only checked by hand, through the
  `dev/` scripts and the live network tests.
