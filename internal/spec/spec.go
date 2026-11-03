// Package spec decodes the bundled YAML specifications into plain structs.
//
// This layer does decoding and nothing else: no resolution, no template
// compilation, no cross-referencing. Everything it returns mirrors the YAML
// one-for-one so that a spec-authoring mistake surfaces here with a file and
// field name rather than three layers deeper.
//
// The YAML files themselves are unchanged from the Python packages. They are a
// vendored copy of gpm-specs (see the specs package), read through an fs.FS so
// the same loaders serve the embedded copy and an override directory.
package spec

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Str accepts a YAML scalar that may be quoted or bare and always yields a
// string. Spec files are inconsistent about quoting version numbers ("2" vs 2),
// and Python's yaml.safe_load hid that behind str() calls at every use site.
type Str string

// UnmarshalYAML implements yaml.Unmarshaler.
func (s *Str) UnmarshalYAML(n *yaml.Node) error {
	var v any
	if err := n.Decode(&v); err != nil {
		return err
	}
	switch t := v.(type) {
	case nil:
		*s = ""
	case string:
		*s = Str(t)
	case int:
		*s = Str(strconv.Itoa(t))
	case float64:
		*s = Str(strconv.FormatFloat(t, 'g', -1, 64))
	case bool:
		*s = Str(strconv.FormatBool(t))
	default:
		return fmt.Errorf("line %d: cannot read %T as string", n.Line, v)
	}
	return nil
}

// StrList accepts a YAML scalar, a sequence, or null and always yields a slice.
// Several spec fields (product_version, most notably) are documented as
// "list[str] | str | None".
type StrList []string

// UnmarshalYAML implements yaml.Unmarshaler.
func (l *StrList) UnmarshalYAML(n *yaml.Node) error {
	if n.Tag == "!!null" {
		*l = nil
		return nil
	}
	if n.Kind == yaml.SequenceNode {
		var xs []Str
		if err := n.Decode(&xs); err != nil {
			return err
		}
		out := make(StrList, len(xs))
		for i, x := range xs {
			out[i] = string(x)
		}
		*l = out
		return nil
	}
	var one Str
	if err := n.Decode(&one); err != nil {
		return err
	}
	*l = StrList{string(one)}
	return nil
}

// ---------------------------------------------------------------------------
// Parameters (meta_spec.yaml)
// ---------------------------------------------------------------------------

// Param is one field declaration from the parameter spec.
type Param struct {
	Name       string
	Pattern    string
	Desc       string
	Derivation string // "enum" or "computed"
}

// ParamSpec is a whole parameter spec file.
type ParamSpec struct {
	Params []Param
	Source string
}

