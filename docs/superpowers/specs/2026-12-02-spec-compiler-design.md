# Spec compiler: specs compiled in stages into registries — design

Status: draft for review, 2026-12-02.

## Intent

Treat the YAML spec files the way a compiler treats source code. Each file is parsed into a plain spec structure. Each spec is then compiled against the registries of the specs it depends on, producing an immutable typed object, which goes into that kind's registry. The compiled catalog is the program. The query layer (planning, discovery, download) supplies values at query time and does no compiling of its own.

Why: today the path from YAML to usable objects is spread across ad-hoc functions in three packages, and the same structs act as both parse result and compiled result. The user wants clean abstractions that read like a compiler pipeline: spec types, compile steps, registries.

## Goals

- **Two kinds of type, kept apart.**
  - **Spec types**, in `pkg/specifications`, only decode YAML. They carry no fields that a later step fills in.
  - **Compiled types**, in `pkg/catalog`, are immutable and fully resolved.
- **One compile function per kind, run in dependency order.** Each reads only upstream registries and returns its compiled objects plus diagnostics.

  | Input | Compiles against | Produces | Into |
  |---|---|---|---|
  | `ParameterSpec` | — | `Parameter` | `Registry[Parameter]` |
  | `FormatSpec` | Parameters | `Format` (its variants) | `Registry[Format]` |
  | `ProductSpec` | Formats, Parameters | `Product` (its variants) | `Registry[Product]` |
  | `CenterSpec` | Products, Parameters, Centers (for `extends`) | `Center` (servers and offerings) | `Registry[Center]` |
  | `CacheSpec` | Products | `Layout` | `Registry[Layout]` |
  | `DependencySpec` | Products, Layouts | `Set` | `Registry[Set]` |

- **One generic `Registry[T]`** that owns name lookup, declaration order, and duplicate detection. A duplicate error names both definitions.
- **Diagnostics carry file and line.** Every named spec entry records where it was declared: parameter, format variant, product binding, center, server, offering, cache collection, set. A compile run reports every fault it can find before stopping.
- **One driver**, `catalog.Compile`, runs the stages in order. It skips a stage only when a registry that stage needs is unusable.
- **Compiled objects are complete placeholders for the query layer.** Nothing date-specific is evaluated at compile time.
  - A compiled `Parameter` that is computed carries its compute function (`p.Compute(t)`). A spec that declares `derivation: computed` for a field with no implementation fails to compile.
  - Compiled formats and products carry a parsed filename template. Every placeholder must name a declared parameter, or be pinned or patterned by the product. This is checked at compile time.
- **`internal/catalog` becomes a search index only:** the filename matcher, lookup by product, and effective patterns. It is built from the compiled catalog. It no longer compiles templates, owns compute functions, or links specs.

## Non-goals

- No change to search, planning or download results. Offering order, pin groups, filename matching and ranking stay the same.
- No change to the YAML format or to the vendored gpm-specs files.
- No new spec kinds, no discovery of offerings from servers, no RINEX offerings.
- No public query API (Search/Plan/Download). This design only prepares the compiled catalog it would build on.

## Anti-goals (a failure even if it works)

- **Set digests change.** A set digest is sha256 over the set file's raw bytes, then for each layout entry sorted by product, `"\n"+product+"\t"+directory+"\t"+keepCompressed` (`resolve.NewSet`). If it changes, every existing manifest on disk and in S3 reads as unresolved. The compiled `Set` must produce byte-identical digests.
- **A generic "Stage" interface or plugin framework that every kind must implement.** The stages take different inputs. Plain functions plus one generic `Registry[T]` are the abstraction; anything heavier is ceremony.
- Spec types that again carry compiled-only fields.
- Compiled objects that a caller can mutate through a returned slice or map.

## Constraints

- No commits, branches or worktrees unless the user asks (standing rule).
- Layering is enforced by `internal/archtest`.
  - `pkg/template` (see below) is rank 0, `pkg/specifications` rank 1, and `pkg/catalog` rank 2.
  - All three are pure core: no network, subprocesses, signals or adapters.
