package resolve

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/provenance"
)

func TestDescribeFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.SP3")
	st, err := provenance.Stage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Discard()
	st.Write([]byte("orbit"))
	if _, err := st.Commit(-1, "", provenance.Record{Product: "ORBIT"}); err != nil {
		t.Fatal(err)
	}
	want, _, _ := provenance.Recorded(path)

	it := Item{Path: path}
	it.describeFile()
	if it.Hash != want || it.Size != 5 {
		t.Errorf("committed file: Hash = %q, Size = %d; want %q, 5", it.Hash, it.Size, want)
	}

	// A file replaced behind its sidecar's back keeps its size but loses a
	// hash that is no longer its own.
	if err := os.WriteFile(path, []byte("longer orbit"), 0o644); err != nil {
		t.Fatal(err)
	}
	it.describeFile()
	if it.Hash != "" || it.Size != 12 {
		t.Errorf("replaced file: Hash = %q, Size = %d; want no hash, 12", it.Hash, it.Size)
	}

	none := Item{}
	none.describeFile()
	if none.Hash != "" || none.Size != -1 {
		t.Errorf("no path: Hash = %q, Size = %d", none.Hash, none.Size)
	}
}
