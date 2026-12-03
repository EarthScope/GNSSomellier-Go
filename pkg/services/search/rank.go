package search

import (
	"sort"
	"strings"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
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
// value one past the end when it is absent: unranked values sort last.
func (p Preference) rank(r Result) int {
	v := r.Values[p.Field]
	for i, want := range p.Order {
		if strings.EqualFold(want, v) {
			return i
		}
	}
	return len(p.Order)
}

// protocolOrder ranks protocols: a directory or bucket first, then the ones
// the centers serve most reliably.
var protocolOrder = map[catalog.Protocol]int{
	catalog.File: 0,
	catalog.S3:   1,
	catalog.FTP:  2, catalog.FTPS: 3, catalog.SFTP: 4,
	catalog.HTTPS: 5, catalog.HTTP: 6,
}

func protocolRank(p catalog.Protocol) int {
	if n, ok := protocolOrder[p]; ok {
		return n
	}
	return len(protocolOrder)
}

// Rank orders results in place: files already in a local directory first,
// then by each preference in turn, then by protocol, then by source and
// filename so the order is total and reproducible.
//
// Protocol is deliberately a tiebreak and not a primary key. Which protocol
// serves a file says nothing about its quality, so it must not outrank what
// the caller prefers: with protocol first, a rapid orbit on plain FTP would
// beat a final orbit on FTPS. The only distinction that outranks the caller's
// preferences is whether the file is already on disk.
func Rank(rs []Result, prefs []Preference) {
	sort.SliceStable(rs, func(i, j int) bool {
		a, b := rs[i], rs[j]
		if a.Local() != b.Local() {
			return a.Local()
		}
		for _, p := range prefs {
			if x, y := p.rank(a), p.rank(b); x != y {
				return x < y
			}
		}
		if x, y := protocolRank(a.Server.Protocol), protocolRank(b.Server.Protocol); x != y {
			return x < y
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.Filename < b.Filename
	})
}
