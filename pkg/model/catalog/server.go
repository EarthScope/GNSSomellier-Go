package catalog

import (
	"net/url"
	"strings"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

// Protocol is how a server is reached.
type Protocol uint8

const (
	// ProtocolUnknown is the zero value. No compiled Server carries it.
	ProtocolUnknown Protocol = iota
	// FTP is plain FTP.
	FTP
	// FTPS is FTP with explicit TLS.
	FTPS
	// HTTP is plain HTTP, read through directory index pages.
	HTTP
	// HTTPS is HTTP over TLS.
	HTTPS
	// SFTP is file transfer over SSH.
	SFTP
	// S3 is an S3 bucket; Server.Host is the bucket name.
	S3
	// File is a directory standing in for a server, as test bundles and
	// offline mirrors declare. Server.Host is empty and Server.Base is the
	// directory path.
	File
)

var protocolNames = map[Protocol]string{
	FTP: "ftp", FTPS: "ftps", HTTP: "http", HTTPS: "https", SFTP: "sftp", S3: "s3", File: "file",
}

// String returns the protocol's lowercase name, which is also its URL scheme.
func (p Protocol) String() string {
	if s, ok := protocolNames[p]; ok {
		return s
	}
	return "unknown"
}

// ParseProtocol returns the protocol named s, ignoring case.
func ParseProtocol(s string) (Protocol, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for p, name := range protocolNames {
		if name == s {
			return p, true
		}
	}
	return ProtocolUnknown, false
}

// DefaultMaxConns is the connection limit of a server whose spec declares
// none.
const DefaultMaxConns = 4

// Server is one endpoint a center declares, resolved and validated. It is a
// plain value; copies are independent.
type Server struct {
	// ID names the server within its center, such as "cddis_ftps".
	ID string
	// Name is the server's full name.
	Name string
	// Desc is free text for people.
	Desc string
	// Protocol is the declared protocol. It wins over the hostname's scheme,
	// so a server declared "ftps" with hostname "ftp://..." is FTPS.
	Protocol Protocol
	// Host is the host, with its port when the spec gives one, or the bucket
	// name for an object store.
	Host string
	// Base is the path under Host that the server's directories are relative
	// to. It has no leading or trailing slash and is usually empty. For a File
	// server it is the directory path, exactly as declared.
	Base string
	// Query holds the options written after "?" in the spec's hostname URL,
	// such as "region=us-east-1" for a bucket. It is usually empty.
	Query string
	// User and Password are the credentials written into the spec's hostname
	// URL. Both are empty for an anonymous server.
	User, Password string
	// Auth reports that the server refuses anonymous access.
	Auth bool
	// MaxConns is the most connections to hold open to the server at once. It
	// is always at least 1.
	MaxConns int
	// Unlisted reports a server that cannot list its directories. A search
	// asks it for a file by exact name, so only a filename with every field
	// bound can be found on it.
	Unlisted bool
	// Pos is where the server is declared.
	Pos specifications.Pos
}

// URL returns the server's location as scheme://host[/base], without
// credentials. For a File server it is the directory path.
func (s Server) URL() string {
	if s.Protocol == File {
		return s.Base
	}
	u := s.Protocol.String() + "://" + s.Host
	if s.Base != "" {
		u += "/" + s.Base
	}
	return u
}

// compileServer resolves one declared server. On a fault it returns the
// diagnostics and ok false.
func compileServer(spec specifications.Server) (Server, Diagnostics, bool) {
	var diags Diagnostics
	fail := func(format string, args ...any) {
		diags = append(diags, Errorf(spec.Pos, "server %q: "+format, append([]any{spec.ID}, args...)...))
	}

	srv := Server{
		ID: spec.ID, Name: spec.Name, Desc: spec.Desc,
		Auth: spec.Auth, MaxConns: spec.MaxConns, Pos: spec.Pos,
		Unlisted: spec.Listing != nil && !*spec.Listing,
	}

	// A hostname may be a bare host, a URL, or for a File server a directory
	// path. Find the scheme first, since it decides how the rest is read.
	var scheme Protocol
	schemeName, _, hasScheme := strings.Cut(spec.Hostname, "://")
	if hasScheme {
		var ok bool
		if scheme, ok = ParseProtocol(schemeName); !ok {
			fail("hostname %q has unknown scheme %q", spec.Hostname, schemeName)
		}
	}
	switch {
	case spec.Protocol == "" && !hasScheme:
		fail("no protocol: set protocol or give the hostname a scheme")
	case spec.Protocol == "":
		srv.Protocol = scheme
	default:
		declared, ok := ParseProtocol(spec.Protocol)
		switch {
		case !ok:
			fail("unknown protocol %q", spec.Protocol)
		case scheme != ProtocolUnknown && scheme != declared && !(declared == FTPS && scheme == FTP):
			fail("protocol %q conflicts with hostname scheme %q", spec.Protocol, scheme)
		default:
			srv.Protocol = declared
		}
	}

	if srv.Protocol == File {
		srv.Base = strings.TrimPrefix(spec.Hostname, "file://")
		if srv.Base == "" {
			fail("hostname is empty: a file server needs a directory path")
		}
	} else {
		raw := spec.Hostname
		if !hasScheme {
			raw = "//" + raw
		}
		u, err := url.Parse(raw)
		switch {
		case err != nil:
			fail("hostname %q is not a valid URL", spec.Hostname)
		case u.Host == "":
			fail("hostname %q has no host", spec.Hostname)
		default:
			srv.Host = u.Host
			srv.Base = strings.Trim(u.Path, "/")
			srv.Query = u.RawQuery
			if u.User != nil {
				srv.User = u.User.Username()
				srv.Password, _ = u.User.Password()
			}
		}
	}

	switch {
	case spec.MaxConns < 0:
		fail("max_connections %d is negative", spec.MaxConns)
	case spec.MaxConns == 0:
		srv.MaxConns = DefaultMaxConns
	}

	return srv, diags, len(diags) == 0
}
