package spec

import (
	"fmt"
	"io/fs"
)

// Field parameters (meta_spec.yaml). Python: specifications/parameters.

// Param is one field declaration from the parameter spec.
type Param struct {
	Name       string
	Pattern    string
	Desc       string
	Derivation string // "enum" or "computed"
}

// ParamSpec is a whole parameter spec file.
type ParamSpec struct {
	Params []Param
	Source string
}

// LoadParams reads meta_spec.yaml.
//
// The file's shape is unusual: each field maps to a *sequence* of single-key
// mappings rather than one mapping, e.g.
//
//	DDD:
//	  - pattern: "\\d{3}"
//	  - description: 3-digit day of year
//	  - derivation: computed
//
// so the entries are merged in order, last write winning — the same thing the
// Python loader's kw.update(entry) loop does.
func LoadParams(fsys fs.FS, name string) (*ParamSpec, error) {
	raw := map[string][]map[string]Str{}
	if err := readYAMLFS(fsys, name, &raw); err != nil {
		return nil, err
	}
	out := &ParamSpec{Source: name}
	for _, name := range sortedKeys(raw) {
		p := Param{Name: name}
		for _, entry := range raw[name] {
			for k, v := range entry {
				switch k {
				case "pattern":
					p.Pattern = string(v)
				case "description":
					p.Desc = string(v)
				case "derivation":
					p.Derivation = string(v)
				}
			}
		}
		out.Params = append(out.Params, p)
	}
	if len(out.Params) == 0 {
		return nil, fmt.Errorf("%s: no parameters declared", name)
	}
	return out, nil
}
