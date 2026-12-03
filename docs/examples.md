# Examples

Seven worked examples covering the most common workflows. Each one is a
complete program in the `examples/` directory, runnable from the repository
root with `go run ./examples/<name>`. Nothing needs to be installed first
beyond the Go toolchain; the first run downloads the Go modules this module
imports.

All seven use the same day, 15 January 2025 (day of year 015, GPS week 2349),
and start the same way: `defaults.App(app.Options{...})` returns an `App`, the
entry point of the library, built over the product and data-center
specifications that ship inside the module. The code blocks below are the
example files as they are in the repository, without the leading comment.

The examples contact real data centers, so they need network access. The
output shown was captured from real runs, with the temporary directory
shortened to `<tmp>`; file names and servers will differ for another date.

| Example | Network | Writes files |
|---|---|---|
| [`search`](#1-finding-a-product-for-a-day) | CDDIS | no |
| [`plan`](#2-seeing-where-a-query-would-look) | none | no |
| [`download`](#3-downloading-into-a-local-cache) | CDDIS | temporary directory |
| [`dependency`](#4-resolving-a-built-in-dependency) | JPL | temporary directory |
| [`bundle`](#5-products-that-must-come-from-one-analysis-center) | every center that has the products | no |
| [`custom-dependency`](#6-resolving-your-own-dependency-file) | every center that offers IGS final orbits and clocks (BKG, CDDIS, IGS, KASI) | no |
| [`shared-cache`](#7-two-programs-sharing-one-cache-directory) | JPL | temporary directory, or one you name |

---

## 1. Finding a product for a day

**Goal:** Find the final orbit file from one analysis center for one day and
print where it is.

A *product* is a kind of file, named by its catalog ID (`ORBIT`). An
*analysis center* computes products (CODE, `COD`); a *data center* hosts them
(`CDDIS`). `Where` is a hard filter: a file must have one of the given values.
`FromHostSources` limits which data centers are asked. Parameters and values
may be given by their code in the filename (`TTT`, `FIN`) or by the readable
name declared in `pkg/defaults/specs/query/query_spec.yaml` (`prodquality`,
`FINAL`).

```go
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
)

func main() {
	// An App knows every product and every data center. Close it when done.
	a, err := defaults.App(app.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// Ask for CODE's final orbit for that day, from the CDDIS data center.
	// Remove Sources to ask every center that has orbits (slower).
	report, err := a.Query().
		ForProduct("ORBIT").
		On(day).
		Where("prodquality", "FINAL").
		Where("analysiscenter", "COD").
		FromHostSources("CDDIS").
		Search(context.Background())
	if err != nil {
		log.Fatal(err)
	}

	for _, file := range report.Results {
		fmt.Println(file.Filename)
		fmt.Println("  at", file.URI())
	}
	fmt.Println(len(report.Results), "file(s) found")
}
```

Run it:

```bash
go run ./examples/search
```

Output:

```text
COD0OPSFIN_20250150000_01D_05M_ORB.SP3.gz
  at ftps://gdc.cddis.eosdis.nasa.gov/gnss/products/2349/COD0OPSFIN_20250150000_01D_05M_ORB.SP3.gz
1 file(s) found
```

`Search` returns a `search.Report`. Its `Results` are the files found, best
first; each is a `search.Result` with the `Filename`, the `Source` it was
found at, and a `URI()`. Nothing is downloaded: `app.Options{}` has no
`BaseDir`, which means search only.

---

## 2. Seeing where a query would look

**Goal:** Print the directories and filename prefixes a query would search,
without contacting any server.

Useful when a search finds nothing and you want to know why, or before
committing to a long run. `Targets` plans the query: each target is one
directory on one server, and the start of the filename to look for there. The
more parameters the query pins, the longer that known start is. A parameter
with no readable name is given by its code: `PPP` is the project, `SMP` the
sampling interval, `V` the version digit.

```go
package main

import (
	"fmt"
	"log"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
)

func main() {
	a, err := defaults.App(app.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// Targets plans the query. Each target is one directory on one server,
	// and the start of the filename to look for there. The more the query
	// pins down, the longer that known start is. Names without a readable form use
	// the field's code: PPP is the project, SMP the sampling, V the version.
	targets, err := a.Query().
		ForProduct("ORBIT").
		On(day).
		Where("prodquality", "FINAL").
		Where("analysiscenter", "COD").
		Where("PPP", "OPS").
		Where("SMP", "05M").
		Where("V", "0").
		Targets()
	if err != nil {
		log.Fatal(err)
	}

	for _, t := range targets {
		fmt.Printf("%-6s %s/%s\n", t.Source, t.Server.URL(), t.Dir)
		fmt.Printf("       files starting %s\n", t.Prefix)
	}
	fmt.Println(len(targets), "place(s) to look")
}
```

Run it:

```bash
go run ./examples/plan
```

Output:

```text
CDDIS  ftps://gdc.cddis.eosdis.nasa.gov/gnss/products/2349/
       files starting COD0OPSFIN_20250150000_
COD    s3://aiub/CODE/2025/
       files starting COD0OPSFIN_20250150000_
KASI   ftp://nfs.kasi.re.kr/gnss/products/2349/
       files starting COD0OPSFIN_20250150000_
3 place(s) to look
```

Three data centers offer CODE's final orbit, each in its own directory
layout and over its own protocol. With `BaseDir` set, the local cache
directory would be listed as well, ahead of the servers.

---

## 3. Downloading into a local cache

**Goal:** Fetch one small file into a directory, then run the same query
again and find the file there.

`Options.BaseDir` is the *local cache*: a directory on disk where downloads
are stored and where every search looks before asking a server. The example
uses a temporary directory and removes it on exit; a real program would pass
a directory it keeps, such as `/data/gnss`.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
)

func main() {
	// BaseDir is the local cache: downloads go there, and searches look
	// there first. This example uses a temporary directory.
	cache, err := os.MkdirTemp("", "gnssommelier-example-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(cache)

	a, err := defaults.App(app.Options{BaseDir: cache})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	ctx := context.Background()
	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// Wuhan's final Earth-rotation file: a small one.
	query := a.Query().
		ForProduct("ERP").
		On(day).
		Where("prodquality", "FINAL").
		Where("analysiscenter", "WUM").
		FromHostSources("CDDIS")

	// Download fetches what the query finds.
	outcomes, _, err := query.Download(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for _, o := range outcomes {
		fmt.Println(o.Status, o.Path)
	}

	// The same query again finds the file in the cache. No server is asked.
	report, err := query.Search(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for _, file := range report.Results {
		fmt.Println("found in the cache:", file.Local())
	}
}
```

Run it:

```bash
go run ./examples/download
```

Output:

```text
downloaded <tmp>/gnssommelier-example-3784758885/2025/015/products/WUM0MGXFIN_20250150000_01D_01D_ERP.ERP
found in the cache: true
```

`Download` returns one `fetch.Outcome` per file, with a `Status`
(`downloaded`, `cached`, `evicted`, `skipped` or `failed`) and the `Path` the
file was stored at, and beside them the `search.Report` of the search it ran.
A query is a value, so the same `query` is run a second time with `Search`;
`file.Local()` reports that the result came from the cache directory.

---

## 4. Resolving a built-in dependency

**Goal:** Get every file a processing run needs for one day with one call,
and read each file's path by product name.

A *dependency* is a named list of products that are needed together, written
as a YAML file. Five are built in, under `pkg/defaults/specs/dependencies/`,
and `defaults.App` adds them for you. `gipsyx-final` lists the six JPL files
a GipsyX run needs. *Resolving* a dependency for a date looks for each
product in the cache directory first, then on the servers, and downloads what
is missing.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
)

func main() {
	cache, err := os.MkdirTemp("", "gnssommelier-example-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(cache)

	a, err := defaults.App(app.Options{BaseDir: cache})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// "gipsyx-final" is built in: the six JPL files a GipsyX run needs.
	result, err := a.Dependency("gipsyx-final").On(day).Resolve(context.Background(), resolve.Options{})
	if err != nil {
		log.Fatal(err) // a required product could not be found or downloaded
	}

	// One line per product: what happened, and where the file is.
	for _, item := range result.Items {
		fmt.Printf("%-8s %-14s %s\n", item.Status, item.Requirement.Product, item.Path)
	}

	// Ask for one product's path by name.
	orbits, _ := result.Path("JPL_GNSS_POS")
	fmt.Println("satellite positions:", orbits)
}
```

Run it:

```bash
go run ./examples/dependency
```

Output:

```text
fetched  JPL_GNSS_META  <tmp>/gnssommelier-example-3532712682/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.meta.gz
fetched  JPL_GNSS_EO    <tmp>/gnssommelier-example-3532712682/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.eo.gz
fetched  JPL_GNSS_PCM   <tmp>/gnssommelier-example-3532712682/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.pcm.gz
fetched  JPL_GNSS_POS   <tmp>/gnssommelier-example-3532712682/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.pos.gz
fetched  JPL_GNSS_TDP   <tmp>/gnssommelier-example-3532712682/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.tdp.gz
fetched  JPL_GNSS_WLPB  <tmp>/gnssommelier-example-3532712682/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.wlpb.gz
satellite positions: <tmp>/gnssommelier-example-3532712682/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.pos.gz
```

`Resolve` returns a `resolve.Result` with one `Item` per requirement, in the
dependency's order. The `Status` of an item is one of:

| Status | Meaning |
|---|---|
| `local` | The file was already in the cache directory. |
| `fetched` | The file was downloaded. |
| `remote` | Found on a server and not downloaded, because the run was a dry run. |
| `missing` | No source has the file, or, with `LocalOnly`, it is not in the cache directory. |
| `unreachable` | Not found, and some sources could not be asked. |
| `failed` | Found, but could not be searched for or downloaded. |

The error from `Resolve` is not nil when a required product is not satisfied.
`result.Path("JPL_GNSS_POS")` returns the local path of one product by name.

---

## 5. Products that must come from one analysis center

**Goal:** Resolve a dependency whose precise products must all come from the
same analysis center and solution, and print which one was chosen.

Orbit, clock, Earth-rotation, bias and attitude files from different centers
are not consistent with each other, and mixing them gives wrong results. A
dependency says so with a *bundle*: a list of member products and the
*coherence* fields they must agree on. The built-in `pride-pppar-final`
dependency declares one bundle, `precise-products`, with members `ORBIT`,
`CLOCK`, `ERP`, `BIA` and `ATTOBX` and coherence fields `AAA`, `TTT` and
`PPP` (analysis center, solution quality, project). One assignment of values
to those fields is a *family*, and a bundle resolves to exactly one family.
The dependency prefers `WUM`, then `COD`, `GFZ`, `ESA`, and constrains each
of the five precise products to `FIN` solutions (`TTT: FIN`).

This example is a dry run (`resolve.Options{DryRun: true}`): it reports where
each file would come from and downloads nothing. A resolution is not limited
to named data centers, so every center that offers one of the products is
asked.

```go
package main

import (
	"context"
	"fmt"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
)

func main() {
	a, err := defaults.App(app.Options{})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer a.Close()

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// "pride-pppar-final" bundles orbit, clock, ERP, bias and attitude files:
	// mixing them from different centers would give wrong results.
	result, err := a.Dependency("pride-pppar-final").On(day).Resolve(context.Background(), resolve.Options{DryRun: true})

	for _, item := range result.Items {
		where := item.URI()
		if item.Err != nil {
			where = item.Err.Error() // why it was not found
		}
		fmt.Printf("%-11s %-10s %s\n", item.Status, item.Requirement.Product, where)
	}

	// The family is what the bundled products share, for example COD/FIN/MGX.
	for _, bundle := range result.Bundles {
		fmt.Printf("bundle %s came from %s\n", bundle.Name, bundle.Family)
	}

	// err is not nil when a required product is missing. The result still
	// says what happened to each one.
	if err != nil {
		fmt.Println("not complete: a required product was not found")
	}
}
```

Run it:

```bash
go run ./examples/bundle
```

It prints one line for each of the dependency's nine requirements, in the
file's order: `ORBIT`, `CLOCK`, `ERP`, `BIA`, `ATTOBX`, `ATTATX`,
`RNX3_BRDC`, `LEAP_SEC` and `SAT_PARAMS`. Each line has the item's status,
the product, and where the file was found. In a dry run a found file has the
status `remote` and the line ends with its URI on a server; for an item that
was not found, the line ends with the item's error instead. After the items
comes one line for the bundle:

```text
bundle precise-products came from <family>
```

where `<family>` is the chosen values of `AAA`, `TTT` and `PPP` joined by
slashes, in the form `COD/FIN/MGX`. The five bundle members all come from
that family. When no family has every required member, `Family` is the zero
`resolve.Family` and prints as an empty string. If a required product is
missing, the program also prints `not complete: a required product was not
found`; the result still holds an item for every requirement, which is why
this example prints before it checks the error.

---

## 6. Resolving your own dependency file

**Goal:** Write a list of products in a YAML file, load it, and resolve it by
name like a built-in one.

The file, `examples/custom-dependency/my-products.yaml`, asks for the IGS
combined final orbit and clock. Each entry names a product (`spec`) and the
constraints a file must meet, using the same parameter names and values a
query's `Where` accepts.

```yaml
# A dependency is a named list of products that are needed together.
# This one asks for the IGS combined final orbit and clock.
name: my-products
description: IGS combined final orbit and clock for one day.
package: EXAMPLE
task: EXAMPLE

dependencies:
  - spec: ORBIT
    constraints: {analysiscenter: IGS, prodquality: FINAL}
  - spec: CLOCK
    constraints: {analysiscenter: IGS, prodquality: FINAL}
```

`specifications.LoadDependency` reads the file and `App.AddDependency` keeps
it in the App under its `name`. Adding a second dependency with the same name
is an error. The path is relative, so run the example from the repository
root.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
)

func main() {
	a, err := defaults.App(app.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	// Load the dependency, then tell the App about it.
	dependency, err := specifications.LoadDependency("examples/custom-dependency/my-products.yaml")
	if err != nil {
		log.Fatal(err)
	}
	if err := a.AddDependency(dependency); err != nil {
		log.Fatal(err)
	}

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// From here it is used by name, like a built-in one. DryRun reports where
	// each file is without downloading it.
	result, err := a.Dependency("my-products").On(day).Resolve(context.Background(), resolve.Options{DryRun: true})
	if err != nil {
		log.Fatal(err)
	}
	for _, item := range result.Items {
		fmt.Printf("%-8s %-6s %s\n", item.Status, item.Requirement.Product, item.URI())
	}
}
```

Run it:

```bash
go run ./examples/custom-dependency
```

It prints one line per requirement: the status, the product, and the URI the
file was found at. Which data center's copy is taken depends on which servers
answer. When both files are taken from CDDIS, the output is:

```text
remote   ORBIT  ftps://gdc.cddis.eosdis.nasa.gov/gnss/products/2349/IGS0OPSFIN_20250150000_01D_15M_ORB.SP3.gz
remote   CLOCK  ftps://gdc.cddis.eosdis.nasa.gov/gnss/products/2349/IGS0OPSFIN_20250150000_01D_05M_CLK.CLK.gz
```

Both files were found and, because this is a dry run, left where they are.
Remove `DryRun` and give the App a `BaseDir` to download them.

---

## 7. Two programs sharing one cache directory

**Goal:** Have one program download a dependency into a directory and a
second program find the same files there without contacting any server.

This pattern suits a pipeline where several workers share a file system: two
containers that mount the same volume, for example. The first task ("fetch") makes
the dependency complete in the directory. The second ("use") opens its own
`App` on the same directory and resolves the same dependency with
`resolve.Options{LocalOnly: true}`, which looks only in the cache. Nothing is
passed between the two except the dependency's name and the date: there is no
lockfile or manifest for the dependency, and the files in the directory are the
whole record of what has been done. (Each downloaded file does get a small
sidecar beside it, `<file>_prov.json`, which records where it came from and is
used to check the file before it is reused.)

The cache is a local directory. It may be a mounted network file system, but
it is not an object-store location.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
)

const dependency = "gipsyx-final"

var day = time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

func main() {
	if len(os.Args) == 3 {
		role, dir := os.Args[1], os.Args[2]
		switch role {
		case "fetch":
			fetch(dir)
		case "use":
			use(dir)
		default:
			log.Fatalf("unknown role %q: want fetch or use", role)
		}
		return
	}

	// No arguments: run both tasks, one after the other.
	dir, err := os.MkdirTemp("", "gnssommelier-shared-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	fetch(dir)
	use(dir)
}

// fetch is the first task: it makes the dependency complete in dir.
func fetch(dir string) {
	a, err := defaults.App(app.Options{BaseDir: dir})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	result, err := a.Dependency(dependency).On(day).Resolve(context.Background(), resolve.Options{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("fetch: the files are in", dir)
	for _, item := range result.Items {
		fmt.Printf("  %-8s %s\n", item.Status, item.Requirement.Product)
	}
}

// use is the second task: it has its own App on the same directory, and only
// looks there. LocalOnly means no server is contacted.
func use(dir string) {
	a, err := defaults.App(app.Options{BaseDir: dir})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	result, err := a.Dependency(dependency).On(day).Resolve(context.Background(), resolve.Options{LocalOnly: true})
	if err != nil {
		// Some file is not there yet. The result says which.
		fmt.Println("use: the set is not complete yet; run fetch first, or try again later")
		for _, item := range result.Items {
			fmt.Printf("  %-8s %s\n", item.Status, item.Requirement.Product)
		}
		os.Exit(1)
	}
	fmt.Println("use: found every file without asking a server")
	for _, item := range result.Items {
		fmt.Printf("  %-14s %s\n", item.Requirement.Product, item.Path)
	}
}
```

Run both tasks in one process, in a temporary directory:

```bash
go run ./examples/shared-cache
```

Or run them as two processes on a directory you name:

```bash
go run ./examples/shared-cache fetch /data/gnss   # the first task
go run ./examples/shared-cache use /data/gnss     # the second task
```

Output of the run with no arguments:

```text
fetch: the files are in <tmp>/gnssommelier-shared-3476650692
  fetched  JPL_GNSS_META
  fetched  JPL_GNSS_EO
  fetched  JPL_GNSS_PCM
  fetched  JPL_GNSS_POS
  fetched  JPL_GNSS_TDP
  fetched  JPL_GNSS_WLPB
use: found every file without asking a server
  JPL_GNSS_META  <tmp>/gnssommelier-shared-3476650692/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.meta.gz
  JPL_GNSS_EO    <tmp>/gnssommelier-shared-3476650692/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.eo.gz
  JPL_GNSS_PCM   <tmp>/gnssommelier-shared-3476650692/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.pcm.gz
  JPL_GNSS_POS   <tmp>/gnssommelier-shared-3476650692/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.pos.gz
  JPL_GNSS_TDP   <tmp>/gnssommelier-shared-3476650692/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.tdp.gz
  JPL_GNSS_WLPB  <tmp>/gnssommelier-shared-3476650692/GIPSYX_GNSS_Products/FIN/2025/2025-01-15.wlpb.gz
```

If "use" runs on a directory that "fetch" has not filled, it reports what is
not there and exits with status 1:

```text
use: the set is not complete yet; run fetch first, or try again later
  missing  JPL_GNSS_META
  missing  JPL_GNSS_EO
  missing  JPL_GNSS_PCM
  missing  JPL_GNSS_POS
  missing  JPL_GNSS_TDP
  missing  JPL_GNSS_WLPB
```

Two things to know:

- The tasks do not lock the directory. If two "fetch" tasks run at once, both
  may download the same file. That is wasteful but safe: a file is written
  under a temporary name and renamed when it is whole, so a reader never sees
  half a file.
- "use" may run before "fetch" has finished. It then reports that the set is
  not complete, and should be run again later.

---

## Running the examples

Run any example from the repository root:

```bash
go run ./examples/<name>
```

| Example | Source | Description |
|---|---|---|
| `search` | `examples/search/main.go` | Find a product for a day and print where it is |
| `plan` | `examples/plan/main.go` | Where a query would look, without contacting any server |
| `download` | `examples/download/main.go` | Search, download into a cache directory, find it there |
| `dependency` | `examples/dependency/main.go` | Resolve a built-in dependency and read paths by product name |
| `bundle` | `examples/bundle/main.go` | Bundled products from one analysis center, as a dry run |
| `custom-dependency` | `examples/custom-dependency/main.go` | Load a dependency from a YAML file and resolve it |
| `shared-cache` | `examples/shared-cache/main.go` | Two programs on one directory: one downloads, one reads |

The examples write only to a temporary directory, which they remove on exit,
unless `shared-cache` is given a path.
