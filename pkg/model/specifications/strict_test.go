package specifications

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults/specs"
)

// A key with no field behind it must fail the load, naming the file, rather
// than be dropped: a misspelt spec key would otherwise silently lose meaning.
func TestStrictRejectsUnknownKeys(t *testing.T) {
	cases := map[string]struct {
		file, yaml string
		load       func(fs.FS, string) error
	}{
		"params": {
			file: "meta.yaml",
			yaml: "DDD:\n  - pattern: '\\d{3}'\n    bogus: 1\n",
			load: func(f fs.FS, n string) error { _, err := LoadParameters(f, n); return err },
		},
		"formats": {
			file: "format.yaml",
			yaml: "RINEX:\n  name: RINEX\n  bogus: 1\n  versions:\n    '3':\n      name: v3\n",
			load: func(f fs.FS, n string) error { _, err := LoadFormats(f, n); return err },
		},
		"products": {
			file: "product.yaml",
			yaml: "name: p\nbogus: 1\nproducts:\n  ORBIT:\n    description: orbit\n",
			load: func(f fs.FS, n string) error { _, err := LoadProducts(f, n); return err },
		},
		"center": {
			file: "center.yaml",
			yaml: "id: X\nbogus: 1\n",
			load: func(f fs.FS, n string) error { _, err := LoadCenter(f, n); return err },
		},
		"local": {
			file: "local.yaml",
			yaml: "name: L\nbogus: 1\n",
			load: func(f fs.FS, n string) error { _, err := LoadCache(f, n); return err },
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fsys := fstest.MapFS{tc.file: {Data: []byte(tc.yaml)}}
			err := tc.load(fsys, tc.file)
			if err == nil {
				t.Fatal("unknown key accepted")
			}
			for _, want := range []string{tc.file, "bogus"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not mention %q", err, want)
				}
			}
		})
	}
}

func TestCenterIDXorExtends(t *testing.T) {
	load := func(y string) (*CenterSpec, error) {
		return LoadCenter(fstest.MapFS{"c.yaml": {Data: []byte(y)}}, "c.yaml")
	}

	s, err := load("id: X\n")
	if err != nil || s.ID != "X" || s.Extends != "" {
		t.Errorf("id only: got %+v, %v", s, err)
	}

	s, err = load("extends: JPL\nproducts:\n  - id: P\n    product_name: ORBIT\n")
	if err != nil || s.ID != "" || s.Extends != "JPL" || len(s.Products) != 1 {
		t.Errorf("extends only: got %+v, %v", s, err)
	}

	for name, y := range map[string]string{"both": "id: X\nextends: JPL\n", "neither": "name: nothing\n"} {
		_, err := load(y)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		for _, want := range []string{"id", "extends"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %q does not mention %q", name, err, want)
			}
		}
	}
}

func TestLoadParametersRejectsUnknownEntryKey(t *testing.T) {
	fsys := fstest.MapFS{"m.yaml": {Data: []byte("DDD:\n  - patern: x\n")}}
	_, err := LoadParameters(fsys, "m.yaml")
	if err == nil || !strings.Contains(err.Error(), "patern") || !strings.Contains(err.Error(), "DDD") {
		t.Fatalf("got %v, want an error naming DDD and patern", err)
	}
}

func TestEmbeddedSpecsDecodeStrictly(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Error(err)
		}
	}
	_, err := LoadParameters(specs.FS, "meta/meta_spec.yaml")
	check(err)
	_, err = LoadFormats(specs.FS, "formats/format_spec.yaml")
	check(err)
	_, err = LoadProducts(specs.FS, "products/product_spec.yaml")
	check(err)
	for pattern, load := range map[string]func(fs.FS, string) error{
		"centers/*.yaml": func(f fs.FS, n string) error { _, err := LoadCenter(f, n); return err },
		"cache/*.yaml":   func(f fs.FS, n string) error { _, err := LoadCache(f, n); return err },
	} {
		names, err := fs.Glob(specs.FS, pattern)
		if err != nil || len(names) == 0 {
			t.Fatalf("%s: %v %v", pattern, names, err)
		}
		for _, name := range names {
			check(load(specs.FS, name))
		}
	}
}

// Each meta_spec field is a list of one-key entries merged in order. A key
// given twice in one field is an error, not last-write-wins, so a duplicated
// or mis-merged line cannot silently replace the first value.
func TestLoadParametersRejectsRepeatedKey(t *testing.T) {
	fsys := fstest.MapFS{"m.yaml": {Data: []byte(
		"YYYY:\n  - pattern: '\\d{4}'\n\nDDD:\n  - pattern: '\\d{3}'\n  - description: day\n  - pattern: '\\d{2}'\n")}}
	_, err := LoadParameters(fsys, "m.yaml")
	if err == nil {
		t.Fatal("repeated key accepted")
	}
	for _, want := range []string{"m.yaml:4", "DDD", `"pattern"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

// Each named entry records the line it was declared on.
func TestPositions(t *testing.T) {
	ps, err := LoadParameters(specs.FS, "meta/meta_spec.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps.Parameters {
		if p.Name == "SSSS" && (p.Pos != Pos{File: "meta/meta_spec.yaml", Line: 2}) {
			t.Errorf("SSSS Pos = %v, want meta/meta_spec.yaml:2", p.Pos)
		}
		if p.Pos.Line == 0 {
			t.Errorf("%s has no line", p.Name)
		}
	}
	c, err := LoadCenter(specs.FS, "centers/cddis_config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range c.Servers {
		if s.Pos.Line == 0 {
			t.Errorf("server %s has no line", s.ID)
		}
	}
	for _, cp := range c.Products {
		if cp.Pos.Line == 0 {
			t.Errorf("offering %s has no line", cp.ID)
		}
	}
}
