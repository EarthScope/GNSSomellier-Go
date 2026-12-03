# Installation

## Requirements

- Go 1.26 or later. `go.mod` declares `go 1.26.0` and names `go1.26.11` as
  its toolchain. With Go's default toolchain setting (`GOTOOLCHAIN=auto`), a
  `go` command older than that which supports toolchain switching (Go 1.21
  or later) downloads and runs `go1.26.11` by itself.
- Network access to the Go module proxy (or a populated module cache) the
  first time you build, to download the dependencies listed in `go.mod`.

Nothing else is needed. The module is a library: there is no command-line
tool to install, no user config file, and no external binary to put on
`$PATH`. The YAML specifications for products, centers, formats and the local
cache layout are in `pkg/defaults/specs/` and are embedded in any program
that imports `pkg/defaults`, so there are no data files to install either.

## Development install (clone the repository)

Clone the repository and build everything in one step:

```bash
git clone https://github.com/EarthScope/GNSSomellier-Go.git
cd GNSSomellier-Go
go build ./...
```

`go build ./...` downloads the dependencies and compiles every package under
`pkg/` and every program under `examples/`. It leaves no binaries behind; it
only checks that everything compiles.

## Using the module in your own program

Inside your own module, add this one as a dependency:

```bash
go get github.com/EarthScope/GNSSomellier-Go
```

No release is tagged, so `go get` takes the newest commit on the
repository's default branch. To build against another commit or branch, add
`@` and its name to the module path.

Then import the packages you need. Most programs need only two:

```go
import (
	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
)
```

| Package | What it is |
|---|---|
| `pkg/defaults` | The quick way in: the built-in specifications compiled into a catalog, and an `App` over them. |
| `pkg/app` | The entry point: `App`, and the fluent `Query` and `Resolution` builders. |
| `pkg/model/...` | The domain: templates, specification types, the catalog compiler and the query planner. No network I/O. |
| `pkg/adapters/...` | Talking to servers (`network`) and per-file provenance records (`provenance`). |
| `pkg/services/...` | Searching (`search`), downloading (`fetch`) and making a set of products complete for a date (`resolve`). |

The packages below `pkg/app` are usable without `App`. See
[docs/package-graph.md](docs/package-graph.md) for how they depend on each
other.

## Dependencies

The direct dependencies, from `go.mod`:

| Module | Used for |
|---|---|
| `gopkg.in/yaml.v3` | decoding specifications |
| `github.com/jlaffaye/ftp` | FTP and FTPS |
| `github.com/pkg/sftp`, `golang.org/x/crypto` | SFTP |
| `github.com/jackc/puddle/v2` | the FTP and SFTP connection pool |
| `github.com/failsafe-go/failsafe-go` | retry with backoff |
| `golang.org/x/net` | parsing HTTP index pages |
| `golang.org/x/sync` | concurrency limits and groups of goroutines |
| `gocloud.dev` | reading from S3 buckets |
| `go.uber.org/goleak` | tests only: checks that no goroutine is left running |

## Running tests

```bash
# Static checks, then every test
go vet ./...
go test ./...

# The same tests with the race detector
go test -race ./...
```

These tests contact no server. The tests in `pkg/model/catalog` compile the
real bundled specifications, so a spec change that breaks compilation fails
them.

The tests that talk to real data centers are skipped unless
`GNSSOMMELIER_LIVE` is set. They list directories and download files, and
change nothing on the servers:

```bash
GNSSOMMELIER_LIVE=1 go test -run TestLive -v ./pkg/adapters/network/
```

## Running the examples

Seven short programs are in `examples/`. Run one from the repository root:

```bash
go run ./examples/plan
```

| Example | Shows | Network |
|---|---|---|
| `plan` | Where a query would look. | none |
| `search` | Find a product for a day and print where it is. | yes |
| `download` | Fetch a product into a cache directory, then find it there. | yes |
| `dependency` | Resolve a built-in set of products and read a path by product name. | yes |
| `bundle` | Products that must come from one analysis center, and which one was chosen. | yes |
| `custom-dependency` | Load your own list of products from a YAML file and resolve it. | yes |
| `shared-cache` | Two programs on one cache directory: one downloads, the other finds the files with no network. | yes |

`custom-dependency` reads `examples/custom-dependency/my-products.yaml` by a
relative path, so it must be run from the repository root. `bundle` and
`custom-dependency` are dry runs: they report where each file would come from
and download nothing. `download`, `dependency` and `shared-cache` (when run
with no arguments) download into a temporary directory that they create and
remove. See [docs/examples.md](docs/examples.md) for a walk through each
one.

The development scripts in `dev/` are single files marked `//go:build ignore`,
so `go build ./...` skips them. Run one by file name, also from the
repository root:

```bash
go run dev/pride_dependency.go -name pride-pppar-final -date 2025-01-15
go run dev/gipsyx_dependency.go -cache /data/gnss
```

There are two, and both contact data centers. `pride_dependency.go` is a dry
run that prints where each product would come from. `gipsyx_dependency.go`
downloads into the directory named by `-cache`, which must already exist.

## Verifying the install

Save this as `main.go` in a module that requires
`github.com/EarthScope/GNSSomellier-Go`, and run it with `go run .`. It
contacts no server.

```go
package main

import (
	"fmt"
	"log"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
)

func main() {
	a, err := defaults.App(app.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	cat := a.Catalog()
	fmt.Println(len(cat.Products()), "products:", cat.Products())

	fmt.Print(len(cat.Centers()), " centers:")
	for _, c := range cat.Centers() {
		fmt.Print(" ", c.ID())
	}
	fmt.Println()

	fmt.Println("dependencies:", a.Dependencies())
}
```

With the bundled specifications it prints the loaded products, centers and
built-in dependencies. Today that is:

```text
27 products: [ATTATX ATTOBX BIA CLOCK ERP IONEX JPL_GNSS_DONE JPL_GNSS_EO JPL_GNSS_META JPL_GNSS_PCM JPL_GNSS_POS JPL_GNSS_TDP JPL_GNSS_WLPB LEAP_SEC LEO_L1B ORBIT OROGRAPHY OROGRAPHY_1X1 OROGRAPHY_5X5 RINEX_MET RINEX_NAV RINEX_OBS RNX3_BRDC SAT_PARAMS SINEX TROP VMF]
16 centers: BKG CAS CDDIS COD ESA EUREF GFZ GRGS IGS JPL KASI NGII NRCan TUG VMF WUM
dependencies: [gipsyx-final gipsyx-rapid pride-pppar pride-pppar-final pride-pppar-realtime]
```

If the environment variable `GNSSOMMELIER_SPECS` is set, `defaults.App`
loads the specifications from that directory instead of the bundled ones and
adds no dependencies, so the output differs.

`app.Options{}` leaves `BaseDir` empty, so this App can search but not
download. To download, name a local cache directory:
`app.Options{BaseDir: "/data/gnss"}`.

If you cloned the repository, `go run ./examples/plan` is an equivalent
check that needs no file of your own: it prints the places a query would look
and ends with a count such as `3 place(s) to look`.
