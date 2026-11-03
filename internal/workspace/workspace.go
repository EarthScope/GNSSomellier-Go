// Package workspace registers local (or bucket-backed) storage roots and
// exposes them as ordinary catalog offerings.
//
// Making a local directory an Offering — rather than a parallel type with its
// own resolution path, as WorkSpace/ProductRegistry are in the Python code — is
// what lets one planner, one discovery loop and one ranking rule serve both
// "is it already on disk?" and "which center has it?". The local root is just a
// server whose protocol happens to be "file".
package workspace

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/EarthScope/GNSSomellier-Go/internal/catalog"
	"github.com/EarthScope/GNSSomellier-Go/internal/spec"
	"github.com/EarthScope/GNSSomellier-Go/internal/tmpl"
)

// Root is one registered storage location.
type Root struct {
	// Alias is how callers name this root, e.g. "local".
	Alias string
	// Base is the directory path or bucket URI holding the layout.
	Base string

	server    *spec.Server
	dirOf     map[string]tmpl.Template // product ID -> directory template
	offerings map[string][]*catalog.Offering
}

// Products returns the product IDs this root stores, sorted.
func (r *Root) Products() []string {
	out := make([]string, 0, len(r.dirOf))
	for id := range r.dirOf {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Dir renders the directory holding productID under this root, relative to
// Base. The second result is false when the root does not store the product.
func (r *Root) Dir(productID string, bind tmpl.Binder) (string, bool) {
	t, ok := r.dirOf[productID]
	if !ok {
		return "", false
	}
	dir, _ := t.Render(bind)
	return dir, true
}

// Path renders the absolute directory for productID, including Base.
func (r *Root) Path(productID string, bind tmpl.Binder) (string, bool) {
	dir, ok := r.Dir(productID, bind)
	if !ok {
		return "", false
	}
	if isURI(r.Base) {
		return strings.TrimRight(r.Base, "/") + "/" + strings.Trim(dir, "/"), true
	}
	return filepath.Join(r.Base, dir), true
}

// Workspace holds every registered root.
type Workspace struct {
	roots  []*Root
	byName map[string]*Root
}

// New returns an empty Workspace.
func New() *Workspace {
	return &Workspace{byName: map[string]*Root{}}
}

// Register binds a set of local layout specs to a base directory.
//
// Overlapping bases are rejected: two roots where one contains the other would
// let the same file be discovered twice under different aliases and make the
// download destination ambiguous.
func (w *Workspace) Register(alias, base string, specs []*spec.LocalSpec, cat *catalog.Catalog) error {
	if alias == "" {
		return fmt.Errorf("workspace: alias is required")
	}
	if base == "" {
		return fmt.Errorf("workspace: base directory is required")
	}
	if _, dup := w.byName[alias]; dup {
		return fmt.Errorf("workspace: alias %q is already registered", alias)
	}
	if !isURI(base) {
		abs, err := filepath.Abs(base)
		if err != nil {
			return err
		}
		base = abs
	}
	for _, r := range w.roots {
		if overlaps(r.Base, base) {
			return fmt.Errorf("workspace: base %q overlaps %q registered as %q",
				base, r.Base, r.Alias)
		}
	}

	root := &Root{
		Alias: alias,
		Base:  base,
		dirOf: map[string]tmpl.Template{},
		server: &spec.Server{
			ID:       alias,
			Hostname: base,
			Protocol: "file",
			Desc:     "workspace " + alias,
		},
		offerings: map[string][]*catalog.Offering{},
	}

	// Flatten collections into product -> directory. A product listed in two
	// collections has no single home, so it is a spec error rather than a
	// last-one-wins.
	owner := map[string]string{}
	for _, s := range specs {
		for _, cname := range sortedKeys(s.Collections) {
			coll := s.Collections[cname]
			if coll.Directory == "" {
				return fmt.Errorf("%s: collection %q has no directory", s.Source, cname)
			}
			for _, item := range coll.Items {
				if prev, dup := owner[item]; dup {
					return fmt.Errorf("%s: product %q appears in collections %q and %q",
						s.Source, item, prev, cname)
				}
				owner[item] = cname
				root.dirOf[item] = tmpl.Compile(coll.Directory)
			}
		}
	}

	// Precompute one offering per product variant so planning does no work
	// beyond rendering.
	for id, dir := range root.dirOf {
		for _, p := range cat.Variants(id) {
			root.offerings[id] = append(root.offerings[id], &catalog.Offering{
				Center:  alias,
				Server:  root.server,
				Product: p,
				Dir:     dir,
				Local:   true,
			})
		}
	}

	w.roots = append(w.roots, root)
	w.byName[alias] = root
	return nil
}

// Offerings implements plan.LocalProvider.
func (w *Workspace) Offerings(productID string) []*catalog.Offering {
	var out []*catalog.Offering
	for _, r := range w.roots {
		out = append(out, r.offerings[productID]...)
	}
	return out
}

// Aliases implements plan.LocalProvider, returning every registered alias in
// registration order.
func (w *Workspace) Aliases() []string {
	out := make([]string, 0, len(w.roots))
	for _, r := range w.roots {
		out = append(out, r.Alias)
	}
	return out
}

// Root looks up a registered root by alias.
func (w *Workspace) Root(alias string) (*Root, bool) {
	r, ok := w.byName[alias]
	return r, ok
}

// Roots returns every registered root in registration order.
func (w *Workspace) Roots() []*Root { return w.roots }

// isURI reports whether s names a cloud location rather than a local path.
func isURI(s string) bool { return strings.Contains(s, "://") }

// overlaps reports whether either path contains the other.
func overlaps(a, b string) bool {
	a = strings.TrimRight(a, "/")
	b = strings.TrimRight(b, "/")
	if a == b {
		return true
	}
	// Compare on path boundaries so /data/gnss and /data/gnss-archive are
	// treated as distinct.
	return strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
