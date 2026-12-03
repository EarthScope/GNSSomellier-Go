package specifications

import (
	"fmt"
	"io/fs"
)

// Products (products/*.yaml). Python: specifications/products.
//
// A product binds format variants; its constraints narrow or pin their
// parameters. pkg/model/catalog compiles the bindings.

// ProductBinding binds a product name to one format variant, with constraints
// that pin or narrow fields.
type ProductBinding struct {
	Format      Str            `yaml:"format"`
	Version     Str            `yaml:"version"`
	Variant     Str            `yaml:"variant"`
	Constraints map[string]Str `yaml:"constraints"`
	Templates   StrList        `yaml:"file_templates"`
	// Pos is where the binding's list item sits in its file.
	Pos Pos `yaml:"-"`
}

// ProductEntry is one named product and all the format variants that can
// satisfy it.
type ProductEntry struct {
	Desc     string           `yaml:"description"`
	Bindings []ProductBinding `yaml:"formats"`
}

// ProductSpec is a whole product spec file.
type ProductSpec struct {
	Name     Str                     `yaml:"name"`
	Products map[string]ProductEntry `yaml:"products"`
	Source   string                  `yaml:"-"`
}

// LoadProducts reads one product spec file.
func LoadProducts(fsys fs.FS, name string) (*ProductSpec, error) {
	var s ProductSpec
	_, root, err := readYAMLFS(fsys, name, &s)
	if err != nil {
		return nil, err
	}
	for id, e := range s.Products {
		_, en := nodeEntry(nodeValue(root, "products"), id)
		lines := itemLines(nodeValue(en, "formats"))
		for i := range e.Bindings {
			if i < len(lines) {
				e.Bindings[i].Pos = Pos{File: name, Line: lines[i]}
			}
		}
	}
	if len(s.Products) == 0 {
		return nil, fmt.Errorf("%s: no products declared", name)
	}
	s.Source = name
	return &s, nil
}
