package network

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
)

// The index pages below are written in the shapes the servers' pages take, not
// captured from them. Each carries the links an index page has that are not
// entries: sort links, the parent directory, links to other hosts.

const apacheIndex = `<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 3.2 Final//EN">
<html><head><title>Index of /pub/igs/products/2350</title></head><body>
<h1>Index of /pub/igs/products/2350</h1>
<table>
<tr><th><a href="?C=N;O=D">Name</a></th><th><a href="?C=M;O=A">Last modified</a></th></tr>
<tr><td><a href="/pub/igs/products/">Parent Directory</a></td></tr>
<tr><td><a href="COD0OPSFIN_20250150000_01D_05M_ORB.SP3.gz">COD0OPSFIN_20250150000_01D_05M_ORB.SP3.gz</a></td></tr>
<tr><td><a href="COD0OPSFIN_20250150000_01D_30S_CLK.CLK.gz">COD0OPSFIN_20250150000_01D_30S_CLK.CLK.gz</a></td></tr>
<tr><td><a href="repro3/">repro3/</a></td></tr>
</table>
<address>Apache Server</address>
</body></html>`

const nginxIndex = `<html>
<head><title>Index of /gnss/products/2350/</title></head>
<body>
<h1>Index of /gnss/products/2350/</h1><hr><pre><a href="../">../</a>
<a href="JPL0OPSFIN_20250150000_01D_05M_ORB.SP3.gz">JPL0OPSFIN_20250150000_01D_05M_ORB.SP3.gz</a>     16-Jan-2025 10:02    1520331
<a href="JPL0OPSFIN_20250150000_01D_30S_CLK.CLK.gz">JPL0OPSFIN_20250150000_01D_30S_CLK.CLK.gz</a>     16-Jan-2025 10:02    3220311
<a href="sub%20dir/">sub dir/</a>                                           16-Jan-2025 10:02       -
</pre><hr></body>
</html>`

// cddisIndex pads link targets with spaces, gives absolute paths, quotes with
// single quotes and escapes an ampersand, all of which a regular expression
// over the page would trip on.
const cddisIndex = `<html><body>
<a href="https://cddis.nasa.gov/">CDDIS home</a>
<a href="mailto:support-cddis@earthdata.nasa.gov">Contact</a>
<a href="#top">Top</a>
<div class="archiveDirTextContainer">
<a class="archiveItemText" href="/archive/gnss/products/2350/IGS0OPSFIN_20250150000_01D_15M_ORB.SP3.gz ">IGS0OPSFIN_20250150000_01D_15M_ORB.SP3.gz</a>
<a class='archiveItemText' href=' IGS0OPSFIN_20250150000_01D_30S_CLK.CLK.gz'>IGS0OPSFIN_20250150000_01D_30S_CLK.CLK.gz</a>
<a href="igs2350.sum&amp;x">odd</a>
<a href="IGS0OPSFIN_20250150000_01D_15M_ORB.SP3.gz">duplicate</a>
</div></body></html>`

func TestHrefName(t *testing.T) {
	cases := []struct {
		href string
		want string // "" means rejected
	}{
		{"file.gz", "file.gz"},
		{" file.gz ", "file.gz"},
		{"\tfile.gz\n", "file.gz"},
		{"/archive/gnss/products/2350/file.gz", "file.gz"},
		{"sub/", "sub"},
		{"sub%20dir/", "sub dir"},
		{"../", ""},
		{".", ""},
		{"", ""},
		{"   ", ""},
		{"#top", ""},
		{"?C=N;O=D", ""},
		{"https://other.example/file.gz", ""},
		{"//other.example/file.gz", ""},
		{"mailto:someone@example.com", ""},
	}
	for _, c := range cases {
		got, ok := hrefName(c.href)
		if c.want == "" {
			if ok {
				t.Errorf("hrefName(%q) = %q, want rejected", c.href, got)
			}
			continue
		}
		if !ok || got != c.want {
			t.Errorf("hrefName(%q) = %q, %v; want %q", c.href, got, ok, c.want)
		}
	}
}

// fastOptions keeps retries quick, so a test that counts attempts does not
// wait out real backoff.
var fastOptions = Options{BackoffBase: time.Millisecond, BackoffMax: 2 * time.Millisecond}

// serverOf describes an httptest server as a catalog.Server.
func serverOf(t *testing.T, rawURL string) catalog.Server {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := catalog.ParseProtocol(u.Scheme)
	if !ok {
		t.Fatalf("scheme %q", u.Scheme)
	}
	return catalog.Server{ID: "test", Protocol: p, Host: u.Host, MaxConns: 2}
}

// newTestManager returns a Manager whose HTTP client trusts the httptest
// certificate, which every TLS test server shares.
func newTestManager(t *testing.T, o Options, tlsSrv *httptest.Server) *Manager {
	t.Helper()
	m := New(o)
	if tlsSrv != nil {
		m.http.Transport.(*authTransport).base = tlsSrv.Client().Transport
	}
	t.Cleanup(func() { m.Close() })
	return m
}

