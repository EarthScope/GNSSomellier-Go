package query

import (
	"fmt"
	"strings"
	"time"
)

// Param is a named parameter of a query: a value whose type says what it
// means. A fluent builder takes Params where a bare value would be ambiguous:
//
//	.On(query.Date(day)).On(query.Quality("FINAL"))
//
// The parameters are Date and Quality.
type Param interface {
	// param marks the parameter types; there are no others.
	param()
}

// Date is the processing date.
type Date time.Time

// Time returns the date as a time.Time.
func (d Date) Time() time.Time { return time.Time(d) }

func (Date) param() {}

// Quality is the solution quality wanted: "FINAL", "RAPID" or "ULTRA", in any
// case. It is the TTT field under a readable name. The field's own
// three-letter codes ("FIN", "RAP", "ULT", or any other a center uses) are
// accepted as they are.
type Quality string

func (Quality) param() {}

// QualityField is the field a Quality filters.
const QualityField = "TTT"

// qualityCodes maps the readable names to the field's codes.
var qualityCodes = map[string]string{
	"FINAL": "FIN",
	"RAPID": "RAP",
	"ULTRA": "ULT", "ULTRARAPID": "ULT", "ULTRA-RAPID": "ULT", "ULTRA_RAPID": "ULT",
}

// Code returns the value of QualityField the quality stands for.
func (q Quality) Code() (string, error) {
	u := strings.ToUpper(strings.TrimSpace(string(q)))
	if code, ok := qualityCodes[u]; ok {
		return code, nil
	}
	if len(u) == 3 {
		return u, nil
	}
	return "", fmt.Errorf("query: unknown quality %q: want FINAL, RAPID, ULTRA or a three-letter code", string(q))
}
