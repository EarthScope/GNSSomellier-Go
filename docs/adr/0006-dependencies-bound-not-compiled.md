# ADR-0006: Dependencies are used as written, bound once per call, never compiled

- **Status:** Accepted, 2026-12-02; binding added 2026-12-03
- **Recorded in:** `pkg/services/resolve` package doc and `binding.go`

## Context

A dependency is the list of products one processing task needs (for example
PRIDE-PPPAR or GipsyX). It belongs to the engine, not to the catalog. An
earlier design compiled dependencies into the catalog with digests; that stage
was removed with the manifests. Afterwards, each call resolved the
dependency's readable names again for every date, in four places.

## Decision

- A dependency is a YAML file, loaded with `specifications.LoadDependency` and
  used as written. It is not part of the catalog.
- Each `Resolve` or `ResolveRange` call binds it to the catalog once, however
  many dates it covers: preferences, constraints and coherence fields are named
  as the catalog names them ([ADR-0003](0003-readable-names-in-one-place.md)),
  and each required product is checked to exist.
- A name or product the catalog does not have fails only the requirement (or
  bundle) that uses it. A preference the catalog cannot name fails the whole
  dependency.

## Alternatives considered

- Bind at `App.AddDependency` and reject a bad dependency up front (decided
  against on 2026-12-03). It reports errors earlier, but makes one misspelt
  optional constraint block every other requirement.

## Consequences

- `ResolveRange` lives in `resolve`, so a range is bound once.
- Errors surface at resolve time, not at load time.
