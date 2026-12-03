package specifications

import (
	"fmt"
	"io/fs"
)

// File formats (formats/*.yaml). Python: specifications/format.
//
// Each entry under a variant's parameters names a declared Parameter and may
// override its pattern or description.

// FormatVariant is a leaf format binding: an ordered parameter list plus a
// filename template.
type FormatVariant struct {
	Format     Str        `yaml:"name"`
	Version    Str        `yaml:"version"`
	Variant    Str        `yaml:"variant"`
	Parameters []FieldRef `yaml:"parameters"`
	Filename   Str        `yaml:"filename"`
	// Pos is where the variant's key sits in its file.
	Pos Pos `yaml:"-"`
}

// FormatVersion groups variants under one format version.
type FormatVersion struct {
	Name     Str                      `yaml:"name"`
	Variants map[string]FormatVariant `yaml:"variants"`
}

// Format is a top-level format entry (RINEX, PRODUCT, TABLE, ...).
type Format struct {
	Name     Str                      `yaml:"name"`
	Versions map[string]FormatVersion `yaml:"versions"`
}

// FormatSpec is a whole format spec file.
type FormatSpec struct {
	Formats map[string]Format
	Source  string
}

// LoadFormats reads one format spec file.
func LoadFormats(fsys fs.FS, name string) (*FormatSpec, error) {
	raw := map[string]Format{}
	_, root, err := readYAMLFS(fsys, name, &raw)
	if err != nil {
		return nil, err
	}
	for fk, f := range raw {
		_, fn := nodeEntry(root, fk)
		for vk, ver := range f.Versions {
			_, vn := nodeEntry(nodeValue(fn, "versions"), vk)
			vlines := keyLines(nodeValue(vn, "variants"))
			for ik, v := range ver.Variants {
				v.Pos = Pos{File: name, Line: vlines[ik]}
				_, in := nodeEntry(nodeValue(vn, "variants"), ik)
				for i, l := range itemLines(nodeValue(in, "parameters")) {
					if i < len(v.Parameters) {
						v.Parameters[i].Pos = Pos{File: name, Line: l}
					}
				}
				ver.Variants[ik] = v
			}
		}
	}
	// Entries without a versions block are comments/metadata, not formats.
	for name, f := range raw {
		if len(f.Versions) == 0 {
			delete(raw, name)
		}
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%s: no formats declared", name)
	}
	return &FormatSpec{Formats: raw, Source: name}, nil
}
