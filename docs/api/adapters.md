# pkg/adapters API

The adapter packages are where the module touches the outside world: `network` reads from data-center servers, and `provenance` guards the files in the local cache directory.

This page lists what the packages export. The full reference, with every doc comment, is printed by `go doc`.

## Package network

- **Import path:** `github.com/EarthScope/GNSSomellier-Go/pkg/adapters/network`
- **Source:** `pkg/adapters/network`
- **Full reference:** `go doc -all ./pkg/adapters/network`

Package `network` reads files and directory listings from GNSS (Global Navigation Satellite System) data centers and object stores: FTP, FTPS, SFTP, HTTP(S), S3, and directories declared as servers. A program makes one `Manager` and shares it. The Manager is addressed with `catalog.Server` values; servers that name the same protocol and host share one entry. For each it keeps a limiter (at most `Server.MaxConns` operations at once), a health record (a server that repeatedly fails to answer is marked down and skipped), and its successful listings for the life of the Manager. There is no limit across servers.

| Name | Description |
|---|---|
| `type Manager` | Reads from servers and manages every connection to them. Construct one with `New` and `Close` it when done. Safe for concurrent use. |
| `func New(o Options) *Manager` | Constructs a Manager. |
| `(*Manager) List(ctx context.Context, srv catalog.Server, dir, prefix string) ([]Entry, error)` | The entries in `dir` on `srv` whose names start with `prefix`. Identical concurrent listings share one request. |
| `(*Manager) Stat(ctx context.Context, srv catalog.Server, file string) (Entry, error)` | Metadata for `file` on `srv`. |
| `(*Manager) Fetch(ctx context.Context, srv catalog.Server, file string, w io.Writer) (int64, error)` | Copies `file` on `srv` into `w`. A failed transfer is retried, from the start, only when `w` is a `Rewinder`. |
| `(*Manager) Down(srv catalog.Server) bool` | Reports whether `srv` is being skipped because it failed to answer. |
| `(*Manager) AnsweredSince(srv catalog.Server, t time.Time) bool` | Reports whether `srv` has answered at or after `t`. |
| `(*Manager) Stats() []ServerStats` | A snapshot of the activity of every server used so far, sorted by address. |
| `(*Manager) Close() error` | Waits for operations in progress, releases connections, and saves the health record. |
| `type Options` | Configures a Manager; see the table below. |
| `type Entry` | One item in a directory listing: `Name`, `Size`, `IsDir`, `ModTime`. |
| `type Rewinder` | A transfer destination that can be reset to empty (`io.Writer` plus `Rewind() error`). |
| `type ServerStats` | A snapshot of one server's activity: dials, listings, retries, stalls, time spent waiting for the limit, bytes transferred, and whether it is down. |
| `type Credential` | A login for one host: `User` and `Password`, sent as basic authentication, or `Token`, sent as `Authorization: Bearer`. `Token` wins. |
| `type Credentials func(host string) (Credential, bool)` | Finds the login for a host, named without its port. Consulted for every HTTPS request that carries no `Authorization` header, including requests to hosts a server redirects to. Credentials in a server's hostname URL win; plain HTTP requests are never given one. |
| `func Static(m map[string]Credential) Credentials` | Credentials that answer from a map keyed by host. |
| `func Netrc(path string) (Credentials, error)` | Reads a netrc file: `machine` entries, and a `default` entry for every other host. |
| `func DefaultNetrc() (Credentials, error)` | Reads `$NETRC`, else `~/.netrc`. With no such file it returns nil and no error. |

### Options

The zero value of any field selects its default. Connection limits are not here: each server declares its own.

