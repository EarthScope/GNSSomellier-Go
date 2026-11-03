package spec

import (
	"fmt"
	"io/fs"
)

// File formats (format_spec.yaml). Python: specifications/format.

// FormatVariant is a leaf format binding: an ordered field list plus a filename
// template.
type FormatVariant struct {
	Name     Str            `yaml:"name"`
	Version  Str            `yaml:"version"`
	Variant  Str            `yaml:"variant"`
	Params   []FormatFldRef `yaml:"parameters"`
	Filename Str            `yaml:"filename"`
}

// FormatFldRef references a field, optionally overriding its pattern.
type FormatFldRef struct {
	Name    string `yaml:"name"`
	Pattern string `yaml:"pattern"`
	Desc    string `yaml:"description"`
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

// LoadFormats reads format_spec.yaml.
func LoadFormats(fsys fs.FS, name string) (*FormatSpec, error) {
	raw := map[string]Format{}
	if err := readYAMLFS(fsys, name, &raw); err != nil {
		return nil, err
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
