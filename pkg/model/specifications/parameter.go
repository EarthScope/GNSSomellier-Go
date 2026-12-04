package specifications

import (
	"fmt"
	"io/fs"
	"regexp"
)

// Field parameters (meta_spec.yaml). Python: specifications/parameters.
//
// Parameter is the root of the spec hierarchy. A format variant references the
// parameters its filenames use (FieldRef) and may override their pattern and
// description; pkg/model/catalog compiles the references against the declarations.

// Parameter is one field declaration.
type Parameter struct {
	// Name is the field's code, such as "TTT". It is the entry's key.
	Name string `yaml:"name"`
	// Pattern is the regular expression a value of the field matches, such as
	// "[A-Z]{3}".
	Pattern string `yaml:"pattern"`
	// Description is free text for people.
	Description string `yaml:"description"`
	// Pos is where the declaration sits in its file.
	Pos Pos `yaml:"-"`
	// Derivation is "enum" or "computed". Only the parameter spec sets it.
	Derivation string `yaml:"-"`
}

// FieldRef is a format variant's reference to a declared parameter. A
// non-empty Pattern or Description overrides the declaration's for that
// variant.
type FieldRef struct {
	// Name is the declared field referred to, such as "AAA".
	Name string `yaml:"name"`
	// Pattern, when set, replaces the field's declared pattern for this
	// variant.
	Pattern string `yaml:"pattern"`
	// Description, when set, replaces the field's declared description for
	// this variant.
	Description string `yaml:"description"`
	// Pos is where the reference sits in its file; zero when unknown.
	Pos Pos `yaml:"-"`
}

// regexMeta detects a constraint value that is a pattern rather than a literal.
var regexMeta = regexp.MustCompile(`[\[\]\\(){}|*+?^$]`)

// IsPattern reports whether a constraint value is a regex pattern rather than
// a literal.
func IsPattern(v string) bool { return regexMeta.MatchString(v) }

// ParameterSpec is a whole parameter spec file.
type ParameterSpec struct {
	// Parameters are the file's fields, sorted by name.
	Parameters []Parameter
	// Source is the file the spec was read from.
	Source string
}

// LoadParameters reads meta_spec.yaml.
//
// The file's shape is unusual: each field maps to a *sequence* of single-key
// mappings rather than one mapping, e.g.
//
//	DDD:
//	  - pattern: "\\d{3}"
//	  - description: 3-digit day of year
//	  - derivation: computed
//
// Readable names for a field and its values are not declared here; they have
// a spec of their own (LoadQueryNames).
//
// so the entries are merged in order, as the Python loader's kw.update(entry)
// loop does. Unlike that loop, a key given twice in one field is an error
// rather than last-write-wins.
func LoadParameters(fsys fs.FS, src string) (*ParameterSpec, error) {
	raw := map[string][]map[string]Str{}
	_, root, err := readYAMLFS(fsys, src, &raw)
	if err != nil {
		return nil, err
	}
	lines := keyLines(root)
	out := &ParameterSpec{Source: src}
	for _, name := range sortedKeys(raw) {
		p := Parameter{Name: name, Pos: Pos{File: src, Line: lines[name]}}
		seen := map[string]bool{}
		for _, entry := range raw[name] {
			for k, v := range entry {
				// The entries merge in order, so a repeated key would
				// silently replace the earlier value.
				if seen[k] {
					return nil, fmt.Errorf("%s: %s: key %q given more than once", p.Pos, name, k)
				}
				seen[k] = true
				switch k {
				case "pattern":
					p.Pattern = string(v)
				case "description":
					p.Description = string(v)
				case "derivation":
					p.Derivation = string(v)
				default:
					return nil, fmt.Errorf("%s: %s: unknown key %q (want pattern, description or derivation)", src, name, k)
				}
			}
		}
		out.Parameters = append(out.Parameters, p)
	}
	if len(out.Parameters) == 0 {
		return nil, fmt.Errorf("%s: no parameters declared", src)
	}
	return out, nil
}
