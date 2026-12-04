# ADR-0003: Readable parameter names are resolved in one place

- **Status:** Accepted, 2026-12-02
- **Recorded in:** [`docs/layers-and-abstractions.md`](../layers-and-abstractions.md) §3 (`ParameterRegistry.Resolve`)

## Context

People write `prodquality: FINAL`; the filenames say `TTT=FIN`. The planner
ignores a field it does not know, so a misspelt or unresolved name silently
widens a search to files its author meant to exclude.

## Decision

- Readable names are data, declared in `query/query_spec.yaml`: each binds a
  name to a field and may name some of its values.
- `catalog.ParameterRegistry.Resolve(name, values...)` is the one place a
  readable name meets the catalog. It rejects an unknown name, a value that
  does not fit the field's pattern, and a field the date computes (`YYYY`).
- `query.Query.Where` below it holds field codes only.

## Consequences

- Every input path resolves through it: `app.Query.Where` and `Prefer`, and a
  dependency's constraints, preferences and coherence fields (see
  [ADR-0006](0006-dependencies-bound-not-compiled.md)).
- A spec tree with no `query/` folder has no readable names; only field codes
  work there.
- Adding a name is a YAML edit, not a code change.
