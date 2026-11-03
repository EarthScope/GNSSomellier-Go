package health

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

const addr = "ftp.example.org"

// The 6 h window applies across runs: a failure saved by one run marks the
// host down in the next until DownFor after that failure.
func TestUnreachableHostIsDownUntilDownForPasses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "hosts.json")
		s := Open(path)
		s.Observe(addr, false)
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
		next := Open(path)
		if !next.Down(addr) {
			t.Fatal("host should be down in the next run right after a failure")
		}
		time.Sleep(DownFor - time.Second)
		if !next.Down(addr) {
			t.Fatal("host should still be down just before DownFor")
		}
		time.Sleep(time.Second)
		if next.Down(addr) {
			t.Fatal("host should no longer be down after DownFor")
		}
	})
}

func TestOneInRunFailureIsNotDown(t *testing.T) {
	s := Open("")
	s.Observe(addr, false)
	if s.Down(addr) {
		t.Fatal("one transient failure must not demote a host for the rest of the run")
	}
}

func TestTwoInRunFailuresAreDown(t *testing.T) {
	s := Open("")
	s.Observe(addr, false)
	s.Observe(addr, false)
	if !s.Down(addr) {
		t.Fatal("a host that failed twice this run should be down")
	}
}

func TestInRunSuccessClearsInRunDown(t *testing.T) {
	s := Open("")
	s.Observe(addr, false)
	s.Observe(addr, false)
	s.Observe(addr, true)
	if s.Down(addr) {
		t.Fatal("a success this run must clear in-run demotion")
	}
}

// A host loaded down is skipped, so a success for it this run cannot happen in
// practice; if one is recorded anyway, the host stays down until the next run.
func TestLoadedDownStaysDownForTheRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts.json")
	s := Open(path)
	s.Observe(addr, false)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	next := Open(path)
	next.Observe(addr, true)
	if !next.Down(addr) {
		t.Fatal("a host loaded down must stay down for the run")
	}
	if err := next.Save(); err != nil {
		t.Fatal(err)
	}
	if Open(path).Down(addr) {
		t.Fatal("the success must still be persisted for the next run")
	}
}

func TestSaveWithoutObserveWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "hosts.json")
	if err := Open(path).Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Save with nothing observed touched the file: stat err = %v", err)
	}
}

func TestSaveWithoutObserveLeavesExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts.json")
	const junk = "{not json"
	if err := os.WriteFile(path, []byte(junk), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Open(path).Save(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != junk {
		t.Fatalf("Save with nothing observed rewrote the file: %q", b)
	}
}

func TestUnknownHostIsNotDown(t *testing.T) {
	if Open("").Down("never.seen") {
		t.Fatal("unknown host must not be down")
	}
}

func TestSaveAndReopenRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "hosts.json")
	s := Open(path)
	s.Observe(addr, false)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if !Open(path).Down(addr) {
		t.Fatal("reopened store lost the failure")
	}
}

func TestCorruptFileOpensEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Open(path)
	if s.Down("anything") {
		t.Fatal("corrupt file must open empty")
	}
	s.Observe(addr, false)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatalf("file does not parse after Save: %v", err)
	}
}

func TestUnwritableDirSaveErrorsButStoreWorks(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to a 0o500 directory")
	}
	dir := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	s := Open(filepath.Join(dir, "hosts.json"))
	s.Observe(addr, false)
	s.Observe(addr, false)
	if !s.Down(addr) {
		t.Fatal("store must keep working in memory")
	}
	if err := s.Save(); err == nil {
		t.Fatal("Save into an unwritable dir must error")
	}
}

func TestConcurrentSavesLeaveParsableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts.json")
	stores := []*Store{Open(path), Open(path)}
	var wg sync.WaitGroup
	for _, s := range stores {
		for range 50 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s.Observe(addr, false)
				_ = s.Save()
			}()
		}
	}
	wg.Wait()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatalf("torn file: %v", err)
	}
	if !Open(path).Down(addr) {
		t.Fatal("reopened store lost the failure")
	}
}
