package discover

import (
	"sort"

	"github.com/EarthScope/GNSSomellier-Go/internal/plan"
	"github.com/EarthScope/GNSSomellier-Go/internal/transport"
)

// copySet is every target that looks for the same file, in the order to try
// them. Nothing in the specs marks mirrors; two targets are copies of one
// another when they resolve the same product variant to the same compiled
// filename matcher, so the specs stay in sync with gpm-specs unchanged.
type copySet struct {
	targets []*plan.Target
}

// copySetKey identifies the file a target looks for.
func copySetKey(t *plan.Target) string {
	return t.Offering.Product.Key() + "\x00" + t.File.String()
}

// targetAddr is the address a target is listed on, as the transport sees it.
func targetAddr(t *plan.Target) string {
	return transport.Address(t.Host(), t.Protocol())
}

// buildCopySets groups targets into copy sets and orders each set: workspace
// targets first, then hosts down reports reachable, then by protocolRank, then
// by center ID and host address so the order is total. Down remote copies stay
// in the set, last; walkCopySet skips them and reports each as ErrHostDown.
//
// Sets keep the order in which their first target appears in targets. The
// planner emits local offerings first, so a set holding an on-disk copy is
// walked, and its results ranked, ahead of remote-only sets at equal rank.
// down may be nil, which treats every host as reachable.
func buildCopySets(targets []plan.Target, down func(addr string) bool) []copySet {
	isDown := func(string) bool { return false }
	if down != nil {
		isDown = down
	}

	index := map[string]int{}
	var sets []copySet
	for i := range targets {
		t := &targets[i]
		if t.Dir == "" {
			continue
		}
		key := copySetKey(t)
		j, ok := index[key]
		if !ok {
			j = len(sets)
			index[key] = j
			sets = append(sets, copySet{})
		}
		sets[j].targets = append(sets[j].targets, t)
	}

	for _, s := range sets {
		// Results are not available yet, so rank each target's transport the
		// way Rank would rank a file found through it.
		rank := func(t *plan.Target) int {
			return protocolRank(Result{Local: t.Offering.Local, Protocol: t.Protocol()})
		}
		sort.SliceStable(s.targets, func(i, j int) bool {
			a, b := s.targets[i], s.targets[j]
			if a.Offering.Local != b.Offering.Local {
				return a.Offering.Local
			}
			if x, y := isDown(targetAddr(a)), isDown(targetAddr(b)); x != y {
				return !x
			}
			if x, y := rank(a), rank(b); x != y {
				return x < y
			}
			if a.Offering.Center != b.Offering.Center {
				return a.Offering.Center < b.Offering.Center
			}
			return targetAddr(a) < targetAddr(b)
		})
	}
	return sets
}
