package catalog

import (
	"fmt"
	"sort"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/spec"
	"github.com/EarthScope/GNSSomellier-Go/internal/tmpl"
)

// ComputeFn derives a field value from a processing date.
type ComputeFn func(time.Time) string

// Field is one metadata field declaration: a regex pattern that describes the
// values it can take, plus — for date-derived fields — a function that computes
// the value for a given date.
type Field struct {
	Name    string
	Pattern string
	Desc    string
	Compute ComputeFn
}

// Computed reports whether the field is derived from the processing date.
func (f Field) Computed() bool { return f.Compute != nil }

// Fields is an immutable registry of field declarations. It is safe for
// concurrent use once built.
type Fields struct {
	byName map[string]Field
	names  []string
	// computed is the subset with a Compute function, cached to keep Bind off
	// the map-iteration path.
	computed []Field
}

// NewFields builds a registry from one or more parameter specs. Later specs
// override earlier ones on name collision.
func NewFields(specs ...*spec.ParamSpec) (*Fields, error) {
	f := &Fields{byName: make(map[string]Field)}
	for _, s := range specs {
		for _, p := range s.Params {
			f.byName[p.Name] = Field{Name: p.Name, Pattern: p.Pattern, Desc: p.Desc}
		}
	}
	// Attach the date-derived compute functions. A spec may declare
	// derivation: computed without us having an implementation, which is a spec
	// error worth failing on rather than silently treating as an enum.
	for name, fn := range computeFns {
		fl, ok := f.byName[name]
		if !ok {
			continue // implementation exists for a field this spec set omits
		}
		fl.Compute = fn
		f.byName[name] = fl
	}
	for _, s := range specs {
		for _, p := range s.Params {
			if p.Derivation == "computed" && f.byName[p.Name].Compute == nil {
				return nil, fmt.Errorf("%s: field %s is declared computed but has no compute function", s.Source, p.Name)
			}
		}
	}
	for name, fl := range f.byName {
		f.names = append(f.names, name)
		if fl.Compute != nil {
			f.computed = append(f.computed, fl)
		}
	}
	sort.Strings(f.names)
	sort.Slice(f.computed, func(i, j int) bool { return f.computed[i].Name < f.computed[j].Name })
	if len(f.byName) == 0 {
		return nil, fmt.Errorf("no fields declared")
	}
	return f, nil
}

// Get returns a field declaration.
func (f *Fields) Get(name string) (Field, bool) {
	fl, ok := f.byName[name]
	return fl, ok
}

// Pattern returns the regex for a field, or "" when the field is unknown.
func (f *Fields) Pattern(name string) string { return f.byName[name].Pattern }

// Names returns every declared field name, sorted.
func (f *Fields) Names() []string { return f.names }

// Bind evaluates every computed field for t and returns the result.
//
// The Python code recomputes these per product template per search target,
// inside SearchPlanner.get and again inside interpolate. Here it is one map per
// date, shared by every target planned for that date.
func (f *Fields) Bind(t time.Time) tmpl.Values {
	t = t.UTC()
	v := make(tmpl.Values, len(f.computed))
	for _, fl := range f.computed {
		v[fl.Name] = fl.Compute(t)
	}
	return v
}

// ---------------------------------------------------------------------------
// Date-derived field implementations.
//
// These mirror utilities/metadata_funcs.py exactly, including the distinction
// between MONTH (calendar month) and MM (minute-of-hour), which share a "%m"-ish
// look but are different fields.
// ---------------------------------------------------------------------------

// gpsEpoch is the GPS time origin used for week numbering.
var gpsEpoch = time.Date(1980, time.January, 6, 0, 0, 0, 0, time.UTC)

var computeFns = map[string]ComputeFn{
	"DDD":      func(t time.Time) string { return fmt.Sprintf("%03d", t.YearDay()) },
	"GPSWEEK":  gpsWeek,
	"YYYY":     func(t time.Time) string { return fmt.Sprintf("%04d", t.Year()) },
	"DAY":      func(t time.Time) string { return fmt.Sprintf("%02d", t.Day()) },
	"MONTH":    func(t time.Time) string { return fmt.Sprintf("%02d", int(t.Month())) },
	"YY":       func(t time.Time) string { return fmt.Sprintf("%02d", t.Year()%100) },
	"HH":       func(t time.Time) string { return fmt.Sprintf("%02d", t.Hour()) },
	"MM":       func(t time.Time) string { return fmt.Sprintf("%02d", t.Minute()) },
	"REFFRAME": refFrame,
}

func gpsWeek(t time.Time) string {
	// Truncate to whole days before dividing, so a mid-day timestamp cannot
	// round the week up.
	days := int(t.Truncate(24*time.Hour).Sub(gpsEpoch).Hours() / 24)
	return fmt.Sprintf("%d", days/7)
}

// refFrameChange records when each IGS ANTEX reference frame took effect,
// newest first.
var refFrameChange = []struct {
	from  time.Time
	frame string
}{
	{time.Date(2022, time.November, 27, 0, 0, 0, 0, time.UTC), "igs20"},
	{time.Date(2017, time.January, 29, 0, 0, 0, 0, time.UTC), "igs14"},
	{time.Date(2011, time.April, 17, 0, 0, 0, 0, time.UTC), "igs08"},
	{time.Date(2006, time.November, 5, 0, 0, 0, 0, time.UTC), "igs05"},
}

func refFrame(t time.Time) string {
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	for _, c := range refFrameChange {
		if !day.Before(c.from) {
			return c.frame
		}
	}
	return ""
}
