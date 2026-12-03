package specifications

import (
	"fmt"
	"io/fs"
)

// Query names (query/query_spec.yaml): readable names for parameters and
// their values. This spec is local to the Go implementation.

// QueryName binds one readable name to one parameter.
type QueryName struct {
	// Name is the readable name, such as "prodquality". It is the entry's key.
	Name string `yaml:"-"`
	// Field is the parameter the name stands for, such as "TTT".
	Field string `yaml:"field"`
	// Desc is free text for people.
	Desc string `yaml:"description"`
	// Values gives readable names to some of the parameter's values: FINAL
	// for FIN.
	Values map[string]Str `yaml:"values"`
	// Pos is where the entry sits in its file.
	Pos Pos `yaml:"-"`
}

// QuerySpec is a whole query-names file.
type QuerySpec struct {
	// Names are the file's readable names, sorted.
	Names []QueryName
	// Source is the file the spec was read from.
	Source string
}

// LoadQueryNames reads a query-names file:
//
//	names:
//	  prodquality:
//	    field: TTT
//	    values: {FINAL: FIN, RAPID: RAP, ULTRA: ULT}
func LoadQueryNames(fsys fs.FS, src string) (*QuerySpec, error) {
	var raw struct {
		Names map[string]QueryName `yaml:"names"`
	}
	_, root, err := readYAMLFS(fsys, src, &raw)
	if err != nil {
		return nil, err
	}
	var lines map[string]int
	if root != nil {
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value == "names" {
				lines = keyLines(root.Content[i+1])
			}
		}
	}
	out := &QuerySpec{Source: src}
	for _, name := range sortedKeys(raw.Names) {
		n := raw.Names[name]
		n.Name = name
		n.Pos = Pos{File: src, Line: lines[name]}
		if n.Field == "" {
			return nil, fmt.Errorf("%s: %s: missing field", n.Pos, name)
		}
		out.Names = append(out.Names, n)
	}
	return out, nil
}
