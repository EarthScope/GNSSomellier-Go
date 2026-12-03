package catalog

import (
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
)

// Registry is a symbol table of named entries of one kind, such as products or
// centers. It remembers where each name was first declared and keeps names in
// declaration order.
type Registry[T any] struct {
	kind  string
	order []string
	items map[string]entry[T]
}

type entry[T any] struct {
	value T
	at    specifications.Pos
}

// NewRegistry returns an empty registry. kind names the entries in diagnostics,
// for example "product".
func NewRegistry[T any](kind string) *Registry[T] {
	return &Registry[T]{kind: kind, items: map[string]entry[T]{}}
}

// Add declares name with value v at position at. When name is already declared
// it keeps the first value and returns a diagnostic at the new position that
// names the first declaration. Otherwise it returns nil.
func (r *Registry[T]) Add(name string, v T, at specifications.Pos) *Diagnostic {
	if prev, ok := r.items[name]; ok {
		d := Errorf(at, "duplicate %s %s (first defined at %s)", r.kind, name, prev.at)
		return &d
	}
	r.items[name] = entry[T]{value: v, at: at}
	r.order = append(r.order, name)
	return nil
}

// Get returns the value declared under name and whether it exists.
func (r *Registry[T]) Get(name string) (T, bool) {
	e, ok := r.items[name]
	return e.value, ok
}

// Names returns the declared names in declaration order. The slice is a copy.
func (r *Registry[T]) Names() []string {
	return append([]string(nil), r.order...)
}

// Len returns the number of declared entries.
func (r *Registry[T]) Len() int {
	return len(r.order)
}

// View is a read-only view of a Registry: it can look entries up but not
// declare new ones. The zero View is empty.
type View[T any] struct{ r *Registry[T] }

// Get returns the value declared under name and whether it exists.
func (v View[T]) Get(name string) (T, bool) {
	if v.r == nil {
		var zero T
		return zero, false
	}
	return v.r.Get(name)
}

// Names returns the declared names in declaration order. The slice is a copy.
func (v View[T]) Names() []string {
	if v.r == nil {
		return nil
	}
	return v.r.Names()
}

// Len returns the number of declared entries.
func (v View[T]) Len() int {
	if v.r == nil {
		return 0
	}
	return v.r.Len()
}