func names(es []Entry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Name
		if e.IsDir {
			out[i] += "/"
		}
	}
	return out
}

func TestListParsesIndexPages(t *testing.T) {
	pages := map[string]struct {
		body string
		want []string
	}{
		"apache": {apacheIndex, []string{
			"products/",
			"COD0OPSFIN_20250150000_01D_05M_ORB.SP3.gz",
			"COD0OPSFIN_20250150000_01D_30S_CLK.CLK.gz",
			"repro3/",
		}},
		"nginx": {nginxIndex, []string{
			"JPL0OPSFIN_20250150000_01D_05M_ORB.SP3.gz",
			"JPL0OPSFIN_20250150000_01D_30S_CLK.CLK.gz",
			"sub dir/",
		}},
		"cddis": {cddisIndex, []string{
			"IGS0OPSFIN_20250150000_01D_15M_ORB.SP3.gz",
			"IGS0OPSFIN_20250150000_01D_30S_CLK.CLK.gz",
			"igs2350.sum&x",
		}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := pages[strings.Trim(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, p.body)
	}))
	defer srv.Close()
	m := newTestManager(t, fastOptions, nil)
	s := serverOf(t, srv.URL)

	for name, p := range pages {
		got, err := m.List(context.Background(), s, name, "")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// The Apache parent link is an absolute path; its last element is
		// kept like any other directory, and a search never matches it.
		if !slices.Equal(names(got), p.want) {
			t.Errorf("%s: got %q, want %q", name, names(got), p.want)
		}
		for _, e := range got {
			if e.Size != -1 {
				t.Errorf("%s: %s has size %d, want -1 (unknown)", name, e.Name, e.Size)
			}
		}
	}

	if _, err := m.List(context.Background(), s, "absent", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("absent directory: got %v, want ErrNotFound", err)
	}
}

func TestDeniedIsNotRetried(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.WriteHeader(code)
			}))
			defer srv.Close()
			m := newTestManager(t, fastOptions, nil)
			s := serverOf(t, srv.URL)

			_, err := m.List(context.Background(), s, "dir", "")
			if !errors.Is(err, ErrDenied) {
				t.Fatalf("got %v, want ErrDenied", err)
			}
			if n := hits.Load(); n != 1 {
				t.Errorf("server asked %d times, want 1", n)
			}
			if m.Down(s) {
				t.Error("a refusal marked the server down")
			}
		})
	}
}

func TestServerErrorIsRetried(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	m := newTestManager(t, fastOptions, nil)

	if _, err := m.List(context.Background(), serverOf(t, srv.URL), "dir", ""); err == nil {
		t.Fatal("got no error")
	}
	if n := hits.Load(); n != 3 {
		t.Errorf("server asked %d times, want 3 (the default MetaAttempts)", n)
	}
}

// earthdata stands up an archive on 127.0.0.1 and a sign-in host on
// localhost, behaving as CDDIS and NASA Earthdata do: the archive redirects a
// request without a session to the sign-in host; that host checks basic
// authentication and redirects back with a code, or serves its sign-in form;
// the archive turns the code into a session cookie.
type earthdata struct {
	archive, signin *httptest.Server
	// archiveAuth records any Authorization header the archive received.
	archiveAuth atomic.Value
}

const (
	edUser, edPass = "user", "s3cret"
	edFile         = "archive data"
	edSigninHost   = "urs.example.com"
)

// newEarthdataManager returns a Manager that trusts the test certificate and
// reaches edSigninHost at 127.0.0.1.
func newEarthdataManager(t *testing.T, o Options, ed *earthdata) *Manager {
	t.Helper()
	m := newTestManager(t, o, nil)
	tr := ed.archive.Client().Transport.(*http.Transport).Clone()
	var d net.Dialer
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, port, err := net.SplitHostPort(addr); err == nil && host == edSigninHost {
			addr = net.JoinHostPort("127.0.0.1", port)
		}
		return d.DialContext(ctx, network, addr)
	}
	m.http.Transport.(*authTransport).base = tr
	return m
}

