# ADR-0014: Accepted exposures: SFTP host keys and credentials

- **Status:** Accepted
- **Recorded in:** `README.md` (Not implemented); [`docs/layers-and-abstractions.md`](../layers-and-abstractions.md) §6; `pkg/adapters/network/sftp.go`

## Context

The archives are public, and nothing is uploaded to them. The Python client
did not verify SFTP host keys either.

## Decision

- An SFTP server's host key is accepted without checking.
- A server is anonymous unless its hostname URL carries a user and password.
  `~/.netrc` is not read.
- A server's credentials come from whichever center's declaration reaches the
  network manager first, since servers are keyed by protocol and host.

## Consequences

- An SFTP connection could be intercepted; what it would yield is a product
  file, which provenance and declared checksums then check.
- Credentials live in the spec YAML when a server needs them.
- Two centers that declare the same host with different credentials do not
  both work; this is open.
