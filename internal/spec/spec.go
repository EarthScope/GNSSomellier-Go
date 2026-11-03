// Package spec decodes the bundled YAML specifications into plain structs.
//
// This layer does decoding and nothing else: no resolution, no template
// compilation, no cross-referencing. Everything it returns mirrors the YAML
// one-for-one so that a spec-authoring mistake surfaces here with a file and
// field name rather than three layers deeper.
//
// The YAML files themselves are unchanged from the Python packages. They are a
// vendored copy of gpm-specs (see the specs package), read through an fs.FS so
// the same loaders serve the embedded copy and an override directory.
package spec

import (
	"fmt"
	"io/fs"
	"sort"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Str accepts a YAML scalar that may be quoted or bare and always yields a
// string. Spec files are inconsistent about quoting version numbers ("2" vs 2),
// and Python's yaml.safe_load hid that behind str() calls at every use site.
type Str string

// UnmarshalYAML implements yaml.Unmarshaler.
func (s *Str) UnmarshalYAML(n *yaml.Node) error {
	var v any
	if err := n.Decode(&v); err != nil {
		return err
	}
	switch t := v.(type) {
	case nil:
		*s = ""
	case string:
		*s = Str(t)
	case int:
		*s = Str(strconv.Itoa(t))
	case float64:
		*s = Str(strconv.FormatFloat(t, 'g', -1, 64))
	case bool:
		*s = Str(strconv.FormatBool(t))
	default:
		return fmt.Errorf("line %d: cannot read %T as string", n.Line, v)
	}
	return nil
}

// StrList accepts a YAML scalar, a sequence, or null and always yields a slice.
// Several spec fields (product_version, most notably) are documented as
// "list[str] | str | None".
type StrList []string

// UnmarshalYAML implements yaml.Unmarshaler.
func (l *StrList) UnmarshalYAML(n *yaml.Node) error {
	if n.Tag == "!!null" {
		*l = nil
		return nil
	}
	if n.Kind == yaml.SequenceNode {
		var xs []Str
		if err := n.Decode(&xs); err != nil {
			return err
		}
		out := make(StrList, len(xs))
		for i, x := range xs {
			out[i] = string(x)
		}
		*l = out
		return nil
	}
	var one Str
	if err := n.Decode(&one); err != nil {
		return err
	}
	*l = StrList{string(one)}
	return nil
}

func readYAMLFS(fsys fs.FS, name string, dst any) error {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
