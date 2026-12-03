# GNSSomellier-Go: what it is for and how it is built

This is the narrative overview. The domain terms in **bold** are defined in
[CONTEXT.md](../CONTEXT.md). For product names and file formats see
[domain/gnss-products.md](domain/gnss-products.md); for the specification
files see [domain/spec-reference.md](domain/spec-reference.md); for the
servers see [domain/data-centers.md](domain/data-centers.md).

## The problem

An analyst who runs precise point positioning for one day needs a set of
precise products for that day:

- satellite orbits (SP3) and clocks (CLK);
- Earth rotation parameters (ERP) and signal biases (BIA);
- satellite attitude (OBX) and antenna corrections (ANTEX);
- a few small tables, such as leap seconds.

A dozen IGS analysis centers publish these products, among them CODE, Wuhan,
GFZ, ESA and JPL. Each product comes in several solution types: final, rapid,
ultra-rapid and real-time (`TTT` = `FIN`, `RAP`, `ULT`, `RTS`). Data centers
such as CDDIS, BKG and IGN mirror them over FTP, FTPS, SFTP, HTTP and S3.

Downloading files is not the hard part. The hard part is that the products
must **belong together**:

- PRIDE-PPPAR needs its orbit, clock, ERP, bias and attitude files from one
  analysis center, one solution type and one project. A Wuhan orbit used with a
  CODE clock does not fail loudly; it gives a silently wrong position.
- GipsyX needs JPL's own six-file day set, stored exactly as JPL publishes it.

A truncated SP3 that is trusted as complete is the same kind of error.
GNSSomellier-Go exists so that a processing engine can ask for "everything I
need for this date" and get a complete set whose members are consistent with
one another, without the engine having to know where each file lives.

## Describing what an engine needs

An engine's needs are written as a **Dependency**: one YAML file listing
**Requirements** (a product, plus constraints such as `TTT: FIN`) and
**Preferences**. Preferences rank candidates without excluding any, for
example `TTT: FIN, RAP, ULT` or `AAA: WUM, COD, GFZ`. The first preference
*cascades*: it is tried one value at a time, which narrows which servers are
contacted at all.

Requirements that must agree form a **Bundle**. They agree on the
**Coherence** fields, which default to analysis center, solution type and
project (`AAA, TTT, PPP`). A bundle resolves whole to exactly one **Family**,
such as `COD/FIN/MGX`, or not at all. When no family can be had whole, the
result names the **closest family** and the required products it lacks. That
lets the analyst tell "not published yet" from "this center never makes BIA".

The built-in dependencies are in
[pkg/defaults/specs/dependencies](../pkg/defaults/specs/dependencies):
`pride-pppar`, `pride-pppar-final`, `pride-pppar-realtime`, `gipsyx-final` and
`gipsyx-rapid`. Dependencies are used exactly as written and are never
compiled. A misspelt product or field is reported against its requirement at
resolve time.

## The promises

The code is organised around five promises. Each section below says where in
the code the promise is kept.

1. **Coherent sets.** A bundle is all one family or it fails.
   [`resolve.Choose`](../pkg/services/resolve/family.go) groups each member's
   candidates by family and ranks the families. It does no I/O, and
   [`dev/family_choice.go`](../dev/family_choice.go) checks it against
   made-up candidates.
2. **The product world is data, not code.** Which centers serve which
   products, under which filename templates and directory layouts, is
   declared in YAML specifications vendored from upstream and embedded in the
   binary. They are decoded strictly, so an unknown key is an error, and
   compiled into an immutable catalog. The spec-compiler design note says the
   compiled catalog "is the program". To add a center, you write YAML, not Go.
3. **Never trust a partial file.** Downloads are staged, their size and
   checksum are verified, and only then are they renamed into place. Each
   kept file carries a provenance sidecar (`_prov.json`), and a file whose
   sidecar no longer matches is evicted and fetched again.
4. **Re-runs are free.** Resolution checks **local storage** first. A day that
   is already complete is confirmed by listing local directories, and no
   server is contacted. That is the whole of the "is it already done?" logic:
   there are no manifests, leases or locks between processes.
5. **Unreachable is not absent.** Public archives throttle and stall:
   - Each server has a connection limit (`max_connections`).
   - Timeouts are never retried.
   - A server that fails twice in one run, or that failed within the last six
     hours, is skipped and recorded in a health file.
   - A mirror that has not answered within two seconds is hedged: the next
     mirror holding the same file is asked as well.

   Results distinguish "no source has it" (`ErrMissing`) from "some sources
   could not be asked" (`ErrUnreachable`). An analyst needs to know whether
   waiting will help.

