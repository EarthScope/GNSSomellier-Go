# Mirror-ordered discovery

Status: agreed design, 2026-11-02. Follows the benchmark at the end of the
"Code migration to Go" session (GNSS-PPP-ETL, branch
`claude/migrate-code-golang-2548cc`, commit `a9e685b`).

## Problem

`discover.Finder.Search` lists every planned directory in parallel and waits
for all of them before ranking. Centers that mirror each other are planned as
independent sources, so one product is looked up on every mirror. In the
benchmark (`AAA=COD`, 2025-01-15):

| product | servers asked | servers needed | time |
|---|---|---|---:|
| ORBIT, CLOCK, ERP, BIA | CDDIS, AIUB (no DNS), KASI (refused) | CDDIS | 2.2–2.5 s |
| ATTOBX | CDDIS, IGN, Wuhan, KASI (refused) | CDDIS | 10.9 s |

Dead hosts are also re-dialed on every run, because breaker state lives only
in memory.

## Requirements

1. **Copy sets.** Targets that look for the same file are copies of one
   another. Two targets are in the same copy set when they have the same
   `Offering.Product.Key()` and the same `File.String()` (the compiled
   filename matcher). Nothing in the specs marks mirrors. The filename already
   identifies the file, so the specs stay unchanged and in sync with gpm-specs.
2. **Order within a copy set**, first key first:
   1. workspace (local) targets;
   2. hosts not marked down by persisted health;
   3. `protocolRank` (the existing transport order in `rank.go`);
   4. center ID, then host address, so the order is total.
3. **One copy at a time.** List the first copy. If it has a match, the copy
   set is done and later copies are not contacted.
4. **A miss moves on.** "Not found", an empty match, or a listing failure each
   start the next copy at once. Mirrors can lag the origin on recent dates, so
   a miss never ends the search early.
5. **Hedging.** If a copy has not answered within `HedgeDelay` (default
   **2 s**), start the next copy as well, without cancelling the first. The
   first copy to return a match wins. When copies are still running, a copy
   that answers later but appears earlier in the order does not replace the
   winner.
6. **Failures.** A copy set that found a match reports no failures, even if
   earlier copies failed. A copy set that ran out of copies reports every
   failure it saw. So `Report.Absent()` keeps its meaning: "every source
   answered and none had it".
7. **One listing per directory per search.** A host+dir pair shared by several
   copy sets is listed at most once per `Search`, success or failure. A failure
   is reported once per host+dir.
8. **Persisted host health.** Each listing outcome is recorded per host
   address. Success and "not found" count as reachable. Any other error counts
   as unreachable, except `transport.ErrCircuitOpen` and caller cancellation,
   which are not recorded. A host is **down** when its most recent outcome was
   unreachable and that outcome is under **6 h** old. Remote copies on a down
   host are **skipped**: not contacted, not hedged into and not recorded
   (skipping does not extend the window). Each skip is a failure wrapping
   `discover.ErrHostDown`, reported under requirement 6 like any other, so a
   copy set left with only skipped copies is unreachable (retryable), never
   absent. Workspace copies are never skipped. Once the 6 h window lapses the
   host is tried again; delete the health file or pass `-health-file ""` to
   force a retry sooner. (Amended 2026-11-02 after the live check: tried-last
   still waited 60-74 s on dead hosts for every product variant no healthy
   mirror publishes.) (Amended 2026-11-02 after the final review: the 6 h
   rule judges the record as loaded at start-up, and within a run a host is
   down only once it has failed twice in this run with no success, so one
   transient failure never skips a host for the rest of a multi-date run.)
   The record is a JSON file, written atomically at `Client.Close`, and only
   when some outcome was recorded. By default it lives at
   `os.UserCacheDir()/gnssommelier/hosts.json`. A missing, corrupt or
   unwritable file never fails a run.
9. **CLI.** `-hedge-delay` (default `2s`; a negative value disables hedging)
   and `-health-file` (default as above; empty disables persistence) are
   shared flags on every command.
10. **Greedy searches.** (Added 2026-11-03.) Under `-patience greedy`, the
    default, timeouts are not retried, and once any copy in a search has
    matched, the search stops waiting on hosts that have not *answered* during
    it. A host answers by opening the connection an operation exchanges data
    over (an FTP data connection, an HTTP response) or by completing an
    operation, "not found" included; accepting a login does not count. Copies
    in flight on such hosts are cancelled, and no new copy is started on one.
    Each is a failure wrapping `discover.ErrAbandoned`, is not recorded by
    host health, and is reported under requirement 6. Listings on hosts that
    have answered are waited for as before. `-patience patient` restores
    retries and waits on every copy. Trade-off: a greedy search can return
    before a preferred center that is slow to connect has answered, so the
    top-ranked result may come from a less preferred source.

## Known trade-off

When the filename matcher leaves a field unbound (for example `SMP`), the first
copy that matches anything wins. A later mirror that also has a file the user's
preferences would rank higher is not consulted. The same-file identity holds
for every product in the current specs, whose long IGS names fully determine
content.

A product that only a down mirror holds is not fetched from it until that
host's 6 h window, counted from its last failure, lapses or the health file is
cleared. Through the resolver's preference cascade, the product is then either
reported unreachable or resolved from a lower-preference center that has it.

## Out of scope

Download fallback to another mirror when a fetch fails (`resolve` uses
`Results[0]` today and this does not change it). SFTP, S3 workspaces, the
`probe` subcommand.
