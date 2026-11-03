package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

// fileDriver serves the local filesystem. It is stateless, so one instance is
// reused for every operation on the host.
type fileDriver struct{}

func dialFile(context.Context, *Host) (Driver, error) { return fileDriver{}, nil }

func (fileDriver) List(_ context.Context, dir string) ([]Entry, error) {
	items, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// A workspace directory that has not been created yet is an empty
			// listing, not a failure — the caller is asking "is it cached?".
			return nil, fmt.Errorf("%s: %w", dir, ErrNotFound)
		}
		return nil, err
	}
	out := make([]Entry, 0, len(items))
	for _, it := range items {
		e := Entry{Name: it.Name(), IsDir: it.IsDir()}
		if fi, err := it.Info(); err == nil {
			e.Size = fi.Size()
			e.ModTime = fi.ModTime()
		}
		out = append(out, e)
	}
	return out, nil
}

func (fileDriver) Stat(_ context.Context, file string) (Entry, error) {
	fi, err := os.Stat(file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Entry{}, fmt.Errorf("%s: %w", file, ErrNotFound)
		}
		return Entry{}, err
	}
	return Entry{
		Name: fi.Name(), Size: fi.Size(),
		IsDir: fi.IsDir(), ModTime: fi.ModTime(),
	}, nil
}

func (fileDriver) Fetch(_ context.Context, file string, w io.Writer) (int64, error) {
	f, err := os.Open(file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, fmt.Errorf("%s: %w", file, ErrNotFound)
		}
		return 0, err
	}
	defer f.Close()
	return io.Copy(w, f)
}

// Abort is a no-op: local reads do not block on a remote peer, so there is
// nothing to unblock.
func (fileDriver) Abort() {}

func (fileDriver) Close() error { return nil }
