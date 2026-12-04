package provenance_test

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/provenance"
)

var rec = provenance.Record{Product: "ORBIT", URL: "https://example.org/f"}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func sha(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

// commit stages data and commits it to dest.
func commit(t *testing.T, dest string, data []byte, size int64, checksum string) error {
	t.Helper()
	st, err := provenance.Stage(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Discard()
	if _, err := st.Write(data); err != nil {
		t.Fatal(err)
	}
	_, err = st.Commit(size, checksum, rec)
	return err
}

func entries(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func TestCommitPublishesAndRecords(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "sub", "f.SP3")
	data := []byte("orbit\n")
	if err := commit(t, dest, data, int64(len(data)), sha(data)); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, data) {
		t.Errorf("content = %q", got)
	}
	var side struct {
		Name, URL, Hash, Sink string
		Size                  *int64
	}
	b, err := os.ReadFile(dest + provenance.SidecarSuffix)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &side); err != nil {
		t.Fatal(err)
	}
	if side.Name != "ORBIT" || side.URL != rec.URL || side.Hash != sha(data) || side.Sink != dest || side.Size == nil || *side.Size != int64(len(data)) {
		t.Errorf("sidecar = %+v", side)
	}
	if es := entries(t, filepath.Dir(dest)); len(es) != 2 {
		t.Errorf("directory holds %v, want the file and its sidecar only", es)
	}
}

func TestCommitRefusesAndLeavesNothing(t *testing.T) {
	data := []byte("abc")
	for name, c := range map[string]struct {
		data     []byte
		size     int64
		checksum string
	}{
		"empty":                      {nil, -1, ""},
		"wrong size":                 {data, 4, ""},
		"checksum mismatch":          {data, -1, "sha256:0000"},
		"right checksum, wrong size": {data, 2, sha(data)},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			dest := filepath.Join(dir, "f")
			if err := commit(t, dest, c.data, c.size, c.checksum); err == nil {
				t.Fatal("Commit succeeded")
			}
			if es := entries(t, dir); len(es) != 0 {
				t.Errorf("left behind %v", es)
			}
		})
	}
}

func TestStagedRewind(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "f")
	st, err := provenance.Stage(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Discard()
	st.Write([]byte("partial first attempt"))
	if err := st.Rewind(); err != nil {
		t.Fatal(err)
	}
	st.Write([]byte("whole"))
	// The checksum is of the bytes after Rewind, so the digest kept while
	// writing must start over too.
	if _, err := st.Commit(5, sha([]byte("whole")), rec); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dest); string(got) != "whole" {
		t.Errorf("content = %q, want only what was written after Rewind", got)
	}
	if hash, size, ok := provenance.Recorded(dest); !ok || hash != sha([]byte("whole")) || size != 5 {
		t.Errorf("Recorded = %q, %d, %v; want the digest and size of what was kept", hash, size, ok)
	}
}

func TestRecordedWithoutSidecar(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(dest, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if hash, size, ok := provenance.Recorded(dest); ok || hash != "" || size != -1 {
		t.Errorf("Recorded = %q, %d, %v; want nothing for a file with no sidecar", hash, size, ok)
	}
}

func TestCheck(t *testing.T) {
	data := []byte("orbit\n")
	tests := []struct {
		name     string
		setup    func(t *testing.T, path string)
		checksum string
		want     provenance.State
		remains  bool
	}{
		{"absent", func(*testing.T, string) {}, "", provenance.Absent, false},
		{"recorded and unchanged", func(t *testing.T, p string) { commit(t, p, data, -1, "") }, "", provenance.Kept, true},
		{"no sidecar: nothing contradicts it", func(t *testing.T, p string) { os.WriteFile(p, data, 0o644) }, "", provenance.Kept, true},
		{"changed since recorded", func(t *testing.T, p string) {
			commit(t, p, data, -1, "")
			os.WriteFile(p, []byte("tampered"), 0o644)
		}, "", provenance.Evicted, false},
		{"declared checksum outranks the sidecar", func(t *testing.T, p string) { commit(t, p, data, -1, "") }, "sha256:0000", provenance.Evicted, false},
		{"declared checksum matches", func(t *testing.T, p string) { os.WriteFile(p, data, 0o644) }, sha(data), provenance.Kept, true},
		{"unreadable sidecar", func(t *testing.T, p string) {
			os.WriteFile(p, data, 0o644)
			os.WriteFile(p+provenance.SidecarSuffix, []byte("{not json"), 0o644)
		}, "", provenance.Evicted, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "f")
			tt.setup(t, path)
			got, err := provenance.Check(path, tt.checksum)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("Check = %v, want %v", got, tt.want)
			}
			if exists(path) != tt.remains {
				t.Errorf("file still there = %v, want %v", exists(path), tt.remains)
			}
			if tt.want == provenance.Evicted && exists(path+provenance.SidecarSuffix) {
				t.Error("sidecar left after eviction")
			}
		})
	}
}

func TestExpand(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "f.SP3.gz")
	plain := filepath.Join(dir, "f.SP3")
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write([]byte("payload"))
	w.Close()
	if err := commit(t, archive, buf.Bytes(), -1, ""); err != nil {
		t.Fatal(err)
	}

	if err := provenance.Expand(archive, plain, rec); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(plain); string(got) != "payload" {
		t.Errorf("expanded = %q", got)
	}
	if exists(archive) || exists(archive+provenance.SidecarSuffix) {
		t.Error("archive or its sidecar left behind")
	}
	if st, _ := provenance.Check(plain, ""); st != provenance.Kept {
		t.Errorf("expanded file is %v, want kept with its own sidecar", st)
	}
}

func TestExpandRejectsANonGzip(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "f.gz")
	os.WriteFile(archive, []byte("not gzip"), 0o644)
	if err := provenance.Expand(archive, filepath.Join(dir, "f"), rec); err == nil {
		t.Fatal("Expand succeeded on a file that is not gzip")
	}
	if !exists(archive) {
		t.Error("the archive was removed after a failed expansion")
	}
	if es := entries(t, dir); len(es) != 1 {
		t.Errorf("directory holds %v, want the archive only", es)
	}
}

func TestIsSidecar(t *testing.T) {
	for name, want := range map[string]bool{
		"f.SP3_prov.json": true, "f_lock.json": true, "f.lock": true,
		"f.SP3": false, "f.SP3.gz": false, "prov.json": false,
	} {
		if got := provenance.IsSidecar(name); got != want {
			t.Errorf("IsSidecar(%q) = %v, want %v", name, got, want)
		}
	}
}
