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
	// Format is the name of the format the variant belongs to, such as
	// "PRODUCT". YAML key: name.
	Format Str `yaml:"name"`
	// Version is the format version the variant belongs to, such as "1".
	Version Str `yaml:"version"`
	// Variant is the variant's own name, such as "default".
	Variant Str `yaml:"variant"`
	// Parameters are the fields the filename uses, each optionally overriding
	// the field's declared pattern.
	Parameters []FieldRef `yaml:"parameters"`
	// Filename is the filename template, such as
	// "{AAA}{V}{PPP}{TTT}_{YYYY}{DDD}{HH}{MM}_{LEN}_{SMP}_{CNT}.{FMT}.*".
	Filename Str `yaml:"filename"`
	// Pos is where the variant's key sits in its file.
	Pos Pos `yaml:"-"`
}

// FormatVersion groups variants under one format version.
type FormatVersion struct {
	// Name is the version, such as "1".
	Name Str `yaml:"name"`
	// Variants are the version's filename shapes, by variant name.
	Variants map[string]FormatVariant `yaml:"variants"`
}

// Format is a top-level format entry (RINEX, PRODUCT, TABLE, ...).
type Format struct {
	// Name is the format's name, such as "PRODUCT" or "RINEX".
	Name Str `yaml:"name"`
	// Versions are the format's versions, by version name.
	Versions map[string]FormatVersion `yaml:"versions"`
}

// FormatSpec is a whole format spec file.
type FormatSpec struct {
	// Formats are the file's formats, by name.
	Formats map[string]Format
	// Source is the file the spec was read from.
	Source string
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
