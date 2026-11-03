package spec

import (
	"fmt"
	"io/fs"
)

// Products (product_spec.yaml). Python: specifications/products.

// ProductBinding binds a product name to one format variant, with constraints
// that pin or narrow fields.
type ProductBinding struct {
	Format      Str            `yaml:"format"`
	Version     Str            `yaml:"version"`
	Variant     Str            `yaml:"variant"`
	Constraints map[string]Str `yaml:"constraints"`
	Templates   StrList        `yaml:"file_templates"`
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

// LoadProducts reads product_spec.yaml.
func LoadProducts(fsys fs.FS, name string) (*ProductSpec, error) {
	var s ProductSpec
	if err := readYAMLFS(fsys, name, &s); err != nil {
		return nil, err
	}
	if len(s.Products) == 0 {
		return nil, fmt.Errorf("%s: no products declared", name)
	}
	s.Source = name
	return &s, nil
}
