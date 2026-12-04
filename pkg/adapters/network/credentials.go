package network

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Credential is a login for one host.
type Credential struct {
	// User and Password are sent as HTTP basic authentication.
	User, Password string
	// Token is sent as "Authorization: Bearer <Token>". It wins over User
	// and Password.
	Token string
}

// Credentials finds the login for a host, named without its port. It reports
// false for a host it has nothing for. It must be safe for concurrent use.
//
// A Manager consults it for every HTTPS request that carries no credentials of
// its own, including requests to hosts a server redirects to. That is how a
// sign-in such as NASA Earthdata's works: the archive redirects to
// urs.earthdata.nasa.gov, which is sent its own credential. Credentials written
// into a server's hostname URL in its spec win, and plain HTTP requests are
// never given one.
type Credentials func(host string) (Credential, bool)

// Static returns Credentials that answer from m, keyed by host.
func Static(m map[string]Credential) Credentials {
	return func(host string) (Credential, bool) {
		c, ok := m[host]
		return c, ok
	}
}

// Netrc reads credentials from a netrc file: "machine <host> login <user>
// password <password>" entries, with an optional "default" entry for every
// other host. A "macdef" macro is skipped.
func Netrc(path string) (Credentials, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	machines, def, err := parseNetrc(bufio.NewScanner(f))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return func(host string) (Credential, bool) {
		if c, ok := machines[host]; ok {
			return c, true
		}
		if def != nil {
			return *def, true
		}
		return Credential{}, false
	}, nil
}

// DefaultNetrc reads the netrc file curl and Python's requests read: $NETRC
// when it is set, otherwise ~/.netrc. With no such file it returns nil
// Credentials and no error.
func DefaultNetrc() (Credentials, error) {
	path := os.Getenv("NETRC")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, nil
		}
		path = filepath.Join(home, ".netrc")
	}
	c, err := Netrc(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return c, err
}

// parseNetrc reads netrc tokens. Entries are free-form: tokens may be split
// across lines in any way.
func parseNetrc(sc *bufio.Scanner) (map[string]Credential, *Credential, error) {
	machines := map[string]Credential{}
	var def *Credential
	var cur *Credential
	var host string
	flush := func() {
		if cur == nil {
			return
		}
		if host == "" {
			c := *cur
			def = &c
		} else if _, seen := machines[host]; !seen {
			// The first entry for a host wins, as in curl.
			machines[host] = *cur
		}
		cur = nil
	}

	var tokens []string
	inMacro := false
	for sc.Scan() {
		line := sc.Text()
		if inMacro {
			// A macro ends at a blank line.
			if strings.TrimSpace(line) == "" {
				inMacro = false
			}
			continue
		}
		fields := strings.Fields(line)
		for i := 0; i < len(fields); i++ {
			if strings.HasPrefix(fields[i], "#") {
				break
			}
			if fields[i] == "macdef" {
				inMacro = true
				break
			}
			tokens = append(tokens, fields[i])
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}

	for i := 0; i < len(tokens); i++ {
		next := func() (string, error) {
			if i+1 >= len(tokens) {
				return "", fmt.Errorf("netrc: %q has no value", tokens[i])
			}
			i++
			return tokens[i], nil
		}
		switch tokens[i] {
		case "machine":
			flush()
			h, err := next()
			if err != nil {
				return nil, nil, err
			}
			host, cur = h, &Credential{}
		case "default":
			flush()
			host, cur = "", &Credential{}
		case "login", "password", "account":
			v, err := next()
			if err != nil {
				return nil, nil, err
			}
			if cur == nil {
				continue
			}
			switch tokens[i-1] {
			case "login":
				cur.User = v
			case "password":
				cur.Password = v
			}
		}
	}
	flush()
	return machines, def, nil
}
