// Package bundle locates the YAML specification data.
//
// The Go port deliberately does not copy the spec YAML. gpm-specs stays the
// single source of truth, so a new analysis center added for the Python tools
// is picked up here with no code change. Resolution order:
//
//  1. $GNSSOMMELIER_SPECS, when set
//  2. packages/gpm-specs/src/gpm_specs/configs, walking up from the working
//     directory to find the repository root
package bundle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/EarthScope/GNSSomellier-Go/internal/catalog"
	"github.com/EarthScope/GNSSomellier-Go/internal/spec"
)

// EnvVar overrides spec discovery.
const EnvVar = "GNSSOMMELIER_SPECS"

const relSpecDir = "packages/gpm-specs/src/gpm_specs/configs"

// Paths names every file and directory the catalog is built from.
type Paths struct {
	Root     string
	Params   string
	Formats  string
	Products string
	Centers  string
	Local    string
}

// Find locates the spec directory.
func Find() (Paths, error) {
	if dir := os.Getenv(EnvVar); dir != "" {
		p, err := pathsIn(dir)
		if err != nil {
			return Paths{}, fmt.Errorf("%s=%s: %w", EnvVar, dir, err)
		}
		return p, nil
	}

	wd, err := os.Getwd()
	if err != nil {
		return Paths{}, err
	}
	for dir := wd; ; {
		if p, err := pathsIn(filepath.Join(dir, relSpecDir)); err == nil {
			return p, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return Paths{}, fmt.Errorf("no spec directory found above %s; set %s", wd, EnvVar)
}

// FindIn validates an explicit spec directory.
func FindIn(root string) (Paths, error) {
	p, err := pathsIn(root)
	if err != nil {
		return Paths{}, fmt.Errorf("%s: %w", root, err)
	}
	return p, nil
}

func pathsIn(root string) (Paths, error) {
	p := Paths{
		Root:     root,
		Params:   filepath.Join(root, "meta", "meta_spec.yaml"),
		Formats:  filepath.Join(root, "products", "format_spec.yaml"),
		Products: filepath.Join(root, "products", "product_spec.yaml"),
		Centers:  filepath.Join(root, "centers"),
		Local:    filepath.Join(root, "local"),
	}
	for _, f := range []string{p.Params, p.Formats, p.Products} {
		if _, err := os.Stat(f); err != nil {
			return Paths{}, errors.New("missing " + f)
		}
	}
	return p, nil
}

// Load decodes every bundled spec file.
func Load() (*Specs, error) {
	p, err := Find()
	if err != nil {
		return nil, err
	}
	return LoadFrom(p)
}

// Specs is the decoded bundled specification set.
type Specs struct {
	Paths    Paths
	Params   *spec.ParamSpec
	Formats  *spec.FormatSpec
	Products *spec.ProductSpec
	Centers  []*spec.CenterSpec
	Local    []*spec.LocalSpec
}

// LoadFrom decodes the spec files named by p.
func LoadFrom(p Paths) (*Specs, error) {
	s := &Specs{Paths: p}
	var err error
	if s.Params, err = spec.LoadParams(p.Params); err != nil {
		return nil, err
	}
	if s.Formats, err = spec.LoadFormats(p.Formats); err != nil {
		return nil, err
	}
	if s.Products, err = spec.LoadProducts(p.Products); err != nil {
		return nil, err
	}
	if s.Centers, err = spec.LoadCenterDir(p.Centers); err != nil {
		return nil, err
	}
	if s.Local, err = spec.LoadLocalDir(p.Local); err != nil {
		return nil, err
	}
	return s, nil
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

// Catalog loads and resolves the bundled specs in one call.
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
