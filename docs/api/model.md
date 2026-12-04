# pkg/model API

The model packages: decoding the YAML specifications, compiling them into a catalog, planning where a product would be, and the path templates all of that is built on. None of them contacts a server.

This page lists what the packages export. The full reference, with every doc comment, is printed by `go doc`.

## Package catalog

- **Import path:** `github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog`
- **Source:** `pkg/model/catalog`
- **Full reference:** `go doc -all ./pkg/model/catalog`

Package `catalog` compiles the decoded specifications into live, immutable objects held in registries: parameters, then formats, products, centers and layouts, each compiled against the registries before it. The compiled `Catalog` answers what the specs say: every product, every offering each analysis center declares, and where each product is stored. It does no I/O.

### Compiling

| Name | Description |
|---|---|
| `type Sources` | Every decoded spec to compile, each kind in the order files were added. Its `AddTreeFS` method adds every spec file in a tree laid out like the built-in one; `AddParametersFS`, `AddNamesFS`, `AddFormatsFS`, `AddProductsFS`, `AddCenterFS` and `AddLayoutFS` add one file of one kind. |
| `func Compile(src Sources) (*Catalog, error)` | Runs every compile stage in dependency order. When any stage reports a diagnostic it returns a nil catalog and the diagnostics as one error. |
| `func CompileParameters(...)` | Compiles parameter specs into a registry, then binds the readable names of the query-names specs to its fields. |
| `func CompileFormats(...)` | Compiles format specs into a registry keyed `"format/version/variant"`. |
| `func CompileProducts(...)` | Compiles product specs against the compiled formats and parameters. |
| `func CompileCenters(...)` | Compiles center specs against the compiled products. A spec with `Extends` adds servers and offerings to the center it names. |
| `func CompileLayouts(...)` | Compiles cache specs against the compiled products. A product may live in at most one collection across every layout. |
| `type Diagnostic` | A compiler fault tied to the place in a spec file that caused it. Renders as `"<pos>: <msg>"`. |
| `func Errorf(at specifications.Pos, format string, args ...any) Diagnostic` | Builds a `Diagnostic` at the given position with a formatted message. |
| `type Diagnostics` | An ordered collection of faults. `Err` returns nil when empty, otherwise one error listing every entry sorted by file and line. |
| `type Registry[T]` | A symbol table of named entries of one kind, in declaration order. Made with `NewRegistry`; `Add` reports a duplicate name as a diagnostic. |
| `type View[T]` | A read-only view of a `Registry`: `Get`, `Len`, `Names`. |

### The compiled catalog

| Name | Description |
|---|---|
| `type Catalog` | A compiled spec set. Read-only after `Compile` and safe for concurrent use. |
| `(*Catalog) Products() []string` | Every product ID, sorted. |
| `(*Catalog) Product(id string) []Product` | The variants of product `id`, in the order its spec binds them, or nil. |
| `(*Catalog) Centers() []Center` | Every analysis center, sorted by ID. |
| `(*Catalog) LinkedCenters() []Center` | Every analysis center in the order the specs declare them. |
| `(*Catalog) Center(id string) (Center, bool)` | The analysis center called `id`. |
| `(*Catalog) Offerings(center, product string) []Offering` | The offerings of `center` for `product`; an empty argument matches any. |
| `(*Catalog) Parameters() ParameterRegistry` | The compiled parameters. |
| `(*Catalog) Formats() View[Format]` | The compiled format variants, keyed `"format/version/variant"`. |
| `(*Catalog) Layouts() Layouts` | The compiled storage layouts, in declaration order. |
| `(*Catalog) CompileLayouts(specs []*specifications.CacheSpec) ([]Layout, error)` | Compiles extra layout specs against the catalog without adding them to it. |

### Compiled objects

