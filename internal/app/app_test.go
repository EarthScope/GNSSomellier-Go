package app_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/internal/app"
)

func TestCloseSavesHealth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "hosts.json")
	c, err := app.New(app.Config{HealthFile: path})
	if err != nil {
		t.Fatal(err)
	}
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
	if got.Version != 1 || got.Hosts == nil || len(got.Hosts) != 0 {
		t.Errorf("got %+v, want version 1 and an empty hosts map", got)
	}
}
