# pkg/services API

The service packages do the work a query asks for: `search` finds planned targets on the servers, `fetch` downloads what was found into a local directory, and `resolve` makes a whole dependency complete for a date.

This page lists what the packages export. The full reference, with every doc comment, is printed by `go doc`.

## Package search

- **Import path:** `github.com/EarthScope/GNSSomellier-Go/pkg/services/search`
- **Source:** `pkg/services/search`
- **Full reference:** `go doc -all ./pkg/services/search`

Package `search` takes the targets a query planned and finds them on the servers: it lists the planned directories, matches filenames, and returns ranked results. Targets that look for the same file on different servers form a copy set; each set is walked one copy at a time and stops at the first copy with a match. A copy that is slow to answer is hedged: the next is started alongside it. Listing failures are returned beside the results, so a caller can tell "this server is unreachable" from "this server has nothing for that day".

| Name | Description |
|---|---|
| `type Finder` | Runs searches. Safe for concurrent use. |
| `func New(net Lister, o Options) *Finder` | Returns a Finder that lists through `net`. |
| `(*Finder) Find(ctx context.Context, targets []query.SearchTarget, prefs []Preference, greedy bool) (Report, error)` | Looks for every target and returns what it found, ranked by `prefs`. With `greedy` false it waits for every server; with `greedy` true it stops waiting on servers that have never answered once any result is found. |
| `type Lister` | What a Finder needs from the network: `List`, `Stat`, `Down` and `AnsweredSince`. `*network.Manager` is one. `Stat` is used only for a server that cannot list its directories (`catalog.Server.Unlisted`, spec key `listing: false`): the file is asked for by exact name, then with each compression suffix (`.gz`, `.Z`, `.bz2`, `.zip`), and the first that exists is the match. |
| `type Options` | Tunes a Finder. `HedgeDelay` is how long to wait on a copy before also starting the next; zero means `DefaultHedgeDelay`, negative never hedges. |
| `const DefaultHedgeDelay = 2 * time.Second` | How long a copy may go unanswered before the next copy in its set is started alongside it. |
| `type Preference` | Ranks results by a field (`Field`, `Order`) without excluding any of them. `Position` is where a value falls in the order. |
| `func Rank(rs []Result, prefs []Preference)` | Orders results in place: files already in a local directory first, then by each preference in turn, then by protocol, then by source and filename. |
| `type Report` | The outcome of a search: `Results`, `Failures` and `Listed`. `Absent` reports that the search completed everywhere and found nothing. |
| `type Result` | One file found: its product, source, server, directory, filename, size, field values and declared checksum. Methods: `Path`, `URI`, `Local`, `LocalPath`, `AnalysisCenter`, `Timeliness`. |
| `type Failure` | A directory that could not be listed, and why. It is an `error`, and `errors.Is` finds causes such as `network.ErrServerDown` in it. |
| `var ErrAbandoned` | The error of a copy that was not waited for: a result had already been found, and this copy's server had not yet answered. |
| `var ErrUnlistable` | The failure of a copy on a server that cannot list its directories, for a file whose name the query leaves open (`SearchTarget.Name` is empty). It is reported like any other copy failure. |

## Package fetch

- **Import path:** `github.com/EarthScope/GNSSomellier-Go/pkg/services/fetch`
- **Source:** `pkg/services/fetch`
- **Full reference:** `go doc -all ./pkg/services/fetch`

Package `fetch` downloads products a search found into a local directory. A download lands in a temporary file and is renamed into place only after size and checksum verification, and decompression is staged the same way, so an interrupted transfer never leaves a partial file at the real path. Where a file goes is the layouts' answer (`catalog.Home`); whether a file already there may be used is `provenance`'s. Concurrency is bounded by staging disk: each transfer reserves its expected size before it starts. Concurrent requests for the same destination file are collapsed into one transfer.

| Name | Description |
|---|---|
| `type Fetcher` | Downloads into a local directory given with each call, laid out as the catalog's layouts declare. |
| `func New(net *network.Manager, layouts catalog.Layouts, stagingBytes int64) *Fetcher` | Returns a Fetcher that downloads through `net`, staging at most `stagingBytes` at once. Zero selects `DefaultStagingBytes`. |
| `(*Fetcher) One(ctx context.Context, r search.Result, dir string) Outcome` | Fetches a single result into `dir`, in the subdirectory the layouts store its product in. |
| `(*Fetcher) All(ctx context.Context, rs []search.Result, dir string) ([]Outcome, error)` | Fetches every result into `dir`, concurrently, preserving input order in the returned outcomes. |
| `type Outcome` | The result of one fetch: `Result`, `Status`, `Path`, `Bytes`, `Decompressed`, `Err`. `OK` reports whether it left a usable file in the local directory. |
| `type Status` | What a fetch did; see the table below. |
| `const DefaultStagingBytes int64 = 2 << 30` | Bounds the total size of transfers staged at once. |

