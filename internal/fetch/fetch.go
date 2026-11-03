// Package fetch downloads discovered products into a workspace.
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
// Concurrency is bounded by the resource that is actually scarce here: staging
// disk. Each transfer reserves its expected size from a weighted semaphore
// before it starts, so on Fargate's fixed ephemeral storage no combination of
// concurrent dates and products can run the disk out. Network concurrency is the
// transport's job. Concurrent requests for the same destination file are
// collapsed into one transfer, and a file fetched once is not fetched again for
// the life of the Fetcher.
package fetch

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/EarthScope/GNSSomellier-Go/internal/discover"
	"github.com/EarthScope/GNSSomellier-Go/internal/flight"
	"github.com/EarthScope/GNSSomellier-Go/internal/lockfile"
	"github.com/EarthScope/GNSSomellier-Go/internal/transport"
	"github.com/EarthScope/GNSSomellier-Go/internal/workspace"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"
)

// Status describes what a fetch did.
type Status string

const (
	// Cached means a valid copy was already in the workspace.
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
	Result discover.Result
	Status Status
	// Path is the file in the workspace, set unless Status is Failed or
	// Skipped.
	Path string
	// Bytes transferred; zero for a cache hit.
	Bytes int64
	// Decompressed reports that a .gz source was expanded.
	Decompressed bool
	// Err explains a Failed or Skipped outcome.
	Err error

	// first marks the caller that performed the transfer, when several
	// callers shared it. See Fetcher.One.
	first *atomic.Bool
}

// OK reports whether the outcome left a usable file in the workspace.
func (o Outcome) OK() bool {
	return o.Status == Cached || o.Status == Downloaded || o.Status == Evicted
}

// DefaultStagingBytes bounds the total size of transfers staged at once.
const DefaultStagingBytes int64 = 2 << 30

// unknownSize is reserved for a transfer whose size the server would not
// report. It is a guess sized to the larger products (bias and clock files run
// to tens of megabytes).
const unknownSize int64 = 64 << 20

// Fetcher downloads into a workspace.
type Fetcher struct {
	pool *transport.Pool
	ws   *workspace.Workspace

	staging    *semaphore.Weighted
	maxStaging int64
	inflight   *flight.Group[string, Outcome]
}

// New returns a Fetcher that stages at most stagingBytes at once. Zero selects
// DefaultStagingBytes.
func New(pool *transport.Pool, ws *workspace.Workspace, stagingBytes int64) *Fetcher {
	if stagingBytes <= 0 {
		stagingBytes = DefaultStagingBytes
	}
	return &Fetcher{
		pool:       pool,
		ws:         ws,
		staging:    semaphore.NewWeighted(stagingBytes),
		maxStaging: stagingBytes,
		inflight:   flight.New[string, Outcome](flight.Forever),
	}
}

// errNotUsable keeps an unsuccessful outcome out of the dedupe cache, so the
// next request for the file tries again.
var errNotUsable = errors.New("fetch did not produce a usable file")

// All fetches every result into the named workspace, concurrently, preserving
// input order in the returned outcomes. Each goroutine writes only its own
// index, so no lock is needed.
func (f *Fetcher) All(ctx context.Context, rs []discover.Result, sink string) ([]Outcome, error) {
	out := make([]Outcome, len(rs))
	var g errgroup.Group
	for i := range rs {
		g.Go(func() error {
			out[i] = f.One(ctx, rs[i], sink)
			return nil
		})
	}
	_ = g.Wait()
	if err := ctx.Err(); err != nil {
		return out, context.Cause(ctx)
	}
	return out, nil
}

// One fetches a single result into the named workspace.
//
// Concurrent calls that resolve to the same destination file share one
// transfer, and a successful fetch is remembered for the Fetcher's lifetime.
// Exactly one caller sees the transfer's own outcome; every other caller,
// concurrent or later, sees Cached with no bytes, so totals are not double
// counted.
func (f *Fetcher) One(ctx context.Context, r discover.Result, sink string) Outcome {
	dest, root, relDir, fail := f.destination(r, sink)
	if fail != nil {
		return *fail
	}
	o, err := f.inflight.Do(ctx, dest, func(ctx context.Context) (Outcome, error) {
		o := f.fetch(ctx, r, dest, root, relDir)
		o.first = new(atomic.Bool)
		if !o.OK() {
			return o, errNotUsable
		}
		return o, nil
	})
	if err != nil && !errors.Is(err, errNotUsable) {
		// This caller gave up waiting; the shared transfer may continue for
		// others.
		return Outcome{Result: r, Status: Failed, Err: err}
	}
	o.Result = r
	if o.OK() && o.first != nil && !o.first.CompareAndSwap(false, true) {
		o.Status, o.Bytes = Cached, 0
	}
	o.first = nil
	return o
}

