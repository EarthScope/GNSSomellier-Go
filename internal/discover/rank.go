package discover

import (
	"sort"
	"strings"
)

// Preference ranks results by a field without excluding any of them.
//
// The standard IGS timeliness cascade is Preference{Field: "TTT",
// Order: []string{"FIN", "RAP", "ULT"}}: prefer final solutions, fall back to
// rapid, then ultra-rapid.
type Preference struct {
	Field string
	Order []string
}

// rank returns the position of a result's value in the preference order, or a
// value one past the end when it is absent — unranked values sort last rather
// than first.
func (p Preference) rank(r Result) int {
	v := strings.ToUpper(r.Values[p.Field])
	for i, want := range p.Order {
		if strings.ToUpper(want) == v {
			return i
		}
	}
	return len(p.Order)
}

// protocolOrder ranks transports: an already-local file beats any download, and
// among remote options the ones the centers serve most reliably come first.
var protocolOrder = map[string]int{
	"file": 0, "local": 0,
	"ftp": 1, "ftps": 2, "sftp": 3,
	"https": 4, "http": 5,
}

func protocolRank(r Result) int {
	if r.Local {
		return 0
	}
	if n, ok := protocolOrder[strings.ToLower(r.Protocol)]; ok {
		return n
	}
	return len(protocolOrder)
}

// Rank orders results in place: files already in a workspace first, then by
// each preference in turn, then by protocol, then by center and filename so
// the order is total and reproducible.
//
// Protocol is deliberately a tiebreak and not a primary key. The Python
// implementation sorts by preference and then re-sorts by protocol, which makes
// protocol the primary key: any file on plain FTP outranks any file on FTPS or
// HTTPS, whatever its analysis center or timeliness. When CODE's own server was
// unreachable, that chose a WUM rapid orbit over a CODE final orbit available
// from CDDIS. Which transport serves a file says nothing about its quality;
// the only distinction that should outrank the user's preferences is whether
// the file is already on disk.
func Rank(rs []Result, prefs []Preference) {
	sort.SliceStable(rs, func(i, j int) bool {
		a, b := rs[i], rs[j]

		if a.Local != b.Local {
			return a.Local
		}
		for _, p := range prefs {
			if x, y := p.rank(a), p.rank(b); x != y {
				return x < y
			}
		}
		if x, y := protocolRank(a), protocolRank(b); x != y {
			return x < y
		}
		if a.Center != b.Center {
			return a.Center < b.Center
		}
		return a.Filename < b.Filename
	})
}
