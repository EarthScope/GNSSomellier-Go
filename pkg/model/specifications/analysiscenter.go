package specifications

import (
	"fmt"
	"io/fs"
)

// Analysis centers and the products they offer (centers/*.yaml); their
// servers are in server.go. Python: specifications/remote.

// Pin assigns a value (or a pattern override) to a field for one offering.
type Pin struct {
	// Name is the field being set, such as "AAA".
	Name string `yaml:"name"`
	// Value is the value the offering has for the field, such as "COD". A field
	// may be pinned several times to offer several values.
	Value Str `yaml:"value"`
	// Pattern, when set in place of Value, narrows the field to a regular
	// expression for this offering.
	Pattern string `yaml:"pattern"`
}

// PathPattern is the "{pattern: ...}" wrapper the center specs use for
// directories.
type PathPattern struct {
	// Pattern is the directory template, such as "gnss/products/{GPSWEEK}/".
	Pattern string `yaml:"pattern"`
}

// CenterProduct is one product offering hosted by a center.
type CenterProduct struct {
	// ID names the offering within its center, such as "cddis_orbit".
	ID string `yaml:"id"`
	// ProductID is the product offered, by its name in the product spec, such
	// as "ORBIT". YAML key: product_name.
	ProductID Str `yaml:"product_name"`
	// ServerID is the server the files are on, by its ID in the same center.
	ServerID string `yaml:"server_id"`
	// Available is false to switch the offering off without deleting it. Nil,
	// the key being absent, means available; see IsAvailable.
	Available *bool `yaml:"available"`
	// Desc is free text for people.
	Desc string `yaml:"description"`
	// Versions limits the offering to these versions of the product's format.
	// Empty means all. YAML key: product_version, a string or a list.
	Versions StrList `yaml:"product_version"`
	// Pins are the field values the offering serves. YAML key: parameters.
	Pins []Pin `yaml:"parameters"`
	// Directory is where the files are on the server, as a template.
	Directory PathPattern `yaml:"directory"`
	// Checksum is the digest the center publishes for the file, when it pins
	// one.
	Checksum string `yaml:"checksum"`
	// Pos is where the product's list item sits in its file.
	Pos Pos `yaml:"-"`
}

// IsAvailable reports the offering's availability, defaulting to true when the
// key is absent (matching the Python model default).
func (c CenterProduct) IsAvailable() bool { return c.Available == nil || *c.Available }

// CenterSpec is one center YAML file.
type CenterSpec struct {
	// ID is the center's short name, such as "CDDIS". A file has either ID,
	// to declare a center, or Extends, to add to one.
	ID string `yaml:"id"`
	// Extends is the ID of a center declared in another file, which this file
	// adds servers or products to.
	Extends string `yaml:"extends"`
	// Name is the center's full name.
	Name string `yaml:"name"`
	// Desc is free text for people.
	Desc string `yaml:"description"`
	// Website is the center's home page.
	Website string `yaml:"website"`
	// Servers are the endpoints the center serves files from.
	Servers []Server `yaml:"servers"`
	// Products are the center's offerings.
	Products []CenterProduct `yaml:"products"`
	// Source is the file the spec was read from.
	Source string `yaml:"-"`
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
