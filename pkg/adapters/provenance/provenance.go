// Package provenance keeps the files in local storage trustworthy. It decides
// whether a file already there may be used, and it is the only way a new file
// gets there: staged beside its destination, verified, renamed into place,
// and recorded in a sidecar.
//
// The sidecar is "<file>_prov.json". Its JSON is wire-compatible with the
// Python gnss_product_management.lockfile product record, whose own default
// lookup uses "<file>_lock.json".
//
// A file with no sidecar is usable: nothing contradicts it, as for files that
// predate sidecars. A file whose sidecar records another hash, or that does
// not match the checksum its center declares, is evicted.
//
// Example. Ask whether a file already in local storage may be used:
//
//	state, err := provenance.Check("/data/gnss/2025/015/products/x.SP3", "")
//	if state == provenance.Kept {
//		// use it; no download needed
//	}
package provenance

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SidecarSuffix is appended to a file's name to name its sidecar.
const SidecarSuffix = "_prov.json"

// IsSidecar reports whether name is a provenance record rather than a
// product: a Go sidecar, a Python lockfile, or a lock file.
func IsSidecar(name string) bool {
	return strings.HasSuffix(name, SidecarSuffix) ||
		strings.HasSuffix(name, "_lock.json") ||
		strings.HasSuffix(name, ".lock")
}

// Record is what a sidecar says about where a file came from.
type Record struct {
	// Product is the product's ID, such as ORBIT.
	Product string
	// URL is where the file was downloaded from, without credentials.
	URL string
}

// State is what Check found at a path.
type State int

const (
	// Absent means there is no file at the path.
	Absent State = iota
	// Kept means the file is there and may be used.
	Kept
	// Evicted means a file was there that could not be trusted, and it and
	// its sidecar have been removed.
	Evicted
)

// String returns the state in lower case: "absent", "kept" or "evicted".
func (s State) String() string {
	switch s {
	case Kept:
		return "kept"
	case Evicted:
		return "evicted"
	default:
		return "absent"
	}
}

// Check decides whether the file at path may be used. A file is kept when
// nothing contradicts it: its sidecar, if any, records its hash, and it
// matches checksum, when the center declares one ("sha256:<hex>"). A
// declared checksum outranks the sidecar, since it describes the file as
// served. A file that fails either, or whose sidecar cannot be read, is
// removed along with its sidecar.
//
// The error reports what could not be done, such as reading the file or
// removing it; the State is still the best answer.
func Check(path, checksum string) (State, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Absent, nil
		}
		return Absent, err
	}
	ok, err := trusted(path, checksum)
	if err != nil {
		return Absent, err
	}
	if ok {
		return Kept, nil
	}
	return Evicted, remove(path)
}

// trusted reports whether nothing contradicts the file at path. An
// unreadable sidecar contradicts it.
func trusted(path, checksum string) (bool, error) {
	rec, err := readSidecar(path)
	if err != nil {
		return false, nil
	}
	var got string
	if checksum != "" || (rec != nil && rec.Hash != "") {
		if got, err = hashFile(path); err != nil {
			return false, err
		}
	}
	if checksum != "" && got != checksum {
		return false, nil
	}
	if rec != nil && rec.Hash != "" && got != rec.Hash {
		return false, nil
	}
	return true, nil
}

// Recorded returns the digest ("sha256:<hex>") and size the sidecar beside
// path records, without reading the file. It reports false when there is no
// sidecar, it cannot be read, or it records no hash; size is -1 when the
// sidecar records none.
func Recorded(path string) (hash string, size int64, ok bool) {
	rec, err := readSidecar(path)
	if err != nil || rec == nil || rec.Hash == "" {
		return "", -1, false
	}
	size = -1
	if rec.Size != nil {
		size = *rec.Size
	}
	return rec.Hash, size, true
}

// remove deletes a file and its sidecar.
func remove(path string) error {
	return errors.Join(removeIfThere(path), removeIfThere(sidecarPath(path)))
}

func removeIfThere(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Staged is a file being written beside its destination. Nothing is visible
// at the destination until Commit succeeds. Discard it when done, whether or
// not it was committed.
type Staged struct {
	f    *os.File
	dest string
	// hash digests every byte written, so the file need not be read again
	// to check a declared checksum or to record it in the sidecar.
	hash hash.Hash
}

// Stage starts a file that will be committed to dest, creating dest's
// directory if needed.
func Stage(dest string) (*Staged, error) {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(dest), "."+filepath.Base(dest)+".part.*")
	if err != nil {
		return nil, err
	}
	return &Staged{f: f, dest: dest, hash: sha256.New()}, nil
}

// Write appends to the staged file.
func (s *Staged) Write(p []byte) (int, error) {
	n, err := s.f.Write(p)
	s.hash.Write(p[:n])
	return n, err
}