| `Status` | Value | Meaning |
|---|---|---|
| `Cached` | `"cached"` | A valid copy was already in the local directory. |
| `Downloaded` | `"downloaded"` | The file was transferred. |
| `Evicted` | `"evicted"` | A corrupt cached copy was replaced. |
| `Skipped` | `"skipped"` | The source declined to serve a usable file: the server reports the file as empty. |
| `Failed` | `"failed"` | No verified file was produced: the transfer or its verification failed, no layout stores the product, or no local directory was given. |

## Package resolve

- **Import path:** `github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve`
- **Source:** `pkg/services/resolve`
- **Full reference:** `go doc -all ./pkg/services/resolve`

Package `resolve` makes a dependency complete for a date: it finds every product the dependency names and brings the missing ones into local storage. A dependency is a YAML file, read with `specifications.LoadDependency` and used as it is; nothing compiles it ahead of time. Resolving is idempotent: each requirement is looked for in local storage first, so a dependency that is already complete is confirmed without asking any server. Requirements a dependency groups into a bundle are resolved together, so that they come from one family (one assignment of values to the bundle's coherence fields, such as `AAA=COD, TTT=FIN, PPP=OPS`). The package coordinates nothing between processes, and it writes no dependency lockfile: the `Result` it returns is the record of a resolution, and each file `fetch` downloads is committed through `provenance`, which writes a sidecar beside it.

| Name | Description |
|---|---|
| `type Resolver` | Resolves dependencies. Safe for concurrent use. |
| `func New(cat *catalog.Catalog, planner *query.Planner, finder *search.Finder, fetcher *fetch.Fetcher) *Resolver` | Returns a Resolver that plans against `cat`, looks through `finder`, and downloads with `fetcher`. |
| `(*Resolver) Resolve(ctx context.Context, dep *specifications.Dependency, date time.Time, o Options) (Result, error)` | Makes `dep` complete for `date` and reports each requirement's outcome. The error is nil only when every requirement that is not optional is satisfied. |
| `(*Resolver) ResolveRange(ctx context.Context, dep *specifications.Dependency, dates []time.Time, o Options) ([]Result, error)` | Resolves `dep` for each date and returns one `Result` per date, in order. |
| `type Options` | Tunes one resolution: `Dir` (the local cache directory), `LocalOnly` (contact no server), `DryRun` (find everything, download nothing). |
| `type Result` | The outcome for one dependency and one date: `Dependency`, `Date`, `Items`, `Bundles`. Methods: `Complete`, `Err`, `Path`, `Paths`. |
| `type Item` | The outcome for one requirement: `Requirement`, `Status`, `Found`, `Fetch`, `Path`, `Hash`, `Size`, `Err`. `Hash` is the file's `sha256:<hex>` digest as its provenance sidecar records it; the file is never read for it, and it is empty when there is no sidecar or the sidecar's size disagrees with the file. `Size` is the file's size, or -1 when there is no `Path`. Methods: `OK`, `Source`, `URI`, `Values`, `Bytes`. |
| `type Status` | How a requirement was satisfied, or why it was not; see the table below. |
| `type Bundle` | What one of a dependency's bundles resolved to: its `Name`, `Products`, the `Family` every member was taken from, and, when there is none, the `Closest` family and what it `Lacks`. |
| `type Family` | One assignment of values to a bundle's coherence fields. Methods: `IsZero`, `Pin`, `String`, `Value`. |
| `type Member` | One bundle member's candidates, as `Choose` takes them. |
| `func Choose(fields []string, prefs []search.Preference, members []Member) Choice` | Groups each member's candidates by their values for the coherence fields, and ranks the families by `prefs`. It does no I/O. |
| `type Choice` | A bundle's candidates grouped by family, with the families ranked. Methods: `Families`, `Candidates`, `Closest`. |
| `var ErrNotLocal` | A requirement that is not in local storage, from a resolution told not to look anywhere else. |
| `var ErrMissing` | A requirement no source has: every server asked answered, and none had it. |
| `var ErrUnreachable` | A requirement that was not found, where some servers could not be asked. |

| `Status` | Value | Meaning |
|---|---|---|
| `Local` | `"local"` | The file was already in local storage. |
| `Fetched` | `"fetched"` | The file was downloaded. |
| `Remote` | `"remote"` | The file was found on a server and not downloaded, because the resolution was a dry run. |
| `Missing` | `"missing"` | No source has the file (`ErrMissing`), or it is not in local storage and the resolution was `LocalOnly` (`ErrNotLocal`). |
| `Unreachable` | `"unreachable"` | It was not found and some sources could not be asked. |
| `Failed` | `"failed"` | The requirement could not be bound to the catalog, searched for, or downloaded; `Err` says which. |

## PRIDE-PPPAR processing

The Python project documents a `pride-ppp` package here, which runs the PRIDE-PPPAR precise point positioning software on RINEX (Receiver Independent Exchange Format) observation files. This module has no such package. What it has for PRIDE-PPPAR is data: the built-in dependencies `pride-pppar`, `pride-pppar-final` and `pride-pppar-realtime` in `pkg/defaults/specs/dependencies`, which `resolve` makes complete like any other dependency.
