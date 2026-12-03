package catalog

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

// Diagnostic is a compiler fault tied to the place in a spec file that caused
// it. It renders as "<pos>: <msg>".
type Diagnostic struct {
	// Pos is where in the spec files the problem is.
	Pos specifications.Pos
	// Msg says what is wrong.
	Msg string
}

// String renders the diagnostic as "<pos>: <msg>".
func (d Diagnostic) String() string {
	return d.Pos.String() + ": " + d.Msg
}

// Errorf builds a Diagnostic at the given position with a formatted message.
func Errorf(at specifications.Pos, format string, args ...any) Diagnostic {
	return Diagnostic{Pos: at, Msg: fmt.Sprintf(format, args...)}
}

// Diagnostics is an ordered collection of faults found while compiling specs.
type Diagnostics []Diagnostic

// Err returns nil when there are no diagnostics. Otherwise it returns an error
// whose message lists every entry, sorted by file and then line, one per line.
// The receiver is not reordered.
func (d Diagnostics) Err() error {
	if len(d) == 0 {
		return nil
	}
	sorted := slices.Clone(d)
	slices.SortStableFunc(sorted, func(a, b Diagnostic) int {
		if c := strings.Compare(a.Pos.File, b.Pos.File); c != 0 {
			return c
		}
		return a.Pos.Line - b.Pos.Line
	})
	lines := make([]string, len(sorted))
	for i, diag := range sorted {
		lines[i] = diag.String()
	}
	return errors.New(strings.Join(lines, "\n"))
}
