package specifications

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Task dependencies (dependencies/*.yaml). Python: specifications/dependencies.

// Preference is one slot in a ranking cascade.
type Preference struct {
	Parameter string  `yaml:"parameter"`
	Sorting   StrList `yaml:"sorting"`
	Desc      string  `yaml:"description"`
}

// Requirement is one required or optional product in a Dependency.
type Requirement struct {
	Product     Str            `yaml:"spec"`
	Required    *bool          `yaml:"required"`
	Desc        string         `yaml:"description"`
	Constraints map[string]Str `yaml:"constraints"`
}

// IsRequired defaults to true when the key is absent.
func (d Requirement) IsRequired() bool { return d.Required == nil || *d.Required }

// Dependency is a named list of the products a processing task needs
// together, with the order of preference to choose between sources. It is one
// YAML file under dependencies/.
type Dependency struct {
	Name         string        `yaml:"name"`
	Desc         string        `yaml:"description"`
	Package      string        `yaml:"package"`
	Task         string        `yaml:"task"`
	Preferences  []Preference  `yaml:"preferences"`
	Requirements []Requirement `yaml:"dependencies"`
	Source       string        `yaml:"-"`
	// Pos is the file's position; a dependency is a whole file, so Line is 1.
	Pos Pos `yaml:"-"`
	// Raw is the file's bytes exactly as read.
	Raw []byte `yaml:"-"`
}

// LoadDependency reads one dependency YAML file. Errors and Source
// carry the full path.
func LoadDependency(path string) (*Dependency, error) {
	return loadDependency(os.DirFS(filepath.Dir(path)), filepath.Base(path), path)
}

// LoadDependencyFS reads one dependency YAML file from fsys. Errors and
// Source carry name.
func LoadDependencyFS(fsys fs.FS, name string) (*Dependency, error) {
	return loadDependency(fsys, name, name)
}

// loadDependency is the shared body; label names the file in errors and in
// Source. Decoding is strict: Python's dependency files carry keys the Go
// resolver does not implement (bundles, refresh_on_force), and dropping one
// silently would resolve a different spec than its author wrote.
func loadDependency(fsys fs.FS, name, label string) (*Dependency, error) {
	var s Dependency
	raw, _, err := readYAMLFS(fsys, name, &s)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	if s.Name == "" {
		return nil, fmt.Errorf("%s: dependency is missing a name", label)
	}
	s.Source = label
	s.Pos = Pos{File: label, Line: 1}
	s.Raw = raw
	return &s, nil
}