| Field | Default | Description |
|---|---|---|
| `DialTimeout` | 20s | Bounds connecting, TLS and login. |
| `MetaTimeout` | 30s | Bounds one listing or stat. |
| `StallTimeout` | 60s | Ends a transfer that has received nothing for this long. There is no total transfer deadline. |
| `MetaAttempts` | 3 | Total tries per listing or stat, including the first. |
| `TransferAttempts` | 2 | Total tries per transfer, including the first. |
| `BackoffBase`, `BackoffMax` | 500ms, 10s | Shape exponential backoff between attempts. |
| `HealthFile` | `""` | Where servers that failed to answer are remembered between runs. Empty keeps the record in memory for this Manager only. |
| `Credentials` | nil | Logins for HTTPS hosts, such as NASA Earthdata's sign-in host. Nil sends none beyond what server specs carry. `app.New` fills it from `DefaultNetrc` when it is nil. |

### Errors

| Name | Description |
|---|---|
| `ErrNotFound` | A path the server says does not exist. Never retried. |
| `ErrDenied` | A server that refused the credentials it was given, or asked for some: HTTP 401 or 403, FTP 530 on login, an SSH login refused, an SFTP or S3 permission error, or a redirect to another host that answers with a web page (a sign-in form). Never retried, and not held against the server's health. |
| `ErrUnsupported` | A protocol with no backend. |
| `ErrServerDown` | A server that is being skipped because it failed to answer, in a recent run or repeatedly in this one. |
| `ErrClosed` | Use of a Manager after `Close`. |
| `ErrTimeout` | A connection or metadata operation that exceeded its deadline. Not retried. |
| `ErrStalled` | A transfer that made no progress for `Options.StallTimeout`. |

## Package provenance

- **Import path:** `github.com/EarthScope/GNSSomellier-Go/pkg/adapters/provenance`
- **Source:** `pkg/adapters/provenance`
- **Full reference:** `go doc -all ./pkg/adapters/provenance`

Package `provenance` keeps the files in local storage trustworthy. It decides whether a file already there may be used, and it is the only way a new file gets there: staged beside its destination, verified, renamed into place, and recorded in a sidecar. The sidecar is a small JSON file named `<file>_prov.json`. A file with no sidecar is usable; a file whose sidecar records another hash, or that does not match the checksum its center declares, is evicted (removed along with its sidecar).

| Name | Description |
|---|---|
| `func Check(path, checksum string) (State, error)` | Decides whether the file at `path` may be used. A declared checksum (`"sha256:<hex>"`) outranks the sidecar. |
| `type State` | What `Check` found at a path: `Absent` (no file), `Kept` (there and usable) or `Evicted` (could not be trusted, and removed). |
| `func Stage(dest string) (*Staged, error)` | Starts a file that will be committed to `dest`, creating `dest`'s directory if needed. |
| `type Staged` | A file being written beside its destination. Nothing is visible at the destination until `Commit` succeeds. |
| `(*Staged) Write(p []byte) (int, error)` | Appends to the staged file and adds the bytes to its hash. |
| `(*Staged) Rewind() error` | Empties the staged file and resets its hash, so a retried transfer starts over. |
| `(*Staged) Commit(size int64, checksum string, rec Record) (int64, error)` | Verifies the staged file, renames it to its destination and records `rec` in its sidecar. The hash comes from the bytes as they were written; the file is not read again. |
| `(*Staged) Discard()` | Removes the staged file. Safe to defer; after a successful `Commit` there is nothing left to remove. |
| `func Expand(archive, plain string, rec Record) error` | Gunzips `archive` into `plain`, records `rec` beside `plain`, and removes the archive and its sidecar. The expansion is staged. |
| `type Record` | What a sidecar says about where a file came from: `Product` and `URL`. |
| `func IsSidecar(name string) bool` | Reports whether `name` is a provenance record rather than a product. |
| `func Recorded(path string) (hash string, size int64, ok bool)` | The hash (`"sha256:<hex>"`) and size the sidecar beside `path` records, without reading the file. `ok` is false with no sidecar or no hash in it; `size` is -1 when it records none. |
| `const SidecarSuffix = "_prov.json"` | Appended to a file's name to name its sidecar. |
