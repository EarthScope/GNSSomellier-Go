package network

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"gocloud.dev/blob"
	_ "gocloud.dev/blob/s3blob" // s3:// buckets
	"gocloud.dev/gcerrors"
)

// blobBackend reads an object store bucket through gocloud.dev/blob, which
// owns its connections and takes credentials from the provider's default
// chain.
//
// A bucket has no directories, only keys. A "directory" here is a key prefix
// ending in "/", and listing one returns the keys and common prefixes directly
// under it.
type blobBackend struct {
	bucket *blob.Bucket
}

func newBlobBackend(srv catalog.Server) (*blobBackend, error) {
	q, err := url.ParseQuery(srv.Query)
	if err != nil {
		return nil, &localError{fmt.Errorf("%s: options %q: %w", srv.URL(), srv.Query, err)}
	}
	// A server is read anonymously unless it says credentials are required.
	if !srv.Auth && !q.Has("anonymous") {
		q.Set("anonymous", "true")
	}
	u := url.URL{Scheme: srv.Protocol.String(), Host: srv.Host, RawQuery: q.Encode()}
	b, err := blob.OpenBucket(context.Background(), u.String())
	if err != nil {
		return nil, &localError{fmt.Errorf("%s: %w", srv.URL(), err)}
	}
	return &blobBackend{bucket: b}, nil
}

// key turns a path from the server root into an object key.
func key(p string) string { return strings.TrimLeft(p, "/") }

// dirKey turns a directory path into the key prefix of what is under it.
func dirKey(dir string) string {
	k := key(dir)
	if k != "" && !strings.HasSuffix(k, "/") {
		k += "/"
	}
	return k
}

func (b *blobBackend) List(ctx context.Context, dir string) ([]Entry, error) {
	return b.ListPrefix(ctx, dir, "")
}

// ListPrefix implements prefixLister: the bucket returns only the names under
// dir that start with prefix.
func (b *blobBackend) ListPrefix(ctx context.Context, dir, prefix string) ([]Entry, error) {
	under := dirKey(dir)
	it := b.bucket.List(&blob.ListOptions{Prefix: under + prefix, Delimiter: "/"})
	var out []Entry
	for {
		obj, err := it.Next(ctx)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, blobErr(dir, err)
		}
		name := strings.TrimSuffix(strings.TrimPrefix(obj.Key, under), "/")
		if name == "" {
			continue
		}
		out = append(out, Entry{Name: name, Size: obj.Size, IsDir: obj.IsDir, ModTime: obj.ModTime})
	}
}

func (b *blobBackend) Stat(ctx context.Context, file string) (Entry, error) {
	attrs, err := b.bucket.Attributes(ctx, key(file))
	if err != nil {
		return Entry{}, blobErr(file, err)
	}
	return Entry{Name: base(file), Size: attrs.Size, ModTime: attrs.ModTime}, nil
}

func (b *blobBackend) Fetch(ctx context.Context, file string, w io.Writer) (int64, error) {
	r, err := b.bucket.NewReader(ctx, key(file), nil)
	if err != nil {
		return 0, blobErr(file, err)
	}
	defer r.Close()
	return io.Copy(w, r)
}

func (b *blobBackend) Close() error { return b.bucket.Close() }

// blobErr reports a missing key as ErrNotFound and a refusal as ErrDenied.
func blobErr(path string, err error) error {
	switch gcerrors.Code(err) {
	case gcerrors.NotFound:
		return fmt.Errorf("%s: %w", path, ErrNotFound)
	case gcerrors.PermissionDenied:
		return fmt.Errorf("%s: %w: %w", path, ErrDenied, err)
	}
	return fmt.Errorf("%s: %w", path, err)
}
