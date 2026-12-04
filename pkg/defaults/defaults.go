// Package defaults is the quick way in: the built-in specifications compiled
// into a catalog, and an App over them, with nothing to configure.
//
//	a, err := defaults.App(app.Options{BaseDir: "/data/gnss"})
//	defer a.Close()
//	res, err := a.Dependency("gipsyx-final").On(day).Resolve(ctx, resolve.Options{})
//
// The built-in specifications are the vendored gpm-specs plus the JPL native
// GipsyX products. The built-in dependencies are the GipsyX ones
// (gipsyx-final, gipsyx-rapid) and the PRIDE-PPPAR ones (pride-pppar-final,
// pride-pppar, pride-pppar-realtime).
//
// It sits above pkg/app and may use everything beneath it. The packages below
// take what they need as arguments and know nothing of the built-in
// specifications, so a program that brings its own catalog does not need this
// package: it calls app.New with that catalog.
//
// Tuning values with a single owner stay with that owner, since the packages
// below cannot import this one: catalog.DefaultMaxConns,
// search.DefaultHedgeDelay, fetch.DefaultStagingBytes and the timeouts in
// network.Options.
package defaults

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults/specs"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

// SpecsEnv names a directory of specifications that App uses in place of the
// built-in ones.
const SpecsEnv = "GNSSOMMELIER_SPECS"

// App returns an App over the built-in catalog, with the built-in
// dependencies already added. When $GNSSOMMELIER_SPECS is set it is an App
// over the specifications in that directory instead, with no dependencies
// added, since the built-in ones name built-in products. Close it when done.
func App(o app.Options) (*app.App, error) {
	if dir := os.Getenv(SpecsEnv); dir != "" {
		cat, err := LoadCatalog(dir)
		if err != nil {
			return nil, err
		}
		return app.New(cat, o)
	}
	cat, err := Catalog()
	if err != nil {
		return nil, err
	}
	deps, err := Dependencies()
	if err != nil {
		return nil, err
	}
	a, err := app.New(cat, o)
	if err != nil {
		return nil, err
	}
	for _, dep := range deps {
		if err := a.AddDependency(dep); err != nil {
			a.Close()
			return nil, err
		}
	}
	return a, nil
}

// Dependencies returns the built-in dependencies, sorted by file name: every
// file in the embedded dependencies/ folder. Each call returns fresh values.
func Dependencies() ([]*specifications.Dependency, error) {
	names, err := fs.Glob(specs.FS, "dependencies/*.yaml")
	if err != nil {
		return nil, err
	}
	out := make([]*specifications.Dependency, 0, len(names))
	for _, name := range names {
		dep, err := specifications.LoadDependencyFS(specs.FS, name)
		if err != nil {
			return nil, err
		}
		out = append(out, dep)
	}
	return out, nil
}

// Catalog returns the catalog compiled from the built-in specifications:
// every product, center, server, offering and layout the binary ships with,
// the JPL native GipsyX products included.
// It is compiled once and shared; a Catalog is read-only.
func Catalog() (*catalog.Catalog, error) { return builtin() }

var builtin = sync.OnceValues(func() (*catalog.Catalog, error) {
	src, err := Sources()
	if err != nil {
		return nil, err
	}
	return catalog.Compile(src)
})

// Sources returns the built-in specifications, decoded but not compiled, for
// a caller that wants to add specs of its own before compiling:
//
//	src, _ := defaults.Sources()
//	src.AddTreeFS(os.DirFS("my-specs"), "my-specs")
//	cat, err := catalog.Compile(src)
//	a, err := app.New(cat, app.Options{})
//
// Each call returns a fresh Sources.
func Sources() (catalog.Sources, error) {
	var src catalog.Sources
	if err := src.AddTreeFS(specs.FS, "embedded"); err != nil {
		return catalog.Sources{}, err
	}
	return src, nil
}

// LoadCatalog compiles the specifications in dir, a tree laid out like the
// built-in ones: meta/, query/, formats/, products/, centers/ and cache/,
// with every *.yaml file in each folder read. It replaces the built-in
// specifications whole, so the tree must hold at least one file in each of
// meta/, formats/ and products/.
func LoadCatalog(dir string) (*catalog.Catalog, error) {
	fsys := os.DirFS(dir)
	if _, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("spec dir %s: %w", dir, err)
	}
	for _, folder := range []string{"meta", "formats", "products"} {
		if found, err := fs.Glob(fsys, folder+"/*.yaml"); err != nil || len(found) == 0 {
			return nil, fmt.Errorf("spec dir %s: missing %s/*.yaml", dir, folder)
		}
	}
	var src catalog.Sources
	if err := src.AddTreeFS(fsys, dir); err != nil {
		return nil, fmt.Errorf("spec dir %s: %w", dir, err)
	}
	return catalog.Compile(src)
}

// HealthFile is where servers that failed to answer are remembered between
// runs by default: hosts.json in the user cache directory, or "" (no memory
// between runs) when the platform has none. Pass it as
// app.Options.Network.HealthFile; an App does not use it unless told to.
func HealthFile() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "gnssommelier", "hosts.json")
}
