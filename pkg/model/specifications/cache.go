package specifications

import (
	"fmt"
	"io/fs"
)

// Cache layouts: where products are stored on disk or in a bucket
// (cache/*.yaml). Python: specifications/local, in local/*.yaml.

// CacheCollection is a group of products stored under one directory template.
type CacheCollection struct {
	Directory string  `yaml:"directory"`
	Temporal  string  `yaml:"temporal"`
	Desc      string  `yaml:"description"`
	Items     StrList `yaml:"items"`
	// KeepCompressed stores .gz products as published instead of expanding
	// them, for tools that read the archive directly.
	KeepCompressed bool `yaml:"keep_compressed"`
	// Pos is where the collection's key sits in its file.
	Pos Pos `yaml:"-"`
}

// CacheSpec describes an on-disk (or in-bucket) layout.
type CacheSpec struct {
	Name        string                     `yaml:"name"`
	Desc        string                     `yaml:"description"`
	Collections map[string]CacheCollection `yaml:"collections"`
	Source      string                     `yaml:"-"`
}

// LoadCache reads one cache layout YAML file (cache/*.yaml).
func LoadCache(fsys fs.FS, name string) (*CacheSpec, error) {
	var s CacheSpec
	_, root, err := readYAMLFS(fsys, name, &s)
	if err != nil {
		return nil, err
	}
	lines := keyLines(nodeValue(root, "collections"))
	for k, c := range s.Collections {
		c.Pos = Pos{File: name, Line: lines[k]}
		s.Collections[k] = c
	}
	if s.Name == "" {
		return nil, fmt.Errorf("%s: cache spec is missing a name", name)
	}
	s.Source = name
	return &s, nil
}
