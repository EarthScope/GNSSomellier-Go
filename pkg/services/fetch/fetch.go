// Package fetch downloads products a search found into a local directory.
//
// Two correctness changes from the Python download path are worth stating,
// because both are silent-corruption risks rather than style preferences:
//
//   - Downloads land in a temporary file and are renamed into place only after
//     size and checksum verification. The Python code streams straight to the
//     destination, so an interrupted transfer leaves a short file at the real
//     path; the next run's validation may catch it, but any concurrent reader
//     in between sees a truncated product as a satisfied dependency.
//   - Decompression is likewise staged. Python decompresses in place and
//     unlinks the source, so a crash mid-decompress can leave neither a valid
//     archive nor a valid product.
//
// Where a file goes is the layouts' answer (catalog.Home), and whether a file
// already there may be used, and how a new one is put in place, is
// provenance's. Fetch decides what to download and how much to stage at once.
//
// Concurrency is bounded by the resource that is actually scarce here: staging
// disk. Each transfer reserves its expected size from a weighted semaphore
// before it starts, so on Fargate's fixed ephemeral storage no combination of
// concurrent dates and products can run the disk out. Network concurrency is the
// transport's job. Concurrent requests for the same destination file are
// collapsed into one transfer, and a file fetched once is not fetched again for
// the life of the Fetcher.
//
// Example. Download the best file a search found:
//
//	fetcher := fetch.New(net, cat.Layouts(), 0) // 0: the default staging limit
//	out := fetcher.One(ctx, report.Results[0], "/data/gnss")
//	if !out.OK() {
//		return out.Err
//	}
//	fmt.Println(out.Status, out.Path) // downloaded /data/gnss/2025/015/products/...
package fetch

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"

	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/network"
	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/provenance"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"
)

// Status describes what a fetch did.
type Status string

const (
	// Cached means a valid copy was already in the local directory.
	Cached Status = "cached"
	// Downloaded means the file was transferred.
	Downloaded Status = "downloaded"
	// Evicted means a corrupt cached copy was replaced.
	Evicted Status = "evicted"
	// Skipped means the source declined to serve a usable file.
	Skipped Status = "skipped"
	// Failed means the transfer did not produce a verified file.
	Failed Status = "failed"
)

// Outcome reports the result of one fetch.
type Outcome struct {
	// Result is the file that was asked for.
	Result search.Result
	// Status says what the fetch did: Downloaded, Cached, Evicted, Skipped or
	// Failed.
	Status Status
	// Path is the file in the local directory, set unless Status is Failed or
	// Skipped.
	Path string
	// Bytes transferred; zero for a cache hit.
	Bytes int64
	// Decompressed reports that a .gz source was expanded.
	Decompressed bool
	// Err explains a Failed or Skipped outcome.
	Err error
}

// OK reports whether the outcome left a usable file in the local directory.
func (o Outcome) OK() bool {
	return o.Status == Cached || o.Status == Downloaded || o.Status == Evicted
}

// DefaultStagingBytes bounds the total size of transfers staged at once.
const DefaultStagingBytes int64 = 2 << 30

// unknownSize is reserved for a transfer whose size the server would not
// report. It is a guess sized to the larger products (bias and clock files run
// to tens of megabytes).
const unknownSize int64 = 64 << 20

// Fetcher downloads into a local directory given with each call, laid out as
// the catalog's layouts declare.
type Fetcher struct {
	net     *network.Manager
	layouts catalog.Layouts

	staging    *semaphore.Weighted
	maxStaging int64
	// busy holds one lock per destination file being fetched, a
	// chan struct{} of capacity one, by path.
	busy sync.Map
}

// New returns a Fetcher that downloads through net, into the directories
// layouts give each product, staging at most stagingBytes at once. Zero selects DefaultStagingBytes.
func New(net *network.Manager, layouts catalog.Layouts, stagingBytes int64) *Fetcher {
	if stagingBytes <= 0 {
		stagingBytes = DefaultStagingBytes
	}
	return &Fetcher{
		net:        net,
		layouts:    layouts,
		staging:    semaphore.NewWeighted(stagingBytes),
		maxStaging: stagingBytes,
	}
}

// All fetches every result into dir, concurrently, preserving
// input order in the returned outcomes. Each goroutine writes only its own
// index, so no lock is needed.
func (f *Fetcher) All(ctx context.Context, rs []search.Result, dir string) ([]Outcome, error) {
	out := make([]Outcome, len(rs))
	var g errgroup.Group
	for i := range rs {
		g.Go(func() error {
			out[i] = f.One(ctx, rs[i], dir)
			return nil
		})
	}
	_ = g.Wait()
	if err := ctx.Err(); err != nil {
		return out, context.Cause(ctx)
	}
	return out, nil
}

