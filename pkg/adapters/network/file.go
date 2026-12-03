package network

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// fileBackend serves a directory declared as a server: a test bundle's stand-in
// for a center, or an offline mirror.
type fileBackend struct{ root string }

func (b fileBackend) path(p string) string { return filepath.Join(b.root, p) }

func (b fileBackend) List(_ context.Context, dir string) ([]Entry, error) {
	dir = b.path(dir)
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, fileErr(dir, err)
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

func (b fileBackend) Stat(_ context.Context, file string) (Entry, error) {
	file = b.path(file)
	fi, err := os.Stat(file)
	if err != nil {
		return Entry{}, fileErr(file, err)
	}
	return Entry{
		Name: fi.Name(), Size: fi.Size(),
		IsDir: fi.IsDir(), ModTime: fi.ModTime(),
	}, nil
}

func (b fileBackend) Fetch(_ context.Context, file string, w io.Writer) (int64, error) {
	file = b.path(file)
	f, err := os.Open(file)
	if err != nil {
		return 0, fileErr(file, err)
	}
	defer f.Close()
	return io.Copy(w, f)
}

func (fileBackend) Close() error { return nil }

// fileErr reports a missing path as ErrNotFound and anything else as a local
// fault, which is not retried.
func fileErr(path string, err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s: %w", path, ErrNotFound)
	}
	return &localError{err}
}