## How the code is arranged

Clean Architecture is the right map for *where* each promise lives. Read it as
a map of the code, not a claim of purity: the approximations are listed in
the next section.

### The layers at a glance

Each row is a layer and each column is a concern. Read across a row to see
which package does a job at that layer. A row imports only the rows below
it.

| Layer | Describe products | Find files | Store files | Complete a dependency |
|---|---|---|---|---|
| **Main** | `defaults`: built-in specs, environment, health file | ← | ← | ← |
| **Wiring** | `app`: fluent `Query` and `Resolution` | ← | ← | ← |
| **Use cases** | | `search`: walks mirrors | `fetch`: downloads | `resolve`: bundles, families |
| | | ⇣ *through `search.Lister`* | ↓ *concrete* | |
| **Drivers** | | `network`: List · Fetch | `provenance`: trusts files | |
| **Entities** | `catalog`: compiled specs | `query`: Planner | `catalog` Layouts: where files go | `specifications.Dependency`: requirements |
| **Data** | embedded YAML specs: centers, products, layouts, dependencies | ← | ← | ← |

- `defaults`, `app` and the YAML specs span every column. The arrows (←)
  stand for "the same cell".
- The two arrows between the use cases and the drivers mark the one
  boundary that matters:
  - Search reaches the network only through the `search.Lister` interface.
  - Fetch uses `provenance`, and `network`, directly.
- `catalog` also stands for `specifications` and `template`.
- Resolve uses no driver directly; it goes through search and fetch.

### Rings and packages

| Ring | Packages | What lives there |
|---|---|---|
| Entities | `pkg/model/catalog`, `template`, `query` | The compiled catalog of products, parameters, centers, servers, offerings and layouts; filename templates; the planner that turns a query into search targets; the classifier that turns a filename back into its values. No network, no clock. |
| Entities plus loaders | `pkg/model/specifications` | Strict 1:1 structs for the YAML, with source positions for error messages. |
| Use case | `pkg/services/resolve` | Making a dependency complete for a date: local storage first, the preference cascade, bundles and families, and a status for each requirement. |
| Use-case mechanism | `pkg/services/search`, `pkg/services/fetch` | Search walks each set of mirrored copies, hedges slow mirrors and ranks results, through `search.Lister`. Fetch decides what to download and how much disk to stage at once; the layouts say where a file goes, and provenance puts it there. |
| Frameworks and drivers | `pkg/adapters/network`, `pkg/adapters/provenance` | Five protocol backends (FTP/FTPS, HTTP/HTTPS, SFTP, S3 and other buckets, local files) behind one `Manager` (List, Stat, Fetch), connection pools, per-server limits, retries, the stall watchdog, health memory. Provenance decides whether a file in local storage may be used (`Check`), and is the only way a new one gets there (`Stage`, `Commit`, `Expand`), with its `_prov.json` sidecar. |
| Main | `pkg/app`, `pkg/defaults`, `dev/*.go` | `app` wires the packages and offers the fluent `Query` and `Dependency(…).On(date).Resolve` entry points, adding no logic of its own. `defaults` is the configured Main: the embedded specs, `GNSSOMMELIER_SPECS`, the cache and health-file locations. The `dev/` scripts are the entry points on this branch. |
| Data | `pkg/defaults/specs/**/*.yaml` | Specifications supplied from outside and compiled into the entities. |

Each arrow below is an import, from importer to imported. Every import
between the packages under `pkg/` is drawn, as `go list` reports them. The
`dev/` edges show only the main imports; `family_choice.go` also uses
`query` and `search` to build made-up candidates, and the other offline
scripts use `network`, `provenance` and `fetch` directly.

- **Blue dashed arrow:** the one port. `search.Finder` asks the network only
  through `search.Lister`, which `network.Manager` implements in use and a
  scripted fake implements in `dev/search_seam.go`. Search still imports
  `network` for the `Entry` type and its error values.
- **Red arrows:** a use case depending on a concrete driver with no port
  between them (see the next section).

