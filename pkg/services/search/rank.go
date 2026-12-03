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
	// Field is the field to rank by, by its code, such as "TTT".
	Field string
	// Order lists the field's values from most to least preferred.
	Order []string
}

// Position is where value falls in the preference's order, compared without
// regard to case, or len(Order) when the order does not list it: a value the
// preference does not rank sorts after every value it does. A lower position
// is preferred.
//
// It is the one ranking rule: Rank orders results by it, and a bundle orders
// its families by it.
func (p Preference) Position(value string) int {
	for i, want := range p.Order {
		if strings.EqualFold(want, value) {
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
			if x, y := p.Position(a.Values[p.Field]), p.Position(b.Values[p.Field]); x != y {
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
