package specifications

import (
	"fmt"
	"io/fs"
)

// Analysis centers and the products they offer (centers/*.yaml); their
// servers are in server.go. Python: specifications/remote.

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
	// Pos is where the product's list item sits in its file.
	Pos Pos `yaml:"-"`
}

// IsAvailable reports the offering's availability, defaulting to true when the
// key is absent (matching the Python model default).
func (c CenterProduct) IsAvailable() bool { return c.Available == nil || *c.Available }

// CenterSpec is one center YAML file.
type CenterSpec struct {
	ID       string          `yaml:"id"`
	Extends  string          `yaml:"extends"`
	Name     string          `yaml:"name"`
	Desc     string          `yaml:"description"`
	Website  string          `yaml:"website"`
	Servers  []Server        `yaml:"servers"`
	Products []CenterProduct `yaml:"products"`
	Source   string          `yaml:"-"`
	// Pos is the file's position; a center is a whole file, so Line is 1.
	Pos Pos `yaml:"-"`
}

// LoadCenter reads one centers/*.yaml file.
func LoadCenter(fsys fs.FS, name string) (*CenterSpec, error) {
	var s CenterSpec
	_, root, err := readYAMLFS(fsys, name, &s)
	if err != nil {
		return nil, err
	}
	s.Pos = Pos{File: name, Line: 1}
	for i, l := range itemLines(nodeValue(root, "servers")) {
		if i < len(s.Servers) {
			s.Servers[i].Pos = Pos{File: name, Line: l}
		}
	}
	for i, l := range itemLines(nodeValue(root, "products")) {
		if i < len(s.Products) {
			s.Products[i].Pos = Pos{File: name, Line: l}
		}
	}
	if (s.ID == "") == (s.Extends == "") {
		return nil, fmt.Errorf("%s: a center needs exactly one of id and extends", name)
	}
	s.Source = name
	return &s, nil
}
