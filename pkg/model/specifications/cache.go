package specifications

import (
	"fmt"
	"io/fs"
)

// Cache layouts: where products are stored on disk or in a bucket
// (cache/*.yaml). Python: specifications/local, in local/*.yaml.

// CacheCollection is a group of products stored under one directory template.
type CacheCollection struct {
	// Directory is where the collection's products are stored, as a template
	// relative to the cache root, such as "{YYYY}/{DDD}/products".
	Directory string `yaml:"directory"`
	// Temporal says how often the products change: "daily", "hourly" or
	// "static".
	Temporal string `yaml:"temporal"`
	// Desc is free text for people.
	Desc string `yaml:"description"`
	// Items are the products stored in this collection, by name.
	Items StrList `yaml:"items"`
	// KeepCompressed stores .gz products as published instead of expanding
	// them, for tools that read the archive directly.
	KeepCompressed bool `yaml:"keep_compressed"`
	// Pos is where the collection's key sits in its file.
	Pos Pos `yaml:"-"`
}

// CacheSpec describes an on-disk (or in-bucket) layout.
type CacheSpec struct {
	// Name identifies the layout.
	Name string `yaml:"name"`
	// Desc is free text for people.
	Desc string `yaml:"description"`
	// Collections are the layout's groups of products, by collection name.
	Collections map[string]CacheCollection `yaml:"collections"`
	// Source is the file the spec was read from.
	Source string `yaml:"-"`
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
