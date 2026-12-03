# ADR-0014: Accepted exposures: SFTP host keys and credentials

- **Status:** Accepted; netrc over HTTPS amended 2026-12-03
- **Recorded in:** `README.md` (Not implemented); [`docs/layers-and-abstractions.md`](../layers-and-abstractions.md) §6; `pkg/adapters/network/sftp.go`; `pkg/adapters/network/credentials.go` (amendment)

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

## Amendment, 2026-12-03

HTTPS requests now read netrc. The decision above still holds for FTP, FTPS,
SFTP and S3.

- `app.New` reads `$NETRC`, else `~/.netrc`, into
  `network.Options.Credentials` unless the caller set it. A missing file means
  none; a malformed one fails `app.New`.
- Every HTTPS request with no `Authorization` header of its own is sent the
  entry for the host it goes to, named without its port. That includes hosts
  a server redirects to: NASA Earthdata sign-in works this way, with an entry
  for `urs.earthdata.nasa.gov` that the archive never sees. A token is sent
  as a bearer token and wins over a user and password.
- Credentials in a server's hostname URL still win. Plain HTTP requests are
  never sent a netrc entry.
- Each network manager keeps a cookie jar, guarded by the public-suffix list,
  so the sign-in's session cookie carries later requests.

Accepted exposure: a netrc `default` entry is sent to every HTTPS host that
has no `machine` entry of its own, including any host a server redirects to.
A user who keeps a `default` entry for another tool hands it to those hosts.
