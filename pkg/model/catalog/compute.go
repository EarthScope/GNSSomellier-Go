package catalog

import (
	"fmt"
	"time"
)

// ComputeFn derives a field value from a processing date.
type ComputeFn func(time.Time) string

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
