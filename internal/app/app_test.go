package app_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/internal/app"
)

// Commands that contact no host (centers, products, classify, catalog) must
// not create or rewrite the health file.
func TestCloseWithoutObservationsWritesNoHealthFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "hosts.json")
	c, err := app.New(app.Config{HealthFile: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("health file touched with nothing observed: stat err = %v", err)
	}
}