// Rewind empties the staged file, so a transfer that is retried starts over
// rather than appending to what an earlier attempt left.
func (s *Staged) Rewind() error {
	if err := s.f.Truncate(0); err != nil {
		return err
	}
	s.hash.Reset()
	_, err := s.f.Seek(0, io.SeekStart)
	return err
}

// Commit verifies the staged file, renames it to its destination and records
// rec in its sidecar, returning its size. It fails, and leaves the
// destination as it was, when the file is empty, when size is not negative
// and the file is another size, or when checksum is declared and the file
// does not match it.
func (s *Staged) Commit(size int64, checksum string, rec Record) (int64, error) {
	n, err := s.publish(size, checksum)
	if err != nil {
		return 0, err
	}
	return n, writeSidecar(s.dest, rec, s.sum(), n)
}

// sum is the "sha256:<hex>" digest of what has been written.
func (s *Staged) sum() string { return "sha256:" + hex.EncodeToString(s.hash.Sum(nil)) }

// publish checks the staged file and renames it into place, without a
// sidecar.
func (s *Staged) publish(size int64, checksum string) (int64, error) {
	if err := s.f.Sync(); err != nil {
		return 0, err
	}
	info, err := s.f.Stat()
	if err != nil {
		return 0, err
	}
	if err := s.f.Close(); err != nil {
		return 0, err
	}
	n := info.Size()
	switch {
	case n == 0:
		return 0, fmt.Errorf("%s: no data", s.dest)
	case size >= 0 && n != size:
		return 0, fmt.Errorf("%s: got %d bytes, expected %d", s.dest, n, size)
	}
	if checksum != "" {
		if got := s.sum(); got != checksum {
			return 0, fmt.Errorf("%s: checksum %s does not match declared %s", s.dest, got, checksum)
		}
	}
	if err := os.Chmod(s.f.Name(), 0o644); err != nil {
		return 0, err
	}
	return n, os.Rename(s.f.Name(), s.dest)
}

// Discard removes the staged file. After a successful Commit there is
// nothing left to remove, so it is safe to defer.
func (s *Staged) Discard() {
	s.f.Close()
	os.Remove(s.f.Name())
}

// Expand gunzips archive into plain, records rec beside plain, and removes
// the archive and its sidecar. The expansion is staged, so a crash part way
// leaves the archive intact and no partial plain file.
func Expand(archive, plain string, rec Record) error {
	in, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer in.Close()
	zr, err := gzip.NewReader(in)
	if err != nil {
		return fmt.Errorf("%s: %w", archive, err)
	}
	defer zr.Close()

	st, err := Stage(plain)
	if err != nil {
		return err
	}
	defer st.Discard()
	if _, err := io.Copy(st, zr); err != nil {
		return fmt.Errorf("%s: %w", archive, err)
	}
	if _, err := st.Commit(-1, "", rec); err != nil {
		return err
	}
	in.Close()
	return remove(archive)
}

// sidecar is the JSON record beside a file, in the Python lockfile's
// product shape.
type sidecar struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Timestamp   string `json:"timestamp"`
	URL         string `json:"url"`
	// Hash is "sha256:<hex>", matching the Python hash_file format.
	Hash string `json:"hash"`
	// Size is a pointer because the Python model allows null.
	Size         *int64        `json:"size"`
	Sink         string        `json:"sink"`
	Alternatives []alternative `json:"alternatives"`
}

type alternative struct {
	URL string `json:"url"`
}

func sidecarPath(path string) string { return path + SidecarSuffix }

// readSidecar loads the sidecar beside path; with none it returns nil.
func readSidecar(path string) (*sidecar, error) {
	b, err := os.ReadFile(sidecarPath(path))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var rec sidecar
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, fmt.Errorf("%s: %w", sidecarPath(path), err)
	}
	return &rec, nil
}

// writeSidecar records the file at path, whose digest is hash and whose size
// is size.
func writeSidecar(path string, rec Record, hash string, size int64) error {
	b, err := json.MarshalIndent(sidecar{
		Name:         rec.Product,
		Timestamp:    time.Now().UTC().Format(time.RFC3339Nano),
		URL:          rec.URL,
		Hash:         hash,
		Size:         &size,
		Sink:         path,
		Alternatives: []alternative{},
	}, "", "  ")
	if err != nil {
		return err
	}
	// The sidecar is staged like any other file, so a reader never sees a
	// half-written record. The Python writer truncates in place.
	st, err := Stage(sidecarPath(path))
	if err != nil {
		return err
	}
	defer st.Discard()
	if _, err := st.Write(b); err != nil {
		return err
	}
	_, err = st.publish(-1, "")
	return err
}

// hashFile returns the "sha256:<hex>" digest of the file at path.
func hashFile(path string) (string, error) {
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
