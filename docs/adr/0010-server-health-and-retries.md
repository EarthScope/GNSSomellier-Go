# ADR-0010: Timeouts are never retried; unreachable servers are remembered

- **Status:** Accepted, 2026-11-02; refusals amended 2026-12-03
- **Recorded in:** `docs/superpowers/specs/2026-11-02-mirror-ordered-discovery.md` (removed in b6f7be8; `git show cde495a:docs/superpowers/specs/2026-11-02-mirror-ordered-discovery.md`); `pkg/adapters/network` (`server.go`, `health.go`, `shared.go`, `ftp.go`)

## Context

Public archives throttle, stall and go dark. Re-dialing dead hosts on every
run cost minutes, and retrying a server that timed out rarely helped.

## Decision

- **Retries.** A timeout is never retried. Other transient failures are
  retried with exponential backoff. "Not found" is never retried, and
  "unreachable" is never reported as "not found". FTP 450 is not treated as
  absence.
- **Health.** Within a run, a server is marked down after 2 failures with no
  success. Across runs, a server whose latest outcome was a failure is skipped
  for 6 hours. Only "did not answer" counts: a refused login or an HTTP error
  means it answered. The record is saved on close, only when something was
  observed. A missing, corrupt or unwritable health file never fails a run.
- **File servers** keep no health record and no listing cache.
- **Shared listings.** Identical concurrent listings share one request
  (`shared.go`), not `singleflight`, so one caller giving up does not fail the
  others.
- **Limits.** Each server has a limiter sized to its `max_connections`
  (default 4), with one permit held back for listings.

## Consequences

- Remembering down hosts is what makes repeated runs fast. In the migration
  benchmark, a whole-set dry run took 71.2 s on the first run, while two hosts
  failed to dial, and 2.3 s on the second, with them remembered as down
  (`docs/go-migration.md` at commit `16a8eef`).
- A product only a down mirror holds is not fetched from it until its window
  lapses or the health file is cleared; it is then reported unreachable or
  found at a lower-preference center.
- Results distinguish `ErrMissing` from `ErrUnreachable`.

## Amendment, 2026-12-03

A refusal is treated like "not found": it is never retried and never counts
against the server's health, since the server answered and the next attempt
would send the same credentials. It is reported as `network.ErrDenied`: an
HTTP 401 or 403, an FTP 530 on login, an SSH login refused, an SFTP
permission error, an S3 permission error, or an HTTP redirect to another
host that answers with a web page (a sign-in form). For an FTPS server tried
in plain FTP first and then with TLS, only the TLS attempt's error decides.