func newEarthdata(t *testing.T) *earthdata {
	t.Helper()
	ed := &earthdata{}
	ed.signin = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != edUser || pass != edPass {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, `<html><form action="/login"><a href="/forgot">Forgot password</a></form></html>`)
			return
		}
		http.Redirect(w, r, r.URL.Query().Get("back")+"?code=granted", http.StatusFound)
	}))
	// Name the sign-in host, so it is a different host from the archive's
	// 127.0.0.1 and gets a credential of its own. The test certificate covers
	// *.example.com, and dial (see newEarthdataManager) sends the name to
	// 127.0.0.1.
	signinURL := strings.Replace(ed.signin.URL, "127.0.0.1", edSigninHost, 1)

	ed.archive = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h := r.Header.Get("Authorization"); h != "" {
			ed.archiveAuth.Store(h)
		}
		if r.URL.Path == "/login" {
			if r.URL.Query().Get("code") != "granted" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "ok", Path: "/"})
			http.Redirect(w, r, "/data/", http.StatusFound)
			return
		}
		if c, err := r.Cookie("session"); err != nil || c.Value != "ok" {
			back := "https://" + r.Host + "/login"
			http.Redirect(w, r, signinURL+"/oauth?back="+url.QueryEscape(back), http.StatusFound)
			return
		}
		switch r.URL.Path {
		case "/data/":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<a href="file.gz">file.gz</a>`)
		case "/data/file.gz":
			w.Header().Set("Content-Type", "application/octet-stream")
			io.WriteString(w, edFile)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(func() { ed.archive.Close(); ed.signin.Close() })
	return ed
}

func TestEarthdataSignIn(t *testing.T) {
	ed := newEarthdata(t)
	o := fastOptions
	o.Credentials = Static(map[string]Credential{edSigninHost: {User: edUser, Password: edPass}})
	m := newEarthdataManager(t, o, ed)
	s := serverOf(t, ed.archive.URL)

	got, err := m.List(context.Background(), s, "data", "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !slices.Equal(names(got), []string{"file.gz"}) {
		t.Errorf("list: got %q", names(got))
	}
	// The session cookie from the listing's sign-in carries the download.
	var buf bytes.Buffer
	if _, err := m.Fetch(context.Background(), s, "data/file.gz", &buf); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if buf.String() != edFile {
		t.Errorf("fetch: got %q", buf.String())
	}
	if h := ed.archiveAuth.Load(); h != nil {
		t.Errorf("the archive was sent the sign-in host's credential: %q", h)
	}
}

func TestEarthdataWithoutCredentialsIsDenied(t *testing.T) {
	ed := newEarthdata(t)
	m := newEarthdataManager(t, fastOptions, ed)
	s := serverOf(t, ed.archive.URL)

	// Without this check the sign-in form would be read as a listing with a
	// "forgot" entry, and saved as the file.
	if got, err := m.List(context.Background(), s, "data", ""); !errors.Is(err, ErrDenied) {
		t.Errorf("list: got %q, %v; want ErrDenied", names(got), err)
	}
	var buf bytes.Buffer
	if _, err := m.Fetch(context.Background(), s, "data/file.gz", &buf); !errors.Is(err, ErrDenied) {
		t.Errorf("fetch: got %q, %v; want ErrDenied", buf.String(), err)
	}
	if m.Down(s) {
		t.Error("a refusal marked the server down")
	}
}

func TestBearerToken(t *testing.T) {
	var got atomic.Value
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Header.Get("Authorization"))
		io.WriteString(w, "data")
	}))
	defer srv.Close()
	o := fastOptions
	o.Credentials = Static(map[string]Credential{"127.0.0.1": {User: "ignored", Token: "tok"}})
	m := newTestManager(t, o, srv)

	if _, err := m.Fetch(context.Background(), serverOf(t, srv.URL), "f", io.Discard); err != nil {
		t.Fatal(err)
	}
	if h, _ := got.Load().(string); h != "Bearer tok" {
		t.Errorf("Authorization = %q, want the bearer token", h)
	}
}

func TestNoCredentialsOverPlainHTTP(t *testing.T) {
	var got atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Header.Get("Authorization"))
		io.WriteString(w, "data")
	}))
	defer srv.Close()
	o := fastOptions
	o.Credentials = Static(map[string]Credential{"127.0.0.1": {User: "u", Password: "p"}})
	m := newTestManager(t, o, nil)

	if _, err := m.Fetch(context.Background(), serverOf(t, srv.URL), "f", io.Discard); err != nil {
		t.Fatal(err)
	}
	if h, _ := got.Load().(string); h != "" {
		t.Errorf("plain HTTP request carried Authorization %q", h)
	}
}

func TestParseNetrc(t *testing.T) {
	const netrc = `# NASA Earthdata
machine urs.earthdata.nasa.gov login alice password pw1
machine
  files.example.org
  login bob
  password "pw2"

macdef init
machine inside.macro login x password y

machine urs.earthdata.nasa.gov login second password ignored
default login anon password guest # trailing comment
`
	machines, def, err := parseNetrc(bufio.NewScanner(strings.NewReader(netrc)))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Credential{
		"urs.earthdata.nasa.gov": {User: "alice", Password: "pw1"},
		"files.example.org":      {User: "bob", Password: `"pw2"`},
	}
	if len(machines) != len(want) {
		t.Errorf("machines = %v, want %v", machines, want)
	}
	for h, c := range want {
		if machines[h] != c {
			t.Errorf("%s = %+v, want %+v", h, machines[h], c)
		}
	}
	if def == nil || *def != (Credential{User: "anon", Password: "guest"}) {
		t.Errorf("default = %+v", def)
	}

	if _, _, err := parseNetrc(bufio.NewScanner(strings.NewReader("machine h login"))); err == nil {
		t.Error("a key with no value parsed without error")
	}
}