- The public root package keeps its current surface: `Registry.Add*`, `AddTreeFS`, `Build`, `Catalog.Set`/`Sets`/`Sources`/`Layouts`/`Offerings`, and `NewClient`. Errors may now carry line numbers, so their text may change.
- `gnss-ppp-processing` must still build and pass its tests. It uses only the root package and `pkg/specifications` through `ProductSpecs()` FS embedding.
- The existing test suite stays green. Tests that assert exact error text may be updated to the new positioned format, and nothing else about them.

## Approaches considered

1. **Staged compile with a generic registry (chosen).** Separate spec types and compiled types, one compile function per kind, `Registry[T]` for symbol tables, and a driver.
   - Pro: clear phases, one home for each kind's rules, duplicate handling written once, positioned diagnostics.
   - Con: a broad refactor touching `pkg/specifications`, `pkg/catalog`, `internal/catalog`, `internal/registry`, `internal/resolve` and `internal/workspace`.
2. **Keep the current Link functions and only split the types.** Spec types become pure, and `LinkProducts`/`LinkCenters` output separate compiled types.
   - Pro: smaller.
   - Con: keeps the ad-hoc local maps, the hand-written duplicate checks and the compile work spread over three packages, which are the things the user objected to.
3. **One monolithic `Compile` that does everything in one function.**
   - Pro: fewest types.
   - Con: the "tedious function" the user wants to replace, only bigger.

## Compile means build a live object

"Compile" turns a spec (the passive record of the YAML) into a live instance with its own behaviour: `ParameterSpec` → `Parameter`, `ProductSpec` → `Product`, and so on. Live means live in memory only (decided 2026-12-02). Compiled objects compute, render, match and expand. They never touch the network or disk, which keeps `pkg/catalog` pure core. Searching servers and downloading stay in the query layer (`discover`, `fetch`), which takes these objects as input.

Behaviour each live type offers. Exact signatures are settled in the plan.

| Type | Behaviour |
|---|---|
| `Parameter` | `Computed() bool`; `Compute(t time.Time) string` for date fields; `Match(v string) bool` against its effective pattern |
| `Template` (`pkg/template`) | `Fields()`; `Render(values)`; `Regexp(patterns)` / `Match(name)` → captured values |
| `Format` (variant) | `Parameter(name)`; `Filename` template |
| `Product` | embeds its `Format` variant; `Pattern(field)` (effective: product, then format, then parameter); `Pins()`; `Key()` |
| `Offering` | embeds its `Product`; `Combinations()`; `Directory` template; `Server` |
| `Center` | `Servers()`; `Offerings()` |
| `Layout` | `Home(productID)` → collection directory template and keep-compressed |
| `Set` | `Name`, `Digest`, `Dependencies`; nothing date-bound |
| Parameter registry | `Bind(t time.Time)` → values of every computed field, for the query layer |

## Decided parts of the how

- **Packages.**
  - `pkg/specifications`: spec (parse) types and strict loaders only. Each named entry gets a `Pos{File string; Line int}` taken from the YAML node.
  - `pkg/catalog`: compiled types, `Registry[T]`, the compile functions, `Diagnostic`/`Diagnostics`, and the `Compile` driver. The current `pkg/catalog.Catalog` accessors (`Centers`, `Center`, `Offerings`, `Products`, `Product`, `Offering.Combinations`) stay, now reading from the registries.
  - **`internal/tmpl` moves to `pkg/template`.** The compiled types expose templates publicly, and an exported field of an internal type can't be named by callers.
- **Inheritance stays embedding with copied values**, as chosen earlier.
  - A compiled `Format` variant holds its compiled `Parameter`s, with format overrides applied.
  - A compiled `Product` embeds its compiled format variant.
  - A compiled `Offering` embeds its compiled `Product`, with center pins applied.
  - Product variants keep a binding index, so two bindings of the same format variant stay distinct.
