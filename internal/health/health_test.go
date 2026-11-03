package health

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

const addr = "ftp.example.org"

func TestUnreachableHostIsDownUntilDownForPasses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Open("")
		s.Observe(addr, false)
		if !s.Down(addr) {
			t.Fatal("host should be down right after a failure")
		}
		time.Sleep(DownFor - time.Second)
		if !s.Down(addr) {
			t.Fatal("host should still be down just before DownFor")
		}
		time.Sleep(time.Second)
		if s.Down(addr) {
			t.Fatal("host should no longer be down after DownFor")
		}
	})
}

func TestSuccessClearsDown(t *testing.T) {
	s := Open("")
	s.Observe(addr, false)
	s.Observe(addr, true)
	if s.Down(addr) {
		t.Fatal("a success must clear down")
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
