// Package template compiles "{FIELD}"-style path templates once and renders or
// matches them many times.
//
// This replaces four separate mechanisms in the Python implementation:
//
//	PathTemplate.derive          repeated str.replace over a mutable pattern
//	PathTemplate.to_regex        ad-hoc re.split token walk
//	ParameterCatalog.interpolate a second, subtly different substituter
//	infer_from_regex             reverse-engineering a regex to recover values
//
// The last one is the important gain. Python renders a template into a string
// where each unresolved field has been replaced by its *regex pattern*, then
// later tries to recover which substring came from which field by searching for
// the pattern text again. Here the compiled form keeps the field boundaries, so
// Regex emits real named capture groups and recovering values is a plain
// FindStringSubmatch.
package template

import (
	"regexp"
	"slices"
	"strings"
)

// A chunk is either a literal run of text or a single field reference.
type chunk struct {
	lit   string // set when field == ""
	field string
}

// Template is a compiled path template. It is immutable and safe for
// concurrent use.
type Template struct {
	raw    string
	chunks []chunk
	fields []string // unique, in order of first appearance
}

// Binder resolves field names to concrete values.
type Binder interface {
	Lookup(field string) (string, bool)
}

// Values is the simplest Binder: a plain map.
type Values map[string]string

// Lookup implements Binder.
func (v Values) Lookup(field string) (string, bool) {
	s, ok := v[field]
	return s, ok
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

// Compile parses raw into a Template. A template with no placeholders is
// still valid; it renders to itself.
func Compile(raw string) Template {
	t := Template{raw: raw}
	seen := map[string]bool{}
	last := 0
	for _, m := range placeholder.FindAllStringSubmatchIndex(raw, -1) {
		if m[0] > last {
			t.chunks = append(t.chunks, chunk{lit: raw[last:m[0]]})
		}
		name := raw[m[2]:m[3]]
		t.chunks = append(t.chunks, chunk{field: name})
		if !seen[name] {
			seen[name] = true
			t.fields = append(t.fields, name)
		}
		last = m[1]
	}
	if last < len(raw) {
		t.chunks = append(t.chunks, chunk{lit: raw[last:]})
	}
	return t
}

// Raw returns the original template string.
func (t Template) Raw() string { return t.raw }

// Fields returns the field names referenced by the template, in order of first
// appearance, without duplicates. The result is a copy.
func (t Template) Fields() []string { return slices.Clone(t.fields) }

// IsZero reports whether the template was never compiled from a string.
func (t Template) IsZero() bool { return t.raw == "" && t.chunks == nil }

// Render substitutes every field from b. The second return value reports
// whether every field was bound; when false the output has unresolved fields
// left as literal "{FIELD}" text, matching the passthrough behaviour the Python
// code gets from _PassthroughDict.
func (t Template) Render(b Binder) (string, bool) {
	if len(t.chunks) == 0 {
		return t.raw, true
	}
	var sb strings.Builder
	sb.Grow(len(t.raw) + 16)
	complete := true
	for _, c := range t.chunks {
		if c.field == "" {
			sb.WriteString(c.lit)
			continue
		}
		if v, ok := b.Lookup(c.field); ok {
			sb.WriteString(v)
		} else {
			complete = false
			sb.WriteByte('{')
			sb.WriteString(c.field)
			sb.WriteByte('}')
		}
	}
	return sb.String(), complete
}

// CompressionSuffixes are the suffixes a file may carry on top of the name its
// template gives: a server usually publishes a product compressed, and a
// local copy is usually expanded.
var CompressionSuffixes = []string{".gz", ".Z", ".bz2", ".zip"}

// compressionRegex matches one optional compression suffix.
var compressionRegex = func() string {
	alts := make([]string, len(CompressionSuffixes))
	for i, s := range CompressionSuffixes {
		alts[i] = regexp.QuoteMeta(s)
	}
	return `(?:` + strings.Join(alts, "|") + `)?`
}()

// body returns the template's chunks without a trailing ".*". Specs write
// that as an "any compression suffix" marker; Regex and Prefix allow a
// compression suffix on every name, so the marker itself adds nothing.
func (t Template) body() []chunk {
	n := len(t.chunks)
	if n == 0 || t.chunks[n-1].field != "" || !strings.HasSuffix(t.chunks[n-1].lit, ".*") {
		return t.chunks
	}
	out := slices.Clone(t.chunks)
	if out[n-1].lit = strings.TrimSuffix(out[n-1].lit, ".*"); out[n-1].lit == "" {
		out = out[:n-1]
	}
	return out
}

// Regex builds an anchored matcher for the template: the whole name must be
// what the template gives, optionally followed by one of CompressionSuffixes.
// So "X.SP3" matches "X.SP3" and "X.SP3.gz", and neither "X.SP3_V2" nor
// "X.SP3.gz.part".
//
// A field bound by b becomes its literal (quoted) value. An unbound field
// becomes a named capture group using pattern(field); a field whose pattern is
// empty falls back to ".+". Repeated field names capture only on first
// occurrence — later occurrences use a non-capturing group, since Go's regexp
// rejects duplicate group names.
//
// Literal text is quoted. A ".*" at the very end of a template is the specs'
// "any compression suffix" marker and is dropped, since every name already
// allows one; a ".*" anywhere else is kept as a wildcard.
func (t Template) Regex(b Binder, pattern func(field string) string) (*regexp.Regexp, error) {
	var sb strings.Builder
	sb.WriteString(`\A`)
	named := map[string]bool{}
	for _, c := range t.body() {
		if c.field == "" {
			sb.WriteString(quoteKeepDotStar(c.lit))
			continue
		}
		if b != nil {
			if v, ok := b.Lookup(c.field); ok {
				sb.WriteString(regexp.QuoteMeta(v))
				continue
			}
		}
		p := pattern(c.field)
		if p == "" {
			p = ".+"
		}
		if named[c.field] {
			sb.WriteString(`(?:` + p + `)`)
		} else {
			named[c.field] = true
			sb.WriteString(`(?P<` + c.field + `>` + p + `)`)
		}
	}
	sb.WriteString(compressionRegex)
	sb.WriteString(`\z`)
	return regexp.Compile(sb.String())
}

// Prefix returns the literal text that every name matching the template under
// b starts with: everything up to the first field b leaves unbound, or the
// first wildcard. whole reports that nothing follows it, so the prefix is the
// name the template gives: a matching file is called exactly that, or that
// plus one of CompressionSuffixes.
//
// It agrees with Regex: a string matches Regex(b, ...) only if it starts with
// the prefix.
func (t Template) Prefix(b Binder) (prefix string, whole bool) {
	if len(t.chunks) == 0 {
		return t.raw, true
	}
	var sb strings.Builder
	for _, c := range t.body() {
		if c.field != "" {
			v, ok := "", false
			if b != nil {
				v, ok = b.Lookup(c.field)
			}
			if !ok {
				return sb.String(), false
			}
			sb.WriteString(v)
			continue
		}
		if lit, _, wild := strings.Cut(c.lit, ".*"); wild {
			sb.WriteString(lit)
			return sb.String(), false
		}
		sb.WriteString(c.lit)
	}
	return sb.String(), true
}

// quoteKeepDotStar escapes lit for use in a regex while leaving any ".*"
// sequences as wildcards.
func quoteKeepDotStar(lit string) string {
	const sentinel = "\x00*\x00"
	if !strings.Contains(lit, ".*") {
		return regexp.QuoteMeta(lit)
	}
	q := regexp.QuoteMeta(strings.ReplaceAll(lit, ".*", sentinel))
	return strings.ReplaceAll(q, regexp.QuoteMeta(sentinel), ".*")
}

// Extract pulls field values out of s using a regex built by Regex. Only named
// groups that participated in the match are returned.
func Extract(rx *regexp.Regexp, s string) map[string]string {
	m := rx.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m)-1)
	for i, name := range rx.SubexpNames() {
		if name != "" && i < len(m) && m[i] != "" {
			out[name] = m[i]
		}
	}
	return out
}
