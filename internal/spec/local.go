package spec

import (
	"fmt"
	"io/fs"
	"path"
	"sort"
)

// Local storage layouts (local/*.yaml). Python: specifications/local.

// Collection is a group of products stored under one directory template.
type Collection struct {
	Directory string  `yaml:"directory"`
	Temporal  string  `yaml:"temporal"`
	Desc      string  `yaml:"description"`
	Items     StrList `yaml:"items"`
}

// LocalSpec describes an on-disk (or in-bucket) layout.
type LocalSpec struct {
	Name        string                `yaml:"name"`
	Desc        string                `yaml:"description"`
	Collections map[string]Collection `yaml:"collections"`
	Source      string                `yaml:"-"`
}

// LoadLocal reads one local layout YAML file.
func LoadLocal(fsys fs.FS, name string) (*LocalSpec, error) {
	var s LocalSpec
	if err := readYAMLFS(fsys, name, &s); err != nil {
		return nil, err
	}
	if s.Name == "" {
		return nil, fmt.Errorf("%s: local spec is missing a name", name)
	}
	s.Source = name
	return &s, nil
}

// LoadLocalDir reads every *.yaml in dir, sorted by filename. A missing or
// empty directory yields an empty slice: local layouts are optional.
func LoadLocalDir(fsys fs.FS, dir string) ([]*LocalSpec, error) {
	paths, err := fs.Glob(fsys, path.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	out := make([]*LocalSpec, 0, len(paths))
	for _, p := range paths {
		s, err := LoadLocal(fsys, p)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}
