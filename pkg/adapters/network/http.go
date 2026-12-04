package network

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"golang.org/x/net/html"
	"golang.org/x/net/publicsuffix"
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

// sharedTransport is reused across servers and Managers so that keep-alive
// connections are shared. Each server's limiter already bounds concurrency, so
// the limits here only need to be generous.
var sharedTransport = &http.Transport{
	Proxy:               http.ProxyFromEnvironment,
	MaxIdleConns:        64,
	MaxIdleConnsPerHost: 8,
	IdleConnTimeout:     90 * time.Second,
}

// newHTTPClient returns the client one Manager uses for every HTTP server. It
// keeps cookies, since a sign-in such as NASA Earthdata's ends in a session
// cookie the archive checks on every later request, and it adds creds to
// HTTPS requests that carry no credentials of their own.
func newHTTPClient(creds Credentials) *http.Client {
	// The public suffix list keeps a server from setting a cookie for a
	// whole top-level domain. New fails only on bad options.
	jar, _ := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	return &http.Client{Transport: &authTransport{base: sharedTransport, creds: creds}, Jar: jar}
}

// authTransport adds a Credential to each HTTPS request that has no
// Authorization header, looked up by the host the request goes to. Following
// a redirect, net/http drops the header it set for the first host, so a
// sign-in host such as urs.earthdata.nasa.gov gets its own credential and
// never the archive's. Plain HTTP requests are sent as they are: a password
// would cross the network readable.
type authTransport struct {
	base  http.RoundTripper
	creds Credentials
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.creds == nil || req.URL.Scheme != "https" || req.Header.Get("Authorization") != "" {
		return t.base.RoundTrip(req)
	}
	c, ok := t.creds(req.URL.Hostname())
	if !ok {
		return t.base.RoundTrip(req)
	}
	req = req.Clone(req.Context())
	switch {
	case c.Token != "":
		req.Header.Set("Authorization", "Bearer "+c.Token)
	case c.User != "":
		req.SetBasicAuth(c.User, c.Password)
	}
	return t.base.RoundTrip(req)
}

func newHTTPBackend(srv catalog.Server, s *server, client *http.Client) *httpBackend {
	return &httpBackend{
		client: client,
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
	// Some index pages, CDDIS's among them, pad a link target with spaces.
	href = strings.TrimSpace(href)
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
	if err := signInPage(req, resp); err != nil {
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
	if err := signInPage(req, resp); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp.Body, nil
}

// signInPage reports a response that is a sign-in form rather than what was
// asked for: the server redirected to another host, which answered with a web
// page. Earthdata does this when no credential is configured for its host,
// with status 200, so without this check its form would be read as a
// directory listing or saved as a product.
func signInPage(req *http.Request, resp *http.Response) error {
	if resp.Request == nil || resp.Request.URL.Host == req.URL.Host {
		return nil
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		// A redirect to a download host serving the file itself.
		return nil
	}
	return fmt.Errorf("%s: redirected to %s, which answered with a web page (a sign-in form?): %w",
		req.URL.Redacted(), resp.Request.URL.Host, ErrDenied)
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
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%s: http %s: %w", target, resp.Status, ErrDenied)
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
