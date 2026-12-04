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
	// Format is the format the product's files are in, by name.
	Format Str `yaml:"format"`
	// Version is the version of that format.
	Version Str `yaml:"version"`
	// Variant is the variant of that version.
	Variant Str `yaml:"variant"`
	// Constraints fix or narrow fields of the filename for this product. A
	// value is a literal ("ORB") or a regular expression ("0[12]D").
	Constraints map[string]Str `yaml:"constraints"`
	// Templates lists filename templates to use in place of the variant's own.
	// YAML key: file_templates.
	Templates StrList `yaml:"file_templates"`
	// Pos is where the binding's list item sits in its file.
	Pos Pos `yaml:"-"`
}

// ProductEntry is one named product and all the format variants that can
// satisfy it.
type ProductEntry struct {
	// Desc is free text for people.
	Desc string `yaml:"description"`
	// Bindings are the file shapes the product comes in. YAML key: formats.
	Bindings []ProductBinding `yaml:"formats"`
}

// ProductSpec is a whole product spec file.
type ProductSpec struct {
	// Name identifies the file's set of products.
	Name Str `yaml:"name"`
	// Products are the file's products, by name, such as "ORBIT".
	Products map[string]ProductEntry `yaml:"products"`
	// Source is the file the spec was read from.
	Source string `yaml:"-"`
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
