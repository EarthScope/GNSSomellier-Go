package transport

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// httpDriver lists and fetches over HTTP(S).
//
// Directory listing means parsing an index page, since HTTP has no listing
// verb. That is inherently best-effort and depends on each server's index
// format; fsspec does the same thing with the same caveat.
type httpDriver struct {
	client *http.Client
}

// sharedHTTPClient is reused across hosts so that keep-alive connections and
// the connection cache are shared. Per-host concurrency is already bounded by
// Host.sem, so the transport limits here only need to be generous.
var sharedHTTPClient = &http.Client{
	Transport: &http.Transport{
		MaxIdleConns:        64,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
	},
}

func dialHTTP(context.Context, *Host) (Driver, error) {
	return &httpDriver{client: sharedHTTPClient}, nil
}

// hrefPattern extracts link targets from an index page.
var hrefPattern = regexp.MustCompile(`(?i)href\s*=\s*["']([^"']+)["']`)

func (d *httpDriver) List(ctx context.Context, dir string) ([]Entry, error) {
	if !strings.HasSuffix(dir, "/") {
		dir += "/"
	}
	body, err := d.get(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer body.Close()

	// Index pages are small; cap the read so a misconfigured URL that returns
	// a data file cannot exhaust memory.
	html, err := io.ReadAll(io.LimitReader(body, 8<<20))
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	var out []Entry
	for _, m := range hrefPattern.FindAllSubmatch(html, -1) {
		name, ok := hrefName(string(m[1]))
		if !ok || seen[name] {
			continue
		}
		seen[name] = true
		// An index page does not reliably carry sizes. Reporting -1 rather
		// than 0 keeps "unknown" distinguishable from "empty" — a zero size is
		// treated elsewhere as a partial upload to be skipped.
		out = append(out, Entry{
			Name:  name,
			Size:  -1,
			IsDir: strings.HasSuffix(string(m[1]), "/"),
		})
	}
	return out, nil
}

// hrefName reduces a link target to a bare filename, rejecting the links an
// index page carries that are not entries: parent directories, sort-order
// links, absolute URLs to other hosts, and fragments.
func hrefName(href string) (string, bool) {
	if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(href, "?") {
		return "", false
	}
	if strings.HasPrefix(href, "mailto:") {
		return "", false
	}
	u, err := url.Parse(href)
	if err != nil {
		return "", false
	}
	// A link to a different host is navigation, not content.
	if u.Host != "" {
		return "", false
	}
	name := strings.Trim(u.Path, "/")
	if name == "" || name == ".." || name == "." {
		return "", false
	}
	// Keep only the final element: some servers emit absolute paths.
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if name == "" {
		return "", false
	}
	unescaped, err := url.PathUnescape(name)
	if err != nil {
		return name, true
	}
	return unescaped, true
}

func (d *httpDriver) Stat(ctx context.Context, file string) (Entry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, file, nil)
	if err != nil {
		return Entry{}, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return Entry{}, err
	}
	defer resp.Body.Close()
	if err := httpStatus(resp, file); err != nil {
		return Entry{}, err
	}
	e := Entry{Name: base(file), Size: -1}
	if n, err := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64); err == nil {
		e.Size = n
	}
	if t, err := http.ParseTime(resp.Header.Get("Last-Modified")); err == nil {
		e.ModTime = t
	}
	return e, nil
}

func (d *httpDriver) Fetch(ctx context.Context, file string, w io.Writer) (int64, error) {
	body, err := d.get(ctx, file)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	return io.Copy(w, body)
}

func (d *httpDriver) get(ctx context.Context, target string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	if err := httpStatus(resp, target); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp.Body, nil
}

// httpStatus maps a response code to an error, distinguishing a missing file
// from a server problem so the retry logic can tell them apart.
func httpStatus(resp *http.Response, target string) error {
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return fmt.Errorf("%s: %w", target, ErrNotFound)
	default:
		return fmt.Errorf("%s: http %s", target, resp.Status)
	}
}

// Abort is a no-op: every request carries the operation's context, so
// net/http already unblocks it on cancellation.
func (d *httpDriver) Abort() {}

func (d *httpDriver) Close() error { return nil }
