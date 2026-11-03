// Package lockfile reads and writes the lockfile records that make a resolution
// reproducible.
//
// The JSON is deliberately wire-compatible with the Python
// gnss_product_management.lockfile models, so the two implementations can share
// a workspace: a sidecar written by the Go downloader validates under the Python
// resolver and vice versa. Field names and the "<file>_lock.json" sidecar
// convention are fixed by that compatibility requirement, not chosen here.
package lockfile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SidecarSuffix is appended to a data file's name to locate its lock record.
const SidecarSuffix = "_lock.json"

// Alternative is a mirror the product could also be fetched from.
type Alternative struct {
	URL string `json:"url"`
}

// Product is one locked file: where it came from, what it hashed to, and where
// it landed.
type Product struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Timestamp   string `json:"timestamp"`
	URL         string `json:"url"`
	// Hash is "sha256:<hex>", matching the Python hash_file format.
	Hash string `json:"hash"`
	// Size is a pointer because the Python model allows null.
	Size         *int64        `json:"size"`
	Sink         string        `json:"sink"`
	Alternatives []Alternative `json:"alternatives"`
}

// File is the aggregate manifest for one processing day.
type File struct {
	Date         string         `json:"date"`
	Package      string         `json:"package"`
	Task         string         `json:"task"`
	Version      string         `json:"version"`
	RequiresDate bool           `json:"requires_date"`
	Timestamp    string         `json:"timestamp"`
	Products     []Product      `json:"products"`
	Metadata     map[string]any `json:"metadata,omitempty"`
}

// Now formats a timestamp the way the Python models do.
func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// HashFile returns the "sha256:<hex>" digest of the file at path.
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// SidecarPath returns the lock record path for a data file.
func SidecarPath(sink string) string { return sink + SidecarSuffix }

// ReadSidecar loads the lock record beside sink. A missing sidecar is not an
// error: it reports (nil, nil), since files predating the lockfile convention
// are still usable.
func ReadSidecar(sink string) (*Product, error) {
	b, err := os.ReadFile(SidecarPath(sink))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var p Product
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", SidecarPath(sink), err)
	}
	return &p, nil
}

// WriteSidecar records a downloaded file, computing its hash and size.
func WriteSidecar(sink, name, url, description string) (*Product, error) {
	fi, err := os.Stat(sink)
	if err != nil {
		return nil, err
	}
	hash, err := HashFile(sink)
	if err != nil {
		return nil, err
	}
	size := fi.Size()
	p := &Product{
		Name:         name,
		Description:  description,
		Timestamp:    Now(),
		URL:          url,
		Hash:         hash,
		Size:         &size,
		Sink:         sink,
		Alternatives: []Alternative{},
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return nil, err
	}
	return p, writeAtomic(SidecarPath(sink), b)
}

// RemoveSidecar deletes the lock record for sink, if any.
func RemoveSidecar(sink string) error {
	err := os.Remove(SidecarPath(sink))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Verify checks that sink still hashes to what its sidecar recorded.
//
// The three outcomes are distinct and callers act differently on each:
// verified (use it), unverifiable because no record exists (use it, the Python
// behaviour for pre-lockfile files), and mismatched (evict and re-download).
type Verdict int

const (
	// Verified means a sidecar exists and the hash matches.
	Verified Verdict = iota
	// Unrecorded means no sidecar exists, so nothing contradicts the file.
	Unrecorded
	// Mismatch means the file does not hash to its recorded value.
	Mismatch
	// Missing means the file itself is gone.
	Missing
)

func (v Verdict) String() string {
	switch v {
	case Verified:
		return "verified"
	case Unrecorded:
		return "unrecorded"
	case Mismatch:
		return "mismatch"
	default:
		return "missing"
	}
}

// Usable reports whether a verdict permits using the cached file.
func (v Verdict) Usable() bool { return v == Verified || v == Unrecorded }

// Verify inspects sink against its sidecar.
func Verify(sink string) (Verdict, error) {
	if _, err := os.Stat(sink); err != nil {
		if os.IsNotExist(err) {
			return Missing, nil
		}
		return Missing, err
	}
	rec, err := ReadSidecar(sink)
	if err != nil {
		return Mismatch, err
	}
	if rec == nil || rec.Hash == "" {
		return Unrecorded, nil
	}
	got, err := HashFile(sink)
	if err != nil {
		return Mismatch, err
	}
	if got != rec.Hash {
		return Mismatch, nil
	}
	return Verified, nil
}

// ManifestName derives the canonical aggregate lockfile name, matching Python's
// get_dependency_lockfile_name: "PRIDE_PPP_2025_015_0.1.0_lock.json".
func ManifestName(pkg, task string, date time.Time, version string) string {
	if version == "" {
		version = "0.0.0-dev"
	}
	d := date.UTC()
	return fmt.Sprintf("%s_%s_%04d_%03d_%s%s",
		pkg, task, d.Year(), d.YearDay(), version, SidecarSuffix)
}

// LoadManifest reads an aggregate lockfile. A missing file reports (nil, nil).
func LoadManifest(path string) (*File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &f, nil
}

// SaveManifest writes an aggregate lockfile.
func SaveManifest(path string, f *File) error {
	if f.Timestamp == "" {
		f.Timestamp = Now()
	}
	if f.Products == nil {
		f.Products = []Product{}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeAtomic(path, b)
}

// writeAtomic writes to a temporary file in the destination directory and
// renames it into place, so a concurrent reader never sees a half-written
// record. The Python writer uses write_text, which truncates first — a reader
// arriving mid-write sees an empty or partial file and reports corruption.
func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() {
		tmp.Close()
		os.Remove(name) // no-op once the rename succeeded
	}()
	if _, err := tmp.Write(b); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// IsSidecar reports whether name is a lock record rather than a product.
func IsSidecar(name string) bool {
	return strings.HasSuffix(name, SidecarSuffix) || strings.HasSuffix(name, ".lock")
}