- **Computed fields.** The date compute functions move from `internal/catalog/fields.go` into `pkg/catalog`, where the Parameter stage attaches them. The parameter registry offers `Bind(t time.Time) template.Values` for the query layer, which is today's `Fields.Bind`.
- **Center `extends`.** The Center stage compiles every base center first, then applies each extension against the base in the same registry. An extension of an unknown center is a diagnostic. Merging the server and offering namespaces and the duplicate checks stay as they are today.
- **Layouts and sets.**
  - `CacheSpec` compiles to `Layout`, which takes over the checks in `registry.checkLayouts`. `workspace.Register` takes compiled layouts instead of `[]*CacheSpec`.
  - `DependencySpec` compiles to `Set`, which takes over `registry.checkSet` and the digest from `resolve.NewSet`. `internal/resolve` consumes `*catalog.Set`.
  - `internal/registry` keeps only collecting spec files (`Add*`, `AddTreeFS`, the `GNSSOMMELIER_SPECS` override) and calling the driver.
- **Error model.** `Diagnostic{Pos, Msg}`. `Diagnostics` implements `error` by joining entries as `file:line: msg`, sorted by position. The driver returns a nil catalog when any diagnostic exists, as `Build` does today.

## Settled after the builder check

The builder check raised the questions below. Items marked *(call)* are the author's decisions, made because the conversation and the code left them open. Everything else is already answered by the code.

- **Raw bytes for the set digest *(call)*.** The loader records what it read. `DependencySpec` gets `Raw []byte` (`yaml:"-"`), which the loader sets alongside `Source`. This is parse output, not a field a compile step fills in, so the anti-goal still holds.
- **`resolve.LoadSet` and `LoadSetFS` are deleted *(call)*.** Nothing outside tests calls them, and every Set is compiled by the catalog.
- **Which layout entries a Set carries.**
  - Today's rule holds: each product has at most one home, because a product listed in two collections is already an error (`registry.checkLayouts`).
  - A set carries the home of each of its dependency products, in dependency order. Sorting and de-duplication then happen inside the digest exactly as in `resolve.NewSet`.
  - The compile step also keeps the checks `registry.checkSet` makes today, with the same meaning:
    - unknown product;
    - no collection in any layout;
    - not offered by any center;
    - constraint on an undeclared field;
    - pattern that doesn't compile;
    - value that doesn't match its pattern.
- **Root surface *(call)*.** The root package's `Set` alias moves to `*catalog.Set`, which keeps `Name` and `Digest`. `Set.Spec *DependencySpec` is replaced by compiled `Dependencies` plus `Source`. Nothing outside this repo reads `Set.Spec`: gnss-ppp-processing only passes sets to `Ensure`. `Layouts()` still returns names, and `Offerings()` still returns `*pkg/catalog.Catalog`.
- **When a stage is skipped *(call)*.** A stage runs only if every stage it depends on produced no diagnostics. This matches today's rule ("centers checked against a product set that failed would only report noise"). Within a stage, every fault is reported. Stages that don't depend on a failed stage still run: a layout fault doesn't stop centers from being checked.
- **`internal/catalog` *(call)*.** It gets one constructor, `NewIndex(*pkg/catalog.Catalog)`. The methods it offers to `plan`, `discover`, `client` and `workspace` stay the same in name and meaning, so those packages change only where they built from spec types (`workspace.Register`). Their tests pass unmodified apart from asserted error text.
- **Duplicate keys.** `Registry[T]` keys on each kind's identity:
  - parameter name;
  - format/version/variant;
  - product ID;
  - center ID;
  - layout name;
  - set name.

  Servers and offerings are namespaces inside a center, as they are today, not global registries.
- **Declaration order** is the order files are added. Globs within `AddTreeFS` are already sorted, which keeps offering order deterministic.
- **Baseline.** The current working tree, including the finished declared-offerings `pkg/catalog` work, is the starting point.

## Left to the builder

- Internal file layout inside `pkg/catalog`, and helper names.
- How positions are captured during decode (custom `UnmarshalYAML` per entry type, or decoding through `yaml.Node`), as long as every named entry gets a line.
- Whether `Registry[T]` stores values or pointers, given that compiled objects are immutable and accessors return copies.
- The order of migration steps, as long as the suite stays green after each one.
