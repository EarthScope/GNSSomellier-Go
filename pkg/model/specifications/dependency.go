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
	// Parameter is the field to rank by, by its code or readable name: "TTT"
	// or "prodquality".
	Parameter string `yaml:"parameter"`
	// Sorting lists the field's values from most to least preferred. A value
	// not listed ranks last.
	Sorting StrList `yaml:"sorting"`
	// Desc is free text for people.
	Desc string `yaml:"description"`
}

// Requirement is one required or optional product in a Dependency.
type Requirement struct {
	// Product is the product needed, by name, such as "ORBIT". YAML key: spec.
	Product Str `yaml:"spec"`
	// Required is false for a product the task can do without. Nil, the key
	// being absent, means required; see IsRequired.
	Required *bool `yaml:"required"`
	// Desc is free text for people.
	Desc string `yaml:"description"`
	// Constraints limits a field to one value or to any of several:
	// `TTT: FIN` or `TTT: [RTS, ULT]`.
	Constraints map[string]StrList `yaml:"constraints"`
}

// IsRequired defaults to true when the key is absent.
func (d Requirement) IsRequired() bool { return d.Required == nil || *d.Required }

// Bundle names requirements that must come from one family: files that agree
// on every Coherence field. Python: DependencyBundle.
type Bundle struct {
	// Name identifies the bundle in results and messages.
	Name string `yaml:"name"`
	// Members are product names; every requirement on one of them belongs to
	// the bundle.
	Members StrList `yaml:"members"`
	// Coherence lists the fields a family agrees on. Empty means
	// DefaultCoherence.
	Coherence StrList `yaml:"coherence"`
}

// DefaultCoherence is the family of a bundle that names no fields: analysis
// center, solution type and project.
var DefaultCoherence = []string{"AAA", "TTT", "PPP"}

// Dependency is a named list of the products a processing task needs
// together, with the order of preference to choose between sources. It is one
// YAML file under dependencies/.
//
// Example file:
//
//	name: my-products
//	description: IGS final orbit and clock for one day.
//	package: EXAMPLE
//	task: EXAMPLE
//
//	preferences:
//	  - parameter: TTT          # rank by solution type
//	    sorting: [FIN, RAP]     # final first, then rapid
//
//	bundles:                    # optional: products that must match
//	  - name: precise
//	    members: [ORBIT, CLOCK]
//	    coherence: [AAA, TTT, PPP]
//
//	dependencies:
//	  - spec: ORBIT
//	    constraints: {AAA: IGS}       # one value, or a list: {TTT: [RTS, ULT]}
//	  - spec: CLOCK
//	    required: false               # the task can do without it
type Dependency struct {
	// Name is what the dependency is added and resolved under, such as
	// "gipsyx-final".
	Name string `yaml:"name"`
	// Desc is free text for people.
	Desc string `yaml:"description"`
	// Package names the software the products are for, such as "PRIDE".
	Package string `yaml:"package"`
	// Task names what that software does with them, such as "PPP".
	Task string `yaml:"task"`
	// Preferences rank the sources of each product, the first one first.
	Preferences []Preference `yaml:"preferences"`
	// Bundles group requirements that must come from one family.
	Bundles []Bundle `yaml:"bundles"`
	// Requirements are the products needed. YAML key: dependencies.
	Requirements []Requirement `yaml:"dependencies"`
	// Source is the file the dependency was read from.
	Source string `yaml:"-"`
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
// Source. Decoding is strict: Python's dependency files carry a key the Go
// resolver does not implement (refresh_on_force), and dropping it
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