// destination resolves where r is stored in the named workspace.
func (f *Fetcher) destination(r discover.Result, sink string) (dest string, root *workspace.Root, relDir string, fail *Outcome) {
	root, ok := f.ws.Root(sink)
	if !ok {
		return "", nil, "", &Outcome{Result: r, Status: Failed,
			Err: fmt.Errorf("fetch: unknown workspace %q (known: %v)", sink, f.ws.Aliases())}
	}
	if r.Target() == nil {
		return "", nil, "", &Outcome{Result: r, Status: Failed,
			Err: errors.New("fetch: result carries no plan target")}
	}
	relDir, ok = root.Dir(r.Product, r.Target().Values)
	if !ok {
		return "", nil, "", &Outcome{Result: r, Status: Failed,
			Err: fmt.Errorf("fetch: workspace %q does not store %s", sink, r.Product)}
	}
	destDir, _ := root.Path(r.Product, r.Target().Values)
	return filepath.Join(destDir, r.Filename), root, relDir, nil
}

// fetch performs one fetch into dest.
func (f *Fetcher) fetch(ctx context.Context, r discover.Result, dest string, root *workspace.Root, relDir string) Outcome {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return Outcome{Result: r, Status: Failed, Err: err}
	}

	// A .gz source that has already been expanded is the file we want; the
	// archive itself is not kept.
	if plain, isGz := strings.CutSuffix(dest, ".gz"); isGz {
		if v, err := lockfile.Verify(plain); err == nil && v.Usable() && v != lockfile.Missing {
			return Outcome{Result: r, Status: Cached, Path: plain, Decompressed: true}
		}
	}

	// An already-present copy is used when it verifies, and evicted when it
	// does not. A center-declared checksum is authoritative over the sidecar,
	// since it describes the file as served.
	status := Downloaded
	switch v, err := lockfile.Verify(dest); {
	case err != nil:
		// Treat an unreadable sidecar as a reason to re-fetch, not to fail.
		_ = lockfile.RemoveSidecar(dest)
	case v == lockfile.Missing:
		// Nothing cached; fall through to download.
	case v.Usable() && f.checksumOK(dest, r.Checksum):
		return Outcome{Result: r, Status: Cached, Path: dest}
	default:
		_ = os.Remove(dest)
		_ = lockfile.RemoveSidecar(dest)
		status = Evicted
	}

	host, err := f.pool.Host(transport.Address(r.Host, r.Protocol))
	if err != nil {
		return Outcome{Result: r, Status: Failed, Err: err}
	}
	remote := r.RemotePath()

	// A zero-byte remote file is a partial upload at the center. Downloading it
	// would cache an empty product that later runs treat as satisfied.
	var want int64 = -1
	if info, err := host.Stat(ctx, remote); err == nil {
		want = info.Size
		if want == 0 {
			return Outcome{Result: r, Status: Skipped,
				Err: fmt.Errorf("%s: remote file is empty", remote)}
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

	n, err := f.download(ctx, host, remote, dest, want, r.Checksum)
	if err != nil {
		return Outcome{Result: r, Status: Failed, Err: err}
	}
	// The new file is in a workspace directory that may have been listed (and
	// cached) earlier in the run; drop that listing so later searches see it.
	defer f.invalidate(root, relDir)

	if _, err := lockfile.WriteSidecar(dest, r.Product, host.URI(remote), ""); err != nil {
		return Outcome{Result: r, Status: Failed, Path: dest, Bytes: n, Err: err}
	}

	// Expand gzip products so downstream tools see the payload, matching the
	// Python behaviour of not retaining the archive.
	if strings.HasSuffix(dest, ".gz") {
		plain, err := f.decompress(dest, r, host.URI(remote))
		if err != nil {
			// The verified archive is still on disk and usable; report the
			// failure without discarding a good download.
			return Outcome{Result: r, Status: status, Path: dest, Bytes: n, Err: err}
		}
		return Outcome{Result: r, Status: status, Path: plain, Bytes: n, Decompressed: true}
	}

	return Outcome{Result: r, Status: status, Path: dest, Bytes: n}
}

// invalidate drops the sink workspace's cached listing of relDir.
func (f *Fetcher) invalidate(root *workspace.Root, relDir string) {
	if h, err := f.pool.Host(root.Base); err == nil {
		h.Invalidate(relDir)
	}
}

// stagingFile is a download destination the transport can rewind for a retry,
// rather than appending a second attempt to the first one's partial data.
type stagingFile struct{ *os.File }

func (s stagingFile) Rewind() error {
	if err := s.Truncate(0); err != nil {
		return err
	}
	_, err := s.Seek(0, io.SeekStart)
	return err
}

// checksumOK verifies a cached file against a center-declared checksum. An
// empty declaration means the center pins nothing and the sidecar governs.
func (f *Fetcher) checksumOK(path, want string) bool {
	if want == "" {
		return true
	}
	got, err := lockfile.HashFile(path)
	return err == nil && got == want
}

// download streams remote into dest via a staging file, verifying size and
// checksum before publishing.
func (f *Fetcher) download(ctx context.Context, host *transport.Host, remote, dest string, want int64, checksum string) (int64, error) {
	tmp, err := os.CreateTemp(filepath.Dir(dest), "."+filepath.Base(dest)+".part.*")
	if err != nil {
		return 0, err
	}
	staged := tmp.Name()
	defer func() {
		tmp.Close()
		os.Remove(staged) // no-op after a successful rename
	}()

	n, err := host.Fetch(ctx, remote, stagingFile{tmp})
	if err != nil {
		return 0, err
	}
	if err := tmp.Sync(); err != nil {
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}

	if n == 0 {
		return 0, fmt.Errorf("%s: transfer produced no data", remote)
	}
	// A server-reported size that disagrees with what arrived means a truncated
	// transfer. Staging is what makes this recoverable: the bad bytes are never
	// visible at the destination path.
	if want >= 0 && n != want {
		return 0, fmt.Errorf("%s: got %d bytes, server reported %d", remote, n, want)
	}
	if checksum != "" {
		got, err := lockfile.HashFile(staged)
		if err != nil {
			return 0, err
		}
		if got != checksum {
			return 0, fmt.Errorf("%s: checksum %s does not match declared %s", remote, got, checksum)
		}
	}

	if err := os.Chmod(staged, 0o644); err != nil {
		return 0, err
	}
	if err := os.Rename(staged, dest); err != nil {
		return 0, err
	}
	return n, nil
}

// decompress expands a gzip file beside itself and removes the archive, staging
// the output so a partial expansion is never mistaken for the product.
func (f *Fetcher) decompress(archive string, r discover.Result, url string) (string, error) {
	plain := strings.TrimSuffix(archive, ".gz")

	in, err := os.Open(archive)
	if err != nil {
		return "", err
	}
	defer in.Close()

	zr, err := gzip.NewReader(in)
	if err != nil {
		return "", fmt.Errorf("%s: %w", archive, err)
	}
	defer zr.Close()

	tmp, err := os.CreateTemp(filepath.Dir(plain), "."+filepath.Base(plain)+".part.*")
	if err != nil {
		return "", err
	}
	staged := tmp.Name()
	defer func() {
		tmp.Close()
		os.Remove(staged)
	}()

	if _, err := io.Copy(tmp, zr); err != nil {
		return "", fmt.Errorf("%s: %w", archive, err)
	}
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(staged, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(staged, plain); err != nil {
		return "", err
	}

	// Record the expanded file, then drop the archive and its record.
	if _, err := lockfile.WriteSidecar(plain, r.Product, url, ""); err != nil {
		return plain, err
	}
	_ = os.Remove(archive)
	_ = lockfile.RemoveSidecar(archive)
	return plain, nil
}
