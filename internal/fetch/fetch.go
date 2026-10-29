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
	"sync"

	"github.com/EarthScope/gnssommelier/internal/discover"
	"github.com/EarthScope/gnssommelier/internal/lock"
	"github.com/EarthScope/gnssommelier/internal/transport"
	"github.com/EarthScope/gnssommelier/internal/workspace"
	"golang.org/x/sync/errgroup"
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
}

// OK reports whether the outcome left a usable file in the workspace.
func (o Outcome) OK() bool {
	return o.Status == Cached || o.Status == Downloaded || o.Status == Evicted
}

// Fetcher downloads into a workspace.
type Fetcher struct {
	pool *transport.Pool
	ws   *workspace.Workspace
	// Parallel bounds concurrent fetches. The transport pool already limits
	// per-host and total network concurrency; this bounds staging files.
	Parallel int
}

// New returns a Fetcher.
func New(pool *transport.Pool, ws *workspace.Workspace) *Fetcher {
	return &Fetcher{pool: pool, ws: ws, Parallel: 8}
}

// All fetches every result into the named workspace, concurrently, preserving
// input order in the returned outcomes.
func (f *Fetcher) All(ctx context.Context, rs []discover.Result, sink string) ([]Outcome, error) {
	out := make([]Outcome, len(rs))
	var mu sync.Mutex

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(max(f.Parallel, 1))
	for i := range rs {
		i := i
		g.Go(func() error {
			o := f.One(gctx, rs[i], sink)
			mu.Lock()
			out[i] = o
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return out, err
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	return out, nil
}

// One fetches a single result into the named workspace.
func (f *Fetcher) One(ctx context.Context, r discover.Result, sink string) Outcome {
	root, ok := f.ws.Root(sink)
	if !ok {
		return Outcome{Result: r, Status: Failed,
			Err: fmt.Errorf("fetch: unknown workspace %q (known: %v)", sink, f.ws.Aliases())}
	}
	if r.Target() == nil {
		return Outcome{Result: r, Status: Failed,
			Err: errors.New("fetch: result carries no plan target")}
	}

	destDir, ok := root.Path(r.Product, r.Target().Values)
	if !ok {
		return Outcome{Result: r, Status: Failed,
			Err: fmt.Errorf("fetch: workspace %q does not store %s", sink, r.Product)}
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return Outcome{Result: r, Status: Failed, Err: err}
	}
	dest := filepath.Join(destDir, r.Filename)

	// A .gz source that has already been expanded is the file we want; the
	// archive itself is not kept.
	if plain, isGz := strings.CutSuffix(dest, ".gz"); isGz {
		if v, err := lock.Verify(plain); err == nil && v.Usable() && v != lock.Missing {
			return Outcome{Result: r, Status: Cached, Path: plain, Decompressed: true}
		}
	}

	// An already-present copy is used when it verifies, and evicted when it
	// does not. A center-declared checksum is authoritative over the sidecar,
	// since it describes the file as served.
	status := Downloaded
	switch v, err := lock.Verify(dest); {
	case err != nil:
		// Treat an unreadable sidecar as a reason to re-fetch, not to fail.
		_ = lock.RemoveSidecar(dest)
	case v == lock.Missing:
		// Nothing cached; fall through to download.
	case v.Usable() && f.checksumOK(dest, r.Checksum):
		return Outcome{Result: r, Status: Cached, Path: dest}
	default:
		_ = os.Remove(dest)
		_ = lock.RemoveSidecar(dest)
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

	n, err := f.download(ctx, host, remote, dest, want, r.Checksum)
	if err != nil {
		return Outcome{Result: r, Status: Failed, Err: err}
	}

	if _, err := lock.WriteSidecar(dest, r.Product, host.URI(remote), ""); err != nil {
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

	host.Invalidate(r.Dir)
	return Outcome{Result: r, Status: status, Path: dest, Bytes: n}
}

// checksumOK verifies a cached file against a center-declared checksum. An
// empty declaration means the center pins nothing and the sidecar governs.
func (f *Fetcher) checksumOK(path, want string) bool {
	if want == "" {
		return true
	}
	got, err := lock.HashFile(path)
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

	n, err := host.Fetch(ctx, remote, tmp)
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
		got, err := lock.HashFile(staged)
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
	if _, err := lock.WriteSidecar(plain, r.Product, url, ""); err != nil {
		return plain, err
	}
	_ = os.Remove(archive)
	_ = lock.RemoveSidecar(archive)
	return plain, nil
}
