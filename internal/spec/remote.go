package spec

import (
	"fmt"
	"io/fs"
	"path"
	"sort"
)

// Analysis centers and their servers (centers/*.yaml). Python: specifications/remote.

// Server is one endpoint offered by a center.
type Server struct {
	ID       string `yaml:"id"`
	Name     string `yaml:"name"`
	Hostname string `yaml:"hostname"`
	Protocol string `yaml:"protocol"`
	Auth     bool   `yaml:"auth_required"`
	Desc     string `yaml:"description"`
}

// Pin assigns a value (or a pattern override) to a field for one offering.
type Pin struct {
	Name    string `yaml:"name"`
	Value   Str    `yaml:"value"`
	Pattern string `yaml:"pattern"`
}

// PathPattern is the "{pattern: ...}" wrapper the center specs use for
// directories.
type PathPattern struct {
	Pattern string `yaml:"pattern"`
}

// CenterProduct is one product offering hosted by a center.
type CenterProduct struct {
	ID        string      `yaml:"id"`
	ProductID Str         `yaml:"product_name"`
	ServerID  string      `yaml:"server_id"`
	Available *bool       `yaml:"available"`
	Desc      string      `yaml:"description"`
	Versions  StrList     `yaml:"product_version"`
	Pins      []Pin       `yaml:"parameters"`
	Directory PathPattern `yaml:"directory"`
	Checksum  string      `yaml:"checksum"`
}

// IsAvailable reports the offering's availability, defaulting to true when the
// key is absent (matching the Python model default).
func (c CenterProduct) IsAvailable() bool { return c.Available == nil || *c.Available }

// CenterSpec is one center YAML file.
type CenterSpec struct {
	ID       string          `yaml:"id"`
	Name     string          `yaml:"name"`
	Desc     string          `yaml:"description"`
	Website  string          `yaml:"website"`
	Servers  []Server        `yaml:"servers"`
	Products []CenterProduct `yaml:"products"`
	Source   string          `yaml:"-"`
}

// LoadCenter reads one centers/*.yaml file.
func LoadCenter(fsys fs.FS, name string) (*CenterSpec, error) {
	var s CenterSpec
	if err := readYAMLFS(fsys, name, &s); err != nil {
		return nil, err
	}
	if s.ID == "" {
		return nil, fmt.Errorf("%s: center is missing an id", name)
	}
	s.Source = name
	return &s, nil
}

// LoadCenterDir reads every *.yaml in dir, sorted by filename so that catalog
// construction is deterministic.
func LoadCenterDir(fsys fs.FS, dir string) ([]*CenterSpec, error) {
	paths, err := fs.Glob(fsys, path.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	out := make([]*CenterSpec, 0, len(paths))
	for _, p := range paths {
		s, err := LoadCenter(fsys, p)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no center specs found", dir)
	}
	return out, nil
}
