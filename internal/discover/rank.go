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

// Rank orders results in place: local files first, then by each preference in
// turn, then by filename so the order is total and reproducible.
//
// The Python implementation applies the preference cascade and the protocol sort
// as two separate passes, the second discarding the first's ordering except as a
// tiebreak. Building one comparison instead means the result order does not
// depend on which sort ran last.
func Rank(rs []Result, prefs []Preference) {
	sort.SliceStable(rs, func(i, j int) bool {
		a, b := rs[i], rs[j]

		if x, y := protocolRank(a), protocolRank(b); x != y {
			return x < y
		}
		for _, p := range prefs {
			if x, y := p.rank(a), p.rank(b); x != y {
				return x < y
			}
		}
		if a.Center != b.Center {
			return a.Center < b.Center
		}
		return a.Filename < b.Filename
	})
}
