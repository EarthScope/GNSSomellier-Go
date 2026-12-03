# Where we are — 2026-12-02, after the migration into `pkg/`

Follows [2026-12-02-handoff.md](2026-12-02-handoff.md). **Nothing is committed.** The standing rules still hold: no commits, branches or worktrees unless asked, and on feature branches new behaviour is checked with dev scripts, not new tests.

## State

| Repo | Branch | State |
|---|---|---|
| `GNSSomellier-Go` | `go-port-import` | Builds; all remaining tests pass; CLI and dev scripts pass live |
| `USGS_GNSS/gnss-ppp-processing` | `ftd-feat-frgtqueconsumer-spot` | **Does not build.** It imports the root package, which is deleted |

## What changed

1. **`pkg/network` was redesigned.** The core is a per-server limiter; the connection pool is an FTP-only detail on `jackc/puddle`. Retry is `failsafe-go`. The circuit breaker and `internal/health` were merged into one health record owned by the package. An S3 backend on `gocloud.dev/blob` was added. `Patience`, the dial-rate limit and the cache options are gone.
2. **`catalog.Server` exists**, with an enumerated `Protocol` and a per-server `max_connections` declared in the center specs.
3. **Everything else moved into `pkg/`**: `query` (planner, classifier, parameters), `search`, `fetch`, `resolve` and `app`. The workspace was dropped: the local cache is a directory path passed as an argument (`Planner.PlanLocal`, `Fetcher.One`, `resolve.Options.Dir`), and `App` holds one from `Options.BaseDir`.
4. **`pkg/app` is the entry point**, with a fluent `Query` and `Resolution` mirroring the Python `ProductQuery`. `On` takes `query.Date` and `query.Quality` only.
5. **`Ensure` is gone.** Dependency resolution is idempotent through local-first lookup, with `resolve.Options{LocalOnly: true}` for a job that must not touch the network.
6. **Leases, manifests, store publishing and the dependency-spec compile stage were removed.** A dependency is a YAML file loaded with `specifications.LoadDependency` and added to the `App` with `AddDependency`, which keeps it in a map by name. One entry in it is a `Requirement`.
7. **Deleted:** the root package, twelve internal packages and `examples/`. `internal/` holds only `flight` and `archtest`.
8. **The CLI was rewritten** on `pkg/app`. `mirror` became `resolve <DEPENDENCY.yaml>`.
9. **Spec changes** (recorded in `specs/UPSTREAM-PENDING.md`): `max_connections: 4` on every server, and `V: "0"` pinned on the eight long-name products.

The current layout and behaviour are in [`README.md`](../../README.md), `.blueprint/concerns.md` and `.blueprint/layers-and-abstractions.md`.

## Verification

```bash
gofmt -l pkg cmd dev && go vet ./... && go test ./...
```
```bash
go run dev/app_search.go && go run dev/app_download.go && go run dev/app_resolve.go
```

The dev scripts contact CDDIS (FTPS), BKG and JPL (HTTPS) and a public S3 bucket.

## Open items

1. **`gnss-ppp-processing` must be ported** to `a.AddDependency(dep)` once, then `a.Dependency(name).On(query.Date(d)).Resolve(ctx, resolve.Options{})`. It relied on leases, the lease wait and `PRODUCT_STORE` publishing, none of which exist now; that coordination has to be designed elsewhere.
2. **Tests.** `pkg/app`, `query`, `search`, `fetch` and `resolve` have none. About 5,000 lines of tests went with the internal packages.
3. **Plain FTP is unverified live.** It was unreachable from the development machine, with `curl` as well.
4. **No remote center declares RINEX products or an S3 bucket.**
5. **Direct fetch by exact filename** is not implemented, and the `.*` suffix on long-name templates means a target almost never has an exact name.
6. **`~/.netrc` credentials** are not read.
7. **`meta_spec.yaml` format** (optional, from the earlier note): accept a plain mapping per field as well as the list-of-one-key-maps form.

## Bugs fixed along the way

- `jlaffaye/ftp` leaves a 5-second deadline on the control connection after every transfer; a pooled connection reused later failed its next command. The deadline is now cleared before each use.
- Calls queued on a server when it was marked down each repeated the full timeout. They now fail as soon as they are admitted.
- A destination that cannot be written (a full disk, say) was retried and counted against the server. It is now a local error.
- In a date-range search, listings served from the kept cache did not count as "the server answered", so later dates were abandoned.
- A file found locally triggered the greedy rule and left files that were not yet local unsearched.