// LoadParams reads meta_spec.yaml.
//
// The file's shape is unusual: each field maps to a *sequence* of single-key
// mappings rather than one mapping, e.g.
//
//	DDD:
//	  - pattern: "\\d{3}"
//	  - description: 3-digit day of year
//	  - derivation: computed
//
// so the entries are merged in order, last write winning — the same thing the
// Python loader's kw.update(entry) loop does.
func LoadParams(fsys fs.FS, name string) (*ParamSpec, error) {
	raw := map[string][]map[string]Str{}
	if err := readYAMLFS(fsys, name, &raw); err != nil {
		return nil, err
	}
	out := &ParamSpec{Source: name}
	for _, name := range sortedKeys(raw) {
		p := Param{Name: name}
		for _, entry := range raw[name] {
			for k, v := range entry {
				switch k {
				case "pattern":
					p.Pattern = string(v)
				case "description":
					p.Desc = string(v)
				case "derivation":
					p.Derivation = string(v)
				}
			}
		}
		out.Params = append(out.Params, p)
	}
	if len(out.Params) == 0 {
		return nil, fmt.Errorf("%s: no parameters declared", name)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Formats (format_spec.yaml)
// ---------------------------------------------------------------------------

// FormatVariant is a leaf format binding: an ordered field list plus a filename
// template.
type FormatVariant struct {
	Name     Str            `yaml:"name"`
	Version  Str            `yaml:"version"`
	Variant  Str            `yaml:"variant"`
	Params   []FormatFldRef `yaml:"parameters"`
	Filename Str            `yaml:"filename"`
}

// FormatFldRef references a field, optionally overriding its pattern.
type FormatFldRef struct {
	Name    string `yaml:"name"`
	Pattern string `yaml:"pattern"`
	Desc    string `yaml:"description"`
}

// FormatVersion groups variants under one format version.
type FormatVersion struct {
	Name     Str                      `yaml:"name"`
	Variants map[string]FormatVariant `yaml:"variants"`
}

// Format is a top-level format entry (RINEX, PRODUCT, TABLE, ...).
type Format struct {
	Name     Str                      `yaml:"name"`
	Versions map[string]FormatVersion `yaml:"versions"`
}

// FormatSpec is a whole format spec file.
type FormatSpec struct {
	Formats map[string]Format
	Source  string
}

// LoadFormats reads format_spec.yaml.
func LoadFormats(fsys fs.FS, name string) (*FormatSpec, error) {
	raw := map[string]Format{}
	if err := readYAMLFS(fsys, name, &raw); err != nil {
		return nil, err
	}
	// Entries without a versions block are comments/metadata, not formats.
	for name, f := range raw {
		if len(f.Versions) == 0 {
			delete(raw, name)
		}
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%s: no formats declared", name)
	}
	return &FormatSpec{Formats: raw, Source: name}, nil
}

// ---------------------------------------------------------------------------
// Products (product_spec.yaml)
// ---------------------------------------------------------------------------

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

// ---------------------------------------------------------------------------
// Centers (centers/*.yaml)
// ---------------------------------------------------------------------------

// Server is one endpoint offered by a center.
type Server struct {
	ID       string `yaml:"id"`
	Name     string `yaml:"name"`
	Hostname string `yaml:"hostname"`
	Protocol string `yaml:"protocol"`
	Auth     bool   `yaml:"auth_required"`
	Desc     string `yaml:"description"`
}

// Pin assigns a value (or a pattern override) to a field for one offering.
type Pin struct {
	Name    string `yaml:"name"`
	Value   Str    `yaml:"value"`
	Pattern string `yaml:"pattern"`
}

// PathPattern is the "{pattern: ...}" wrapper the center specs use for
// directories.
type PathPattern struct {
	Pattern string `yaml:"pattern"`
}

// CenterProduct is one product offering hosted by a center.
type CenterProduct struct {
	ID        string      `yaml:"id"`
	ProductID Str         `yaml:"product_name"`
	ServerID  string      `yaml:"server_id"`
	Available *bool       `yaml:"available"`
	Desc      string      `yaml:"description"`
	Versions  StrList     `yaml:"product_version"`
	Pins      []Pin       `yaml:"parameters"`
	Directory PathPattern `yaml:"directory"`
	Checksum  string      `yaml:"checksum"`
}

// IsAvailable reports the offering's availability, defaulting to true when the
// key is absent (matching the Python model default).
func (c CenterProduct) IsAvailable() bool { return c.Available == nil || *c.Available }

// CenterSpec is one center YAML file.
type CenterSpec struct {
	ID       string          `yaml:"id"`
	Name     string          `yaml:"name"`
	Desc     string          `yaml:"description"`
	Website  string          `yaml:"website"`
	Servers  []Server        `yaml:"servers"`
	Products []CenterProduct `yaml:"products"`
	Source   string          `yaml:"-"`
}

// LoadCenter reads one centers/*.yaml file.
func LoadCenter(fsys fs.FS, name string) (*CenterSpec, error) {
	var s CenterSpec
	if err := readYAMLFS(fsys, name, &s); err != nil {
		return nil, err
	}
	if s.ID == "" {
		return nil, fmt.Errorf("%s: center is missing an id", name)
	}
	s.Source = name
	return &s, nil
}

// LoadCenterDir reads every *.yaml in dir, sorted by filename so that catalog
// construction is deterministic.
func LoadCenterDir(fsys fs.FS, dir string) ([]*CenterSpec, error) {
	paths, err := fs.Glob(fsys, path.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	out := make([]*CenterSpec, 0, len(paths))
	for _, p := range paths {
		s, err := LoadCenter(fsys, p)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no center specs found", dir)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Local layout (local/*.yaml)
// ---------------------------------------------------------------------------

// Collection is a group of products stored under one directory template.
type Collection struct {
	Directory string  `yaml:"directory"`
	Temporal  string  `yaml:"temporal"`
	Desc      string  `yaml:"description"`
	Items     StrList `yaml:"items"`
}

// LocalSpec describes an on-disk (or in-bucket) layout.
type LocalSpec struct {
	Name        string                `yaml:"name"`
	Desc        string                `yaml:"description"`
	Collections map[string]Collection `yaml:"collections"`
	Source      string                `yaml:"-"`
}

// LoadLocal reads one local layout YAML file.
func LoadLocal(fsys fs.FS, name string) (*LocalSpec, error) {
	var s LocalSpec
	if err := readYAMLFS(fsys, name, &s); err != nil {
		return nil, err
	}
	if s.Name == "" {
		return nil, fmt.Errorf("%s: local spec is missing a name", name)
	}
	s.Source = name
	return &s, nil
}

// LoadLocalDir reads every *.yaml in dir, sorted by filename. A missing or
// empty directory yields an empty slice: local layouts are optional.
func LoadLocalDir(fsys fs.FS, dir string) ([]*LocalSpec, error) {
	paths, err := fs.Glob(fsys, path.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	out := make([]*LocalSpec, 0, len(paths))
	for _, p := range paths {
		s, err := LoadLocal(fsys, p)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Dependencies (dependencies/*.yaml)
// ---------------------------------------------------------------------------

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

// ---------------------------------------------------------------------------

func readYAMLFS(fsys fs.FS, name string, dst any) error {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
