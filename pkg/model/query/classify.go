package query

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/template"
)

// Classifier works out which product a filename is, the reverse of planning:
// a Planner goes from "ORBIT on this date" to a filename pattern, and a
// Classifier goes from a filename to "an ORBIT, rapid, from WUM". It needs no
// date and contacts nothing. It is safe for concurrent use.
type Classifier struct {
	entries []classEntry
}

type classEntry struct {
	rx      *regexp.Regexp
	product catalog.Product
	pins    map[string]string
	weight  int
}

// Match is what a filename was classified as.
type Match struct {
	// Product is the product variant whose filename pattern matched.
	Product catalog.Product
	// Values holds the product's pinned field values and those recovered
	// from the filename.
	Values map[string]string
}

// NewClassifier compiles one anchored pattern per product variant in cat.
//
// A variant's pinned values appear in its pattern as literals, not capture
// groups, so a WUM orbit filename does not classify as some other product
// that shares the same generic field layout.
//
// Patterns are tried longest first, by the length of the filename template
// with pins substituted, so the most specific variant wins. Weighing the raw
// template would tie every product that derives from one format (ORBIT, CLOCK
// and ATTOBX share a template) and pick between them arbitrarily.
func NewClassifier(cat *catalog.Catalog) (*Classifier, error) {
	c := &Classifier{}
	for _, id := range cat.Products() {
		for _, p := range cat.Product(id) {
			pins := p.Pins()
			filename := p.Filename()
			rx, err := filename.Regex(template.Values(pins), p.Pattern)
			if err != nil {
				return nil, fmt.Errorf("product %s: filename %q does not compile: %w", p.Key(), filename.Raw(), err)
			}
			specific, _ := filename.Render(template.Values(pins))
			c.entries = append(c.entries, classEntry{rx: rx, product: p, pins: pins, weight: len(specific)})
		}
	}
	sort.SliceStable(c.entries, func(i, j int) bool { return c.entries[i].weight > c.entries[j].weight })
	return c, nil
}

// Classify parses a product filename back into its product variant and field
// values. Any leading directory is ignored.
//
// constraints, when non-empty, reject a candidate whose pinned or recovered
// values disagree with them.
func (c *Classifier) Classify(filename string, constraints map[string]string) (Match, bool) {
	name := filename
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	for _, e := range c.entries {
		if disagrees(e.pins, constraints) {
			continue
		}
		got := template.Extract(e.rx, name)
		if got == nil || disagrees(got, constraints) {
			continue
		}
		values := make(map[string]string, len(got)+len(e.pins))
		for k, v := range e.pins {
			values[k] = v
		}
		for k, v := range got {
			values[k] = v
		}
		return Match{Product: e.product, Values: values}, true
	}
	return Match{}, false
}

// disagrees reports whether have and want conflict on any shared key.
func disagrees(have, want map[string]string) bool {
	for k, w := range want {
		if h, ok := have[k]; ok && h != w {
			return true
		}
	}
	return false
}