| Name | Description |
|---|---|
| `type Parameter` | A live field declaration: a pattern describing its values and, for date-derived fields, a function computing the value for a date. |
| `type ComputeFn func(time.Time) string` | Derives a field value from a processing date. |
| `type ParameterRegistry` | The read-only registry of parameters. `Bind` evaluates every computed field for a date; `Resolve` turns a parameter as a person names it (`"prodquality"`, `"final"`) into the catalog's field and codes (`"TTT"`, `"FIN"`). |
| `type Format` | A live format variant: an ordered parameter list and a filename template. |
| `type Product` | One product bound to one format variant, with the binding's constraints and filename override applied. Embeds `Format`. |
| `type Products` | The read-only registry of products; each entry holds the product's variants in binding order. |
| `type Center` | A base center with its extensions merged in: the union of their servers and offerings. |
| `type Server` | One endpoint a center declares, resolved and validated: `ID`, `Protocol`, `Host`, `Base`, `Auth`, `MaxConns` and more. `URL` returns `scheme://host[/base]` without credentials. |
| `type Offering` | One product variant served by one center from one server and directory. Embeds the `Product` it serves, narrowed by the center's pins. |
| `type Protocol` | How a server is reached: `FTP`, `FTPS`, `HTTP`, `HTTPS`, `SFTP`, `S3`, `File`, or the zero value `ProtocolUnknown`. |
| `func ParseProtocol(s string) (Protocol, bool)` | The protocol named `s`, ignoring case. |
| `type Layout` | A compiled cache layout: where each product it lists is stored. |
| `type Layouts` | The read-only registry of layouts. `Home` returns where a product is stored across every layout. |
| `type Home` | Where one product is stored locally: the collection that holds it, its directory template, and whether files keep their compression. |
| `const DefaultMaxConns = 4` | The connection limit of a server whose spec declares none. |

## Package query

- **Import path:** `github.com/EarthScope/GNSSomellier-Go/pkg/model/query`
- **Source:** `pkg/model/query`
- **Full reference:** `go doc -all ./pkg/model/query`

Package `query` turns a question about a product into the places to look for it: one `SearchTarget` per directory to list and filename pattern to match. Planning is pure computation over a compiled catalog; it contacts no server and reads no file. A `Classifier` goes the other way, from a filename to its product.

| Name | Description |
|---|---|
| `type Query` | What to look for: `Product` and `Date` (both required), and optional `Versions`, `Variants`, `Where` and `Centers`. `Where` uses field codes. |
| `type Planner` | Plans queries against a catalog. Safe for concurrent use. |
| `func NewPlanner(cat *catalog.Catalog) *Planner` | Returns a Planner over `cat`. |
| `(*Planner) Plan(q Query) ([]SearchTarget, error)` | Expands `q` into search targets on the centers' servers. An unknown product or center is an error. |
| `(*Planner) PlanLocal(q Query, dir string) ([]SearchTarget, error)` | Plans `q` against the local cache directory `dir` instead of the centers. It reads nothing: `dir` need not exist. |
| `type SearchTarget` | One place a product may be: a directory on a server, and the pattern that identifies matching files in it. `Key` identifies the file it looks for. |
| `type Bindings` | A two-level view of the field values bound for one target: the date-derived fields shared by every target, plus the target's own. |
| `const LocalSource = "local"` | The `Source` of a search target, and of a result, that is in a local cache directory and not on a center's server. |
| `type Classifier` | Works out which product a filename is. Needs no date and contacts nothing. Safe for concurrent use. |
| `func NewClassifier(cat *catalog.Catalog) (*Classifier, error)` | Compiles one anchored pattern per product variant in `cat`. |
| `(*Classifier) Classify(filename string, constraints map[string]string) (Match, bool)` | Parses a product filename back into its product variant and field values. |
| `type Match` | What a filename was classified as: `Product` and `Values`. |

## Package specifications

- **Import path:** `github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications`
- **Source:** `pkg/model/specifications`
- **Full reference:** `go doc -all ./pkg/model/specifications`

Package `specifications` decodes the YAML specifications into plain structs. It does decoding and nothing else: no resolution, no template compilation, no cross-referencing. Everything it returns mirrors the YAML one-for-one, so that a spec-authoring mistake surfaces here with a file and field name. The loaders read through an `fs.FS`, so the same code serves the embedded copy and a directory on disk.

### Loaders