```mermaid
flowchart TB
    subgraph MAIN["Main"]
        defaults["pkg/defaults<br/><i>built-in specs, env, health file</i>"]
        app["pkg/app<br/><i>wiring · fluent Query / Resolution</i>"]
        dev["dev/*.go<br/><i>entry points on this branch</i>"]
    end

    subgraph DATA["Data"]
        specs[("pkg/defaults/specs<br/><i>embedded YAML</i>")]
    end

    subgraph UC["Use case and mechanism"]
        resolve["pkg/services/resolve<br/><i>Dependency → Items · Bundles · Choose</i>"]
        search["pkg/services/search<br/><i>copy sets · hedging · Rank</i>"]
        fetch["pkg/services/fetch<br/><i>what to download · staging budget</i>"]
    end

    subgraph DRV["Frameworks and drivers"]
        network["pkg/adapters/network<br/><i>Manager: List · Stat · Fetch</i>"]
        provenance["pkg/adapters/provenance<br/><i>Check · Stage · Commit · Expand</i>"]
    end

    subgraph ENT["Entities"]
        query["pkg/model/query<br/><i>Planner · Classifier</i>"]
        catalog["pkg/model/catalog<br/><i>compiled Catalog</i>"]
        template["pkg/model/template<br/><i>{FIELD} templates</i>"]
        specifications["pkg/model/specifications<br/><i>strict YAML structs</i>"]
    end

    dev --> defaults
    dev --> app
    dev --> resolve
    defaults --> app
    defaults --> specs
    defaults --> catalog
    defaults --> specifications

    app --> resolve
    app --> search
    app --> fetch
    app --> network
    app --> query
    app --> catalog
    app --> specifications

    resolve --> search
    resolve --> fetch
    resolve --> query
    resolve --> catalog
    resolve --> specifications
    fetch --> search
    fetch --> catalog
    fetch --> template
    search --> query
    search --> catalog
    search --> provenance

    search -. "search.Lister" .-> network
    fetch --> network
    fetch --> provenance

    network --> catalog

    query --> catalog
    query --> template
    catalog --> template
    catalog --> specifications

    linkStyle 25 stroke:#2563eb,stroke-width:2px
    linkStyle 26,27 stroke:#dc2626,stroke-width:2px

    classDef main fill:#f1f5f9,stroke:#64748b,color:#0f172a
    classDef data fill:#fef9c3,stroke:#ca8a04,color:#0f172a
    classDef uc fill:#dbeafe,stroke:#2563eb,color:#0f172a
    classDef drv fill:#fee2e2,stroke:#dc2626,color:#0f172a
    classDef ent fill:#0f172a,stroke:#0f172a,color:#f8fafc
    class defaults,app,dev main
    class specs data
    class resolve,search,fetch uc
    class network,provenance drv
    class query,catalog,template,specifications ent
```

Source dependencies point inward: model ← adapters ← services ← app ←
defaults. `go list` shows no edge pointing outward. The network adapter is
addressed only with entity values (`catalog.Server`), and the model knows
nothing of it.

One idea runs through every ring: **local storage is a server**. The local
directory is searched as a `catalog.Server` with protocol `file`, so a single
finder and a single ranking rule serve both local storage and remote mirrors,
and "already on disk" is simply the strongest ranking.

The rule for "the dependency's preferences" also has a single owner.
`search.Preference.Position` ranks a value, and both result ranking and
family ranking call it.

### One resolution, end to end

The diagram shows `a.Dependency("pride-pppar").On(date).Resolve(ctx, opts)`
for one bundled requirement. An unbundled requirement takes the same path,
but searches greedily, through the preference cascade, and has no `Choose`
step.

```mermaid
sequenceDiagram
    autonumber
    participant App as app.Resolution
    participant R as resolve.Resolver
    participant P as query.Planner
    participant S as search.Finder
    participant N as network.Manager
    participant F as fetch.Fetcher
    participant Pv as provenance

    App->>R: Resolve(dep, date, Options{Dir})
    Note over R: bind once per call: readable names → field codes,<br/>products checked (ResolveRange binds once for every date)

    rect rgb(241, 245, 249)
    Note over R,N: Local storage first
    R->>P: PlanLocal(query, Dir)
    P-->>R: targets on a file server
    R->>S: Find(targets, prefs)
    S->>N: List(file server, dir)
    N-->>S: entries
    S-->>R: local candidates
    end

    alt a family is whole locally
        Note over R: Choose → Family, used in place<br/>(only a missing optional member is searched for)
    else no family is whole locally
        R->>P: Plan(query) for each member
        P-->>R: search targets per offering
        R->>S: Find(targets, prefs, not greedy)
        S->>N: List(server, dir, prefix) per copy set, via search.Lister
        Note over S,N: limits · retries · health · hedge after 2s
        N-->>S: entries, or failures
        S-->>R: ranked candidates + failures
        Note over R: Choose(coherence, prefs, members)<br/>→ families, best first
    end

    loop each family, best first, until one is whole
        Note over R,F: a local candidate is used where it is,<br/>a remote one is downloaded
        R->>F: One(candidate, Dir)
        Note over F: where: layouts Home.Dir and Stored
        F->>Pv: Check(existing copy, checksum)
        Pv-->>F: kept, or evicted, or absent
        F->>Pv: Stage(dest)
        F->>N: Stat, then Fetch into the staged file
        F->>Pv: Commit(size, checksum) → rename + _prov.json
        F->>Pv: Expand(.gz), unless the layout keeps it compressed
        F-->>R: Outcome (cached · downloaded · evicted)
    end

    R-->>App: Result{Items[Found, Fetch], Bundles[Family | Closest, Lacks]}
```

