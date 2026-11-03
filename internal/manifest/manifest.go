// Package manifest records which files satisfied a fetch set for one date, so a
// later run can confirm the date is complete with a handful of stats instead of
// searching any center.
//
// A manifest is keyed by fetch set and date, and stamped with a digest of the
// fetch set's content. Editing the set invalidates its manifests; releasing a
// new binary does not. (The Python lockfiles embed the package version in their
// identity, so every release forces the whole archive to be re-resolved.)
package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Schema is the manifest format version. Bump it only for incompatible changes.
const Schema = 1

// Item is one satisfied dependency.
type Item struct {
	Product string            `json:"product"`
	Path    string            `json:"path"`
	Size    int64             `json:"size"`
	Source  string            `json:"source,omitempty"`
	Values  map[string]string `json:"values,omitempty"`
}

// Manifest is the record for one (fetch set, date).
type Manifest struct {
	Schema    int       `json:"schema"`
	Set       string    `json:"set"`
	SetDigest string    `json:"set_digest"`
	Date      string    `json:"date"`
	Written   time.Time `json:"written"`
	Items     []Item    `json:"items"`
}

// Valid reports whether m still describes a complete date for a set with the
// given digest: same schema and set content, and every recorded file present
// at its recorded size. The reason is non-empty when it is not.
//
// Validation is by size, which is a metadata call. It never reads file
// contents, so confirming a finished date costs no transfer.
func (m *Manifest) Valid(digest string) (bool, string) {
	switch {
	case m.Schema != Schema:
		return false, fmt.Sprintf("schema %d, want %d", m.Schema, Schema)
	case m.SetDigest != digest:
		return false, "fetch set has changed since this date was resolved"
	}
	for _, it := range m.Items {
		fi, err := os.Stat(it.Path)
		if err != nil {
			return false, fmt.Sprintf("%s: %v", it.Product, err)
		}
		if fi.Size() != it.Size {
			return false, fmt.Sprintf("%s: %s is %d bytes, recorded %d", it.Product, it.Path, fi.Size(), it.Size)
		}
	}
	return true, ""
}

// Dir stores manifests under root/manifests/<set>/<YYYY>/<DDD>.json.
type Dir struct {
	root string
}

// NewDir returns a manifest store rooted at root.
func NewDir(root string) *Dir { return &Dir{root: root} }

func (d *Dir) path(set string, date time.Time) string {
	date = date.UTC()
	return filepath.Join(d.root, "manifests", set,
		fmt.Sprintf("%04d", date.Year()), fmt.Sprintf("%03d.json", date.YearDay()))
}

// Load returns the manifest for (set, date), or nil when none exists.
func (d *Dir) Load(set string, date time.Time) (*Manifest, error) {
	b, err := os.ReadFile(d.path(set, date))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("manifest %s: %w", d.path(set, date), err)
	}
	return &m, nil
}

// Save writes a manifest atomically: a concurrent reader sees the old record or
// the new one, never a partial file.
func (d *Dir) Save(set string, date time.Time, m *Manifest) error {
	m.Schema = Schema
	if m.Written.IsZero() {
		m.Written = time.Now().UTC()
	}
	p := d.path(set, date)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".manifest-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}