// One fetches a single result into the local directory dir, in the
// subdirectory the layouts store its product in.
//
// Calls that resolve to the same destination file take turns. The first
// downloads it; each one after finds it on disk, verifies it and reports
// Cached with no bytes, so a file is transferred once and totals are not
// double counted. If the first fails, the next tries the download itself.
func (f *Fetcher) One(ctx context.Context, r search.Result, dir string) Outcome {
	if dir == "" {
		return Outcome{Result: r, Status: Failed, Err: errors.New("fetch: no local directory to download into")}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return Outcome{Result: r, Status: Failed, Err: err}
	}
	// A file found in dir itself is already where it belongs.
	if r.Local() && r.Server.Base == dir {
		return Outcome{Result: r, Status: Cached, Path: r.LocalPath()}
	}
	home, ok := f.layouts.Home(r.Product)
	if !ok {
		return Outcome{Result: r, Status: Failed, Err: fmt.Errorf("fetch: no layout stores %s locally", r.Product)}
	}
	sub := filepath.Join(dir, filepath.FromSlash(home.Dir(template.Values(r.Values))))
	dest := filepath.Join(sub, r.Filename)
	unlock, err := f.lock(ctx, dest)
	if err != nil {
		return Outcome{Result: r, Status: Failed, Err: err}
	}
	defer unlock()
	return f.fetch(ctx, r, dest, filepath.Join(sub, home.Stored(r.Filename)))
}

// lock waits for the destination file to be free and returns the func that
// frees it again. It gives up when ctx ends.
func (f *Fetcher) lock(ctx context.Context, dest string) (unlock func(), err error) {
	v, _ := f.busy.LoadOrStore(dest, make(chan struct{}, 1))
	held := v.(chan struct{})
	select {
	case held <- struct{}{}:
		return func() { <-held }, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

// fetch downloads r to dest, unless a usable copy is already there. stored is
// the file the layout keeps: dest itself, or dest expanded when dest is a
// .gz the layout does not keep compressed.
func (f *Fetcher) fetch(ctx context.Context, r search.Result, dest, stored string) Outcome {
	expand := stored != dest
	rec := provenance.Record{Product: r.Product, URL: r.URI()}

	// A .gz already expanded is the file wanted. Its checksum, if the center
	// declares one, describes the archive, so only its sidecar is checked.
	status := Downloaded
	if expand {
		switch st, _ := provenance.Check(stored, ""); st {
		case provenance.Kept:
			return Outcome{Result: r, Status: Cached, Path: stored, Decompressed: true}
		case provenance.Evicted:
			status = Evicted
		}
	}
	// A copy already at dest is used when nothing contradicts it, and
	// evicted when something does. A file that cannot be checked is fetched
	// again.
	switch st, _ := provenance.Check(dest, r.Checksum); st {
	case provenance.Kept:
		if !expand {
			return Outcome{Result: r, Status: Cached, Path: dest}
		}
		// A kept archive the layout wants expanded: expand it now.
		if err := provenance.Expand(dest, stored, rec); err != nil {
			return Outcome{Result: r, Status: Cached, Path: dest, Err: err}
		}
		return Outcome{Result: r, Status: Cached, Path: stored, Decompressed: true}
	case provenance.Evicted:
		status = Evicted
	}

	// A zero-byte remote file is a partial upload at the center. Downloading it
	// would cache an empty product that later runs treat as satisfied.
	var want int64 = -1
	if info, err := f.net.Stat(ctx, r.Server, r.Path()); err == nil {
		want = info.Size
		if want == 0 {
			return Outcome{Result: r, Status: Skipped,
				Err: fmt.Errorf("%s: remote file is empty", r.Path())}
		}
	}

	// Reserve staging space for the transfer (and any decompression of it)
	// before starting, so concurrent fetches cannot exhaust the disk.
	weight := want
	if weight <= 0 {
		weight = unknownSize
	}
	weight = min(weight, f.maxStaging)
	if err := f.staging.Acquire(ctx, weight); err != nil {
		return Outcome{Result: r, Status: Failed, Err: context.Cause(ctx)}
	}
	defer f.staging.Release(weight)

	n, err := f.download(ctx, r, dest, want, rec)
	if err != nil {
		return Outcome{Result: r, Status: Failed, Err: err}
	}
	if expand {
		if err := provenance.Expand(dest, stored, rec); err != nil {
			// The verified archive is still on disk and usable; report the
			// failure without discarding a good download.
			return Outcome{Result: r, Status: status, Path: dest, Bytes: n, Err: err}
		}
		return Outcome{Result: r, Status: status, Path: stored, Bytes: n, Decompressed: true}
	}
	return Outcome{Result: r, Status: status, Path: dest, Bytes: n}
}

// download transfers r into a file staged beside dest and commits it there,
// checking the size the server reported (want, or -1) and any checksum the
// center declares. The transport rewinds the staged file before a retry.
func (f *Fetcher) download(ctx context.Context, r search.Result, dest string, want int64, rec provenance.Record) (int64, error) {
	st, err := provenance.Stage(dest)
	if err != nil {
		return 0, err
	}
	defer st.Discard()
	if _, err := f.net.Fetch(ctx, r.Server, r.Path(), st); err != nil {
		return 0, err
	}
	n, err := st.Commit(want, r.Checksum, rec)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", r.Path(), err)
	}
	return n, nil
}
