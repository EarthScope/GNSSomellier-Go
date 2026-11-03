package spec

import (
	"fmt"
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

// Dependency is one required or optional product in a task spec.
type Dependency struct {
	Product     Str            `yaml:"spec"`
	Required    *bool          `yaml:"required"`
	Desc        string         `yaml:"description"`
	Constraints map[string]Str `yaml:"constraints"`
}

// IsRequired defaults to true when the key is absent.
func (d Dependency) IsRequired() bool { return d.Required == nil || *d.Required }

// DependencySpec is a full processing-task dependency declaration.
type DependencySpec struct {
	Name        string       `yaml:"name"`
	Desc        string       `yaml:"description"`
	Package     string       `yaml:"package"`
	Task        string       `yaml:"task"`
	Preferences []Preference `yaml:"preferences"`
	Deps        []Dependency `yaml:"dependencies"`
	Source      string       `yaml:"-"`
}

// LoadDependencies reads one dependency spec YAML file.
func LoadDependencies(path string) (*DependencySpec, error) {
	var s DependencySpec
	if err := readYAMLFS(os.DirFS(filepath.Dir(path)), filepath.Base(path), &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if s.Name == "" {
		return nil, fmt.Errorf("%s: dependency spec is missing a name", path)
	}
	s.Source = path
	return &s, nil
}
