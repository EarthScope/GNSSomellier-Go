package bundle_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/internal/bundle"
	"github.com/EarthScope/GNSSomellier-Go/specs"
)

func TestLoadUsesEmbeddedSpecs(t *testing.T) {
	t.Setenv(bundle.EnvVar, "")
	t.Chdir(t.TempDir()) // nothing to find by walking up
	s, err := bundle.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.Root != "embedded" {
		t.Errorf("Root = %q, want embedded", s.Root)
	}
	if len(s.Centers) != 16 {
		t.Errorf("centers = %d, want 16", len(s.Centers))
	}
	if len(s.Local) != 1 {
		t.Errorf("local specs = %d, want 1", len(s.Local))
	}
}

func TestEnvVarOverridesEmbedded(t *testing.T) {
	dir := t.TempDir()
	err := fs.WalkDir(specs.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dir, p), 0o755)
		}
		b, err := specs.FS.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, p), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "centers", "kasi_config.yaml")); err != nil {
		t.Fatal(err)
	}
	t.Setenv(bundle.EnvVar, dir)
	s, err := bundle.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.Root != dir || len(s.Centers) != 15 {
		t.Errorf("Root=%q centers=%d, want %q 15", s.Root, len(s.Centers), dir)
	}
}

func TestEnvVarPointingNowhereNamesTheVariable(t *testing.T) {
	t.Setenv(bundle.EnvVar, filepath.Join(t.TempDir(), "absent"))
	_, err := bundle.Load()
	if err == nil || !strings.Contains(err.Error(), bundle.EnvVar) {
		t.Fatalf("err = %v, want mention of %s", err, bundle.EnvVar)
	}
}
