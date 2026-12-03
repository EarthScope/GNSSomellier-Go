package app

import (
	"fmt"
	"io/fs"
	"os"
	"sync"

	"github.com/EarthScope/GNSSomellier-Go/pkg/catalog"
	"github.com/EarthScope/GNSSomellier-Go/specs"
)

// SpecsEnv names a directory of specifications that replaces the built-in
// ones for an App created without Options.SpecDir.
const SpecsEnv = "GNSSOMMELIER_SPECS"

// DefaultCatalog returns the catalog compiled from the built-in
// specifications: every product, center, server, offering and layout the
// binary ships with. It is compiled once and shared; a Catalog is read-only.
func DefaultCatalog() (*catalog.Catalog, error) { return defaultCatalog() }

var defaultCatalog = sync.OnceValues(func() (*catalog.Catalog, error) {
	src, err := DefaultSources()
	if err != nil {
		return nil, err
	}
	return catalog.Compile(src)
})

// DefaultSources returns the built-in specifications, decoded but not
// compiled, for a caller that wants to add specs of its own before compiling:
//
//	src, _ := app.DefaultSources()
//	src.AddTreeFS(os.DirFS("my-specs"), "my-specs")
//	cat, err := catalog.Compile(src)
//	a, err := app.NewFromCatalog(cat, app.Options{})
//
// Each call returns a fresh Sources.
func DefaultSources() (catalog.Sources, error) {
	var src catalog.Sources
	if err := src.AddTreeFS(specs.FS, "embedded"); err != nil {
		return catalog.Sources{}, err
	}
	return src, nil
}

// LoadCatalog compiles the specifications in dir, a tree laid out like the
// built-in ones: meta/*.yaml, products/format_spec.yaml,
// products/product_spec.yaml, centers/*.yaml, local/*.yaml and
// dependencies/*.yaml. It replaces the built-in specifications whole, so the
// tree must hold at least one meta/*.yaml and both product files.
func LoadCatalog(dir string) (*catalog.Catalog, error) {
	fsys := os.DirFS(dir)
	if metas, err := fs.Glob(fsys, "meta/*.yaml"); err != nil || len(metas) == 0 {
		if _, serr := os.Stat(dir); serr != nil {
			return nil, fmt.Errorf("spec dir %s: %w", dir, serr)
		}
		return nil, fmt.Errorf("spec dir %s: missing meta/*.yaml", dir)
	}
	for _, f := range []string{"products/format_spec.yaml", "products/product_spec.yaml"} {
		if _, err := fs.Stat(fsys, f); err != nil {
			return nil, fmt.Errorf("spec dir %s: missing %s", dir, f)
		}
	}
	var src catalog.Sources
	if err := src.AddTreeFS(fsys, dir); err != nil {
		return nil, fmt.Errorf("spec dir %s: %w", dir, err)
	}
	return catalog.Compile(src)
}
