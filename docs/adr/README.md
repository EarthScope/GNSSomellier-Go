# Architecture decision records

Each record states one decision: its context, what was decided, and what
follows from it. A decision listed here should not be re-argued without
new information. To change one, add a record that supersedes it and update
the old record's status.

For how the decisions fit together, read [the overview](../overview.md).

| ADR | Decision | Status |
|---|---|---|
| [0001](0001-layers-by-folder.md) | Layers by folder, imports point down only | Accepted, 2026-12-02. Not yet enforced (see Consequences). |
| [0002](0002-specs-compiled-into-catalog.md) | Specifications are data, compiled in stages into an immutable catalog | Accepted, 2026-12-02 |
| [0003](0003-readable-names-in-one-place.md) | Readable parameter names are resolved in one place | Accepted, 2026-12-02 |
| [0004](0004-local-storage-is-a-server.md) | Local storage is a directory, searched as a file server | Accepted, 2026-12-02 |
| [0005](0005-idempotent-local-first-resolution.md) | Resolution is idempotent; no manifests, leases or coordination | Accepted, 2026-12-02 |
| [0006](0006-dependencies-bound-not-compiled.md) | Dependencies are used as written, bound once per call, never compiled | Accepted, 2026-12-02; binding added 2026-12-03 |
| [0007](0007-bundles-resolve-whole.md) | A bundle resolves whole to one family, chosen without I/O | Accepted; `Choose` and `Result.Bundles` added 2026-12-03 |
| [0008](0008-ranking-and-cascade.md) | Ranking puts local first, then preferences; only the first preference cascades | Accepted |
| [0009](0009-mirrors-as-copy-sets.md) | Mirrors are walked one at a time and hedged; a search waits, a resolution is greedy | Accepted, 2026-11-02; greedy rule amended 2026-11-03 |
| [0010](0010-server-health-and-retries.md) | Timeouts are never retried; unreachable servers are remembered | Accepted, 2026-11-02; refusals amended 2026-12-03 |
| [0011](0011-files-enter-local-storage-verified.md) | Files enter local storage only staged and verified; provenance owns trust | Accepted; provenance deepened 2026-12-03 |
| [0012](0012-interfaces-need-two-adapters.md) | An interface is added only when a second adapter exists | Accepted, 2026-12-02; first application 2026-12-03 |
| [0013](0013-dev-scripts-before-tests.md) | On feature branches, new behaviour is checked with dev scripts, not tests | Superseded by [0015](0015-tests-need-no-network.md) |
| [0014](0014-accepted-security-exposures.md) | Accepted exposures: SFTP host keys and credentials | Accepted; netrc over HTTPS amended 2026-12-03 |
| [0015](0015-tests-need-no-network.md) | Every package is tested without a network; live checks stay as scripts | Accepted, 2026-12-03 |

## Writing a new record

Copy an existing record. Keep these parts:

- **Status**: Proposed, Accepted, or Superseded by ADR-NNNN, with a date.
- **Recorded in**: where the decision was first written down.
- **Context**: the forces at play.
- **Decision**: what was decided.
- **Alternatives considered**: only if any were.
- **Consequences**: what follows from it, including the costs.

Use the terms in [CONTEXT.md](../domain/CONTEXT.md).
