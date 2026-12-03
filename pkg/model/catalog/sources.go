package catalog

import (
	"fmt"
	"io/fs"
	"sort"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

// The Add methods decode spec files into a Sources, in the order they are
// called. Each decodes its file at once, strictly, so a malformed file fails
// at the call that added it. The checks that span files (a center naming a
// product, a layout naming a field) wait for Compile.

// AddParametersFS adds a parameter spec (meta_spec.yaml shape).
func (s *Sources) AddParametersFS(fsys fs.FS, name string) error {
	return s.addParameters(fsys, name, name)
}

// AddNamesFS adds a query-names spec (query_spec.yaml shape): readable names
// for parameters and their values.
func (s *Sources) AddNamesFS(fsys fs.FS, name string) error {
	return s.addNames(fsys, name, name)
}

// AddFormatsFS adds a format spec (format_spec.yaml shape).
func (s *Sources) AddFormatsFS(fsys fs.FS, name string) error {
	return s.addFormats(fsys, name, name)
}

// AddProductsFS adds a product spec (product_spec.yaml shape).
func (s *Sources) AddProductsFS(fsys fs.FS, name string) error {
	return s.addProducts(fsys, name, name)
}

// AddCenterFS adds one center spec, or an extension of one.
func (s *Sources) AddCenterFS(fsys fs.FS, name string) error {
	return s.addCenter(fsys, name, name)
}

// AddLayoutFS adds one local storage layout.
func (s *Sources) AddLayoutFS(fsys fs.FS, name string) error {
	return s.addLayout(fsys, name, name)
}

// AddTreeFS adds every spec file in a tree laid out like specs/: meta/*.yaml,
// query/*.yaml, formats/*.yaml, products/*.yaml, centers/*.yaml and
// cache/*.yaml. Every YAML file in a folder is read, in sorted order, as the
// kind of spec the folder holds; each folder is optional. Dependency specs are
// not part of a catalog: a dependencies/ directory in the tree is not read.
// label prefixes each file's name in Files and in errors.
func (s *Sources) AddTreeFS(fsys fs.FS, label string) error {
	type step struct {
		pattern string
		add     func(fs.FS, string, string) error
	}
	steps := []step{
		{"meta/*.yaml", s.addParameters},
		{"query/*.yaml", s.addNames},
		{"formats/*.yaml", s.addFormats},
		{"products/*.yaml", s.addProducts},
		{"centers/*.yaml", s.addCenter},
		{"cache/*.yaml", s.addLayout},
	}
	for _, s := range steps {
		names, err := fs.Glob(fsys, s.pattern)
		if err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		sort.Strings(names)
		for _, name := range names {
			if err := s.add(fsys, name, label+"/"+name); err != nil {
				return fmt.Errorf("%s: %w", label, err)
			}
		}
	}
	return nil
}

func (s *Sources) addParameters(fsys fs.FS, name, source string) error {
	spec, err := specifications.LoadParameters(fsys, name)
	if err != nil {
		return err
	}
	spec.Source = source
	for i := range spec.Parameters {
		spec.Parameters[i].Pos.File = source
	}
	s.Parameters = append(s.Parameters, spec)
	s.Files = append(s.Files, source)
	return nil
}

func (s *Sources) addNames(fsys fs.FS, name, source string) error {
	spec, err := specifications.LoadQueryNames(fsys, name)
	if err != nil {
		return err
	}
	spec.Source = source
	for i := range spec.Names {
		spec.Names[i].Pos.File = source
	}
	s.Names = append(s.Names, spec)
	s.Files = append(s.Files, source)
	return nil
}

func (s *Sources) addFormats(fsys fs.FS, name, source string) error {
	spec, err := specifications.LoadFormats(fsys, name)
	if err != nil {
		return err
	}
	spec.Source = source
	for _, f := range spec.Formats {
		for _, ver := range f.Versions {
			for k, v := range ver.Variants {
				v.Pos.File = source
				for i := range v.Parameters {
					v.Parameters[i].Pos.File = source
				}
				ver.Variants[k] = v
			}
		}
	}
	s.Formats = append(s.Formats, spec)
	s.Files = append(s.Files, source)
	return nil
}

func (s *Sources) addProducts(fsys fs.FS, name, source string) error {
	spec, err := specifications.LoadProducts(fsys, name)
	if err != nil {
		return err
	}
	spec.Source = source
	for _, e := range spec.Products {
		for i := range e.Bindings {
			e.Bindings[i].Pos.File = source
		}
	}
	s.Products = append(s.Products, spec)
	s.Files = append(s.Files, source)
	return nil
}

func (s *Sources) addCenter(fsys fs.FS, name, source string) error {
	spec, err := specifications.LoadCenter(fsys, name)
	if err != nil {
		return err
	}
	spec.Source = source
	spec.Pos.File = source
	for i := range spec.Servers {
		spec.Servers[i].Pos.File = source
	}
	for i := range spec.Products {
		spec.Products[i].Pos.File = source
	}
	s.Centers = append(s.Centers, spec)
	s.Files = append(s.Files, source)
	return nil
}

func (s *Sources) addLayout(fsys fs.FS, name, source string) error {
	spec, err := specifications.LoadCache(fsys, name)
	if err != nil {
		return err
	}
	spec.Source = source
	for k, c := range spec.Collections {
		c.Pos.File = source
		spec.Collections[k] = c
	}
	s.Layouts = append(s.Layouts, spec)
	s.Files = append(s.Files, source)
	return nil
}
