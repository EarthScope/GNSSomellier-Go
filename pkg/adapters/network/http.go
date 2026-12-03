package network

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"golang.org/x/net/html"
)

// httpBackend lists and fetches over HTTP(S).
//
// Directory listing means parsing an index page, since HTTP has no listing
// verb. That is inherently best-effort and depends on each server's index
// format.
type httpBackend struct {
	client     *http.Client
	root       string // scheme://host
	user, pass string
	srv        *server
}

// sharedHTTPClient is reused across servers so that keep-alive connections are
// shared. Each server's limiter already bounds concurrency, so the transport
// limits here only need to be generous.
var sharedHTTPClient = &http.Client{
	Transport: &http.Transport{
		MaxIdleConns:        64,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
	},
}

func newHTTPBackend(srv catalog.Server, s *server) *httpBackend {
	return &httpBackend{
		client: sharedHTTPClient,
		root:   srv.Protocol.String() + "://" + srv.Host,
		user:   srv.User, pass: srv.Password,
		srv: s,
	}
}

func (b *httpBackend) url(p string) string { return b.root + "/" + strings.TrimLeft(p, "/") }

func (b *httpBackend) List(ctx context.Context, dir string) ([]Entry, error) {
	target := b.url(dir)
	if !strings.HasSuffix(target, "/") {
		target += "/"
	}
	body, err := b.do(ctx, http.MethodGet, target)
	if err != nil {
		return nil, err
	}
	defer body.Close()

	// Index pages are small; cap the read so a misconfigured URL that returns
	// a data file cannot run away.
	z := html.NewTokenizer(io.LimitReader(body, 8<<20))
	seen := map[string]bool{}
	var out []Entry
	for {
		switch z.Next() {
		case html.ErrorToken:
			if err := z.Err(); err != io.EOF {
				return nil, err
			}
			return out, nil
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, hasAttr := z.TagName()
			if string(tag) != "a" {
				continue
			}
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				if string(k) != "href" {
					continue
				}
				href := string(v)
				name, ok := hrefName(href)
				if !ok || seen[name] {
					continue
				}
				seen[name] = true
				// An index page does not reliably carry sizes. Reporting -1
				// rather than 0 keeps "unknown" distinguishable from "empty";
				// a zero size is treated elsewhere as a partial upload.
				out = append(out, Entry{Name: name, Size: -1, IsDir: strings.HasSuffix(href, "/")})
			}
		}
	}
}

// hrefName reduces a link target to a bare filename, rejecting the links an
// index page carries that are not entries: parent directories, sort-order
// links, absolute URLs to other hosts, and fragments.
func hrefName(href string) (string, bool) {
	if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(href, "?") {
		return "", false
	}
	u, err := url.Parse(href)
	if err != nil {
		return "", false
	}
	// A link to a different host, or a non-path scheme such as mailto:, is
	// navigation, not content.
	if u.Host != "" || u.Opaque != "" {
		return "", false
	}
	name := strings.Trim(u.Path, "/")
	// Keep only the final element: some servers emit absolute paths.
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if name == "" || name == ".." || name == "." {
		return "", false
	}
	return name, true
}

func (b *httpBackend) Stat(ctx context.Context, file string) (Entry, error) {
	target := b.url(file)
	req, err := b.request(ctx, http.MethodHead, target)
	if err != nil {
		return Entry{}, err
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return Entry{}, err
	}
	defer resp.Body.Close()
	b.srv.markAnswered()
	if err := httpStatus(resp, target); err != nil {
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

func (b *httpBackend) Fetch(ctx context.Context, file string, w io.Writer) (int64, error) {
	body, err := b.do(ctx, http.MethodGet, b.url(file))
	if err != nil {
		return 0, err
	}
	defer body.Close()
	return io.Copy(w, body)
}

func (b *httpBackend) Close() error { return nil }

func (b *httpBackend) request(ctx context.Context, method, target string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, nil)
	if err != nil {
		return nil, &localError{err}
	}
	if b.user != "" {
		req.SetBasicAuth(b.user, b.pass)
	}
	return req, nil
}

func (b *httpBackend) do(ctx context.Context, method, target string) (io.ReadCloser, error) {
	req, err := b.request(ctx, method, target)
	if err != nil {
		return nil, err
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, err
	}
	// Any response, error statuses included, means the server is answering.
	b.srv.markAnswered()
	if err := httpStatus(resp, target); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp.Body, nil
}

// statusError is an HTTP response with a failure status. The server answered,
// so it is not held against the server's health.
type statusError struct {
	target string
	status string
}

func (e *statusError) Error() string { return e.target + ": http " + e.status }

// httpStatus maps a response code to an error, distinguishing a missing file
// from a server problem.
func httpStatus(resp *http.Response, target string) error {
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return fmt.Errorf("%s: %w", target, ErrNotFound)
	default:
		return &statusError{target: target, status: resp.Status}
	}
}

// base returns the last element of a slash-separated path.
func base(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}
