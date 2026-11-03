// Package bundle loads the YAML specification data.
//
// The specs are a vendored copy of gpm-specs embedded in the binary (package
// specs), so a plain build works anywhere. Resolution order:
//
//  1. $GNSSOMMELIER_SPECS, when set: a directory laid out like specs/
//  2. the embedded copy
package bundle

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/EarthScope/GNSSomellier-Go/internal/catalog"
	"github.com/EarthScope/GNSSomellier-Go/internal/spec"
	"github.com/EarthScope/GNSSomellier-Go/specs"
)

// EnvVar overrides the embedded specs with a directory.
const EnvVar = "GNSSOMMELIER_SPECS"

const (
	paramsFile   = "meta/meta_spec.yaml"
	formatsFile  = "products/format_spec.yaml"
	productsFile = "products/product_spec.yaml"
	centersDir   = "centers"
	localDir     = "local"
)

// Specs is the decoded specification set.
type Specs struct {
	// Root says where the specs came from: "embedded" or a directory.
	Root     string
	Params   *spec.ParamSpec
	Formats  *spec.FormatSpec
	Products *spec.ProductSpec
	Centers  []*spec.CenterSpec
	Local    []*spec.LocalSpec
}

// LoadFS decodes the spec files under fsys. root is only a label for Specs.Root.
// The local/ directory is optional.
func LoadFS(fsys fs.FS, root string) (*Specs, error) {
	s := &Specs{Root: root}
	var err error
	if s.Params, err = spec.LoadParams(fsys, paramsFile); err != nil {
		return nil, err
	}
	if s.Formats, err = spec.LoadFormats(fsys, formatsFile); err != nil {
		return nil, err
	}
	if s.Products, err = spec.LoadProducts(fsys, productsFile); err != nil {
		return nil, err
	}
	if s.Centers, err = spec.LoadCenterDir(fsys, centersDir); err != nil {
		return nil, err
	}
	if s.Local, err = spec.LoadLocalDir(fsys, localDir); err != nil {
		return nil, err
	}
	return s, nil
}

// LoadDir decodes the specs in dir, which must be laid out like specs/.
func LoadDir(dir string) (*Specs, error) {
	for _, f := range []string{paramsFile, formatsFile, productsFile} {
		if _, err := fs.Stat(os.DirFS(dir), f); err != nil {
			return nil, fmt.Errorf("%s: %w", dir, errors.New("missing "+f))
		}
	}
	return LoadFS(os.DirFS(dir), dir)
}

// Load decodes $GNSSOMMELIER_SPECS when set, and the embedded specs otherwise.
func Load() (*Specs, error) {
	if dir := os.Getenv(EnvVar); dir != "" {
		s, err := LoadDir(dir)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", EnvVar, err)
		}
		return s, nil
	}
	return LoadFS(specs.FS, "embedded")
}

// Options adapts the decoded specs for catalog.Build.
func (s *Specs) Options() catalog.Options {
	return catalog.Options{
		Params:   []*spec.ParamSpec{s.Params},
		Formats:  []*spec.FormatSpec{s.Formats},
		Products: []*spec.ProductSpec{s.Products},
		Centers:  s.Centers,
	}
}

// Catalog loads and resolves the specs in one call.
func Catalog() (*catalog.Catalog, *Specs, error) {
	s, err := Load()
	if err != nil {
		return nil, nil, err
	}
	c, err := catalog.Build(s.Options())
	if err != nil {
		return nil, nil, err
	}
	return c, s, nil
}
