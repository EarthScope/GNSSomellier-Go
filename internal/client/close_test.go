package client

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Close is where a run's observations reach disk; it lives in package client to
// reach the store without contacting a host.
func TestCloseSavesObservedHealth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "hosts.json")
	c, err := New(Config{HealthFile: path})
	if err != nil {
		t.Fatal(err)
	}
	const host = "ftp://down.test"
	c.health.Observe(host, false)
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("health file not written: %v", err)
	}
	var got struct {
		Version int
		Hosts   map[string]json.RawMessage
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("health file is not JSON: %v", err)
	}
	if _, ok := got.Hosts[host]; got.Version != 1 || !ok {
		t.Errorf("got %+v, want version 1 recording %s", got, host)
	}
}