| Name | Description |
|---|---|
| `func LoadParameters(fsys fs.FS, src string) (*ParameterSpec, error)` | Reads a parameter spec (`meta/meta_spec.yaml` shape). |
| `func LoadQueryNames(fsys fs.FS, src string) (*QuerySpec, error)` | Reads a query-names file: readable names for parameters and their values. |
| `func LoadFormats(fsys fs.FS, name string) (*FormatSpec, error)` | Reads one format spec file. |
| `func LoadProducts(fsys fs.FS, name string) (*ProductSpec, error)` | Reads one product spec file. |
| `func LoadCenter(fsys fs.FS, name string) (*CenterSpec, error)` | Reads one `centers/*.yaml` file. |
| `func LoadCache(fsys fs.FS, name string) (*CacheSpec, error)` | Reads one cache layout file (`cache/*.yaml`). |
| `func LoadDependency(path string) (*Dependency, error)` | Reads one dependency YAML file from disk. |
| `func LoadDependencyFS(fsys fs.FS, name string) (*Dependency, error)` | Reads one dependency YAML file from `fsys`. |

### Decoded types

| Name | Description |
|---|---|
| `type ParameterSpec`, `Parameter` | A whole parameter spec file, and one field declaration in it. |
| `type QuerySpec`, `QueryName` | A whole query-names file, and one readable name bound to one parameter. |
| `type FormatSpec`, `Format`, `FormatVersion`, `FormatVariant`, `FieldRef` | A format spec file; a top-level format entry; its versions; a leaf variant (an ordered parameter list plus a filename template); a variant's reference to a declared parameter. |
| `type ProductSpec`, `ProductEntry`, `ProductBinding` | A product spec file; one named product; its binding to one format variant, with constraints that pin or narrow fields. |
| `type CenterSpec`, `Server`, `CenterProduct`, `PathPattern`, `Pin` | One center file; an endpoint it offers; one product offering it hosts; the `{pattern: ...}` wrapper for directories; a value or pattern override for one field of an offering. |
| `type CacheSpec`, `CacheCollection` | A storage layout, and a group of products stored under one directory template. |
| `type Dependency` | A named list of the products a processing task needs together, with the order of preference to choose between sources. One YAML file under `dependencies/`. |
| `type Requirement` | One required or optional product in a `Dependency`. `IsRequired` defaults to true. |
| `type Preference` | One slot in a ranking cascade. |
| `type Bundle` | Names requirements that must come from one family: files that agree on every coherence field. |
| `var DefaultCoherence = []string{"AAA", "TTT", "PPP"}` | The family of a bundle that names no fields: analysis center, solution type and project. |
| `func IsPattern(v string) bool` | Reports whether a constraint value is a regex pattern rather than a literal. |
| `type Pos` | Where a named entry was declared: file name and 1-based line. |
| `type Str`, `StrList` | YAML helpers: a scalar that may be quoted or bare and always yields a string; a scalar, sequence or null that always yields a slice. |

## Package template

- **Import path:** `github.com/EarthScope/GNSSomellier-Go/pkg/model/template`
- **Source:** `pkg/model/template`
- **Full reference:** `go doc -all ./pkg/model/template`

Package `template` compiles `{FIELD}`-style path templates once and renders or matches them many times. The compiled form keeps the field boundaries, so `Regex` emits named capture groups and recovering field values from a filename is a plain submatch.

| Name | Description |
|---|---|
| `type Template` | A compiled path template. Immutable and safe for concurrent use. |
| `func Compile(raw string) Template` | Parses `raw` into a `Template`. A template with no placeholders renders to itself. |
| `(Template) Render(b Binder) (string, bool)` | Substitutes every field from `b`. The second value reports whether every field was bound; unbound fields are left as `{FIELD}`. |
| `(Template) Regex(b Binder, pattern func(field string) string) (*regexp.Regexp, error)` | Builds an anchored matcher: bound fields become literals, unbound fields become named capture groups. The name may be followed by one of `CompressionSuffixes`. |
| `(Template) Prefix(b Binder) (prefix string, whole bool)` | The literal text every matching name starts with, and whether that is the whole name. |
| `(Template) Fields() []string` | The field names the template references, in order of first appearance. |
| `(Template) Raw() string` | The original template string. |
| `(Template) IsZero() bool` | Reports whether the template was never compiled from a string. |
| `func Extract(rx *regexp.Regexp, s string) map[string]string` | Pulls field values out of `s` using a regex built by `Regex`. |
| `type Binder` | Resolves field names to concrete values. |
| `type Values map[string]string` | The simplest `Binder`: a plain map. |
| `var CompressionSuffixes = []string{".gz", ".Z", ".bz2", ".zip"}` | The suffixes a file may carry on top of the name its template gives. |