## Where the map is approximate

These are true today. Each one is either a recorded decision or open work.
The decisions are recorded in [docs/adr](adr/README.md).

- **Nothing enforces the layering.** The rings hold by convention. The
  `internal/archtest` check that `.blueprint/` and the README describe does
  not exist in this tree.
- **The model is not entirely free of I/O.** It has no network and no clock,
  and most loaders take an `fs.FS`. But `specifications.LoadDependency(path)`
  opens a directory on disk, and `Planner.PlanLocal` resolves its directory
  against the process's working directory.
- **Dependency inversion is partial.**
  - `search` has a port: it takes a `search.Lister` (List, Down,
    AnsweredSince). The recorded rule was that the interface comes back when
    a fake is written, and `dev/search_seam.go` is that fake. It checks
    hedging, abandonment and down-skipping with no network, which a `file`
    server cannot, because file servers keep no health record.
  - The interface still uses the network's own types, `network.Entry` and
    its error values (`ErrNotFound`, `ErrServerDown`), so search imports
    `network`.
  - `fetch` takes a concrete `*network.Manager` and calls `provenance`
    directly. Its offline check is a `file` server standing in for a center
    (`dev/local_storage.go`).
  - `app` exposes `Network()`.
- **The plan's shape is public.** `search.Result` carries the
  `query.SearchTarget` it matched, and `app.Query.Targets` returns targets.
  This is deliberate, so that a hand-built result can be fetched, but it
  means the planner's output is part of the API. Fetch no longer reads the
  target: it places a file from the result's own values.
- **There is no command-line interface on this branch.** `cmd/gnssommelier`
  has been removed.
- **Most of the code is checked by development scripts, not tests.** The
  `model` packages and `adapters/network` have tests. The services, `app`
  and provenance are exercised by `dev/` scripts, as the project's CLAUDE.md
  asks while a feature branch is open. Three of those scripts need no
  network: `family_choice`, `local_storage` and `search_seam`.

## Why Go

The port was not undertaken for layering. The exploration that led to it
(`docs/go-migration.md` at commit `16a8eef`, since removed from the working
tree) measured the following on one machine, before the code moved into
`pkg/`:

- **Planning CPU, for bulk reprocessing.** Planning one product-day took
  0.28 ms in Go against 28 ms in Python, and a year of `ORBIT` took 0.15 s
  against 10.6 s.
- **Deployment.** A 9 MB static binary that starts in 20 ms, against a
  virtualenv that takes about a second to import. This matters for one
  container per task.
- **One connection budget.** Python's three nested thread pools could exceed
  a server's `max_connections`. Here one limiter owns each server.
- **Defects fixed on the way.** An interrupted download left a truncated file
  that was trusted for good, and searching only local storage still queried
  all 16 remote centers.

Two sources gave the port a consumer. The GipsyX processing-harness PRD
([PRD/gnss-proc-harness.md](../PRD/gnss-proc-harness.md)) asks for fetching,
caching and validation to move out of the harness. The GipsyX dependency PRD
added JPL's native products. The same exploration also warned: "Do not port
for speed alone."

These figures are historical. The benchmarks that produced them are not in
the current tree.

## Not built

- Coordination between processes: two processes resolving the same date may
  both download a file. Staging makes this safe, but the work is repeated.
- An object store used as local storage.
- `~/.netrc`: credentials come only from a server's URL.
- Real-time SSR streams (NTRIP/RTCM). Real-time products are fetched only as
  files (`TTT: RTS`).
