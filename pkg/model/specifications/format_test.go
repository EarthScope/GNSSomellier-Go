package specifications

import (
	"strings"
	"testing"
	"testing/fstest"
)

const formatYAML = `
FMT:
  name: FMT
  versions:
    "1":
      name: "1"
      variants:
        default:
          name: FMT
          version: "1"
          variant: default
          parameters:
            - name: TTT
              pattern: "[A-Z]{3}"
            - name: AAA
          filename: "{AAA}{TTT}.p"
`

func TestLoadFormatsFieldRefs(t *testing.T) {
	fsys := fstest.MapFS{"f.yaml": {Data: []byte(formatYAML)}}
	s, err := LoadFormats(fsys, "f.yaml")
	if err != nil {
		t.Fatal(err)
	}
	v := s.Formats["FMT"].Versions["1"].Variants["default"]
	if len(v.Parameters) != 2 || v.Parameters[0] != (FieldRef{Name: "TTT", Pattern: "[A-Z]{3}", Pos: Pos{File: "f.yaml", Line: 13}}) ||
		v.Parameters[1].Name != "AAA" || v.Parameters[1].Pos.Line != 15 {
		t.Errorf("refs = %+v", v.Parameters)
	}
}

// A format parameter reference takes only name, pattern and description: a
// misspelt or compiled-only key fails the load.
func TestLoadFormatsRejectsUnknownRefKey(t *testing.T) {
	for _, key := range []string{"value", "values", "derivation", "patern"} {
		bad := strings.Replace(formatYAML, "            - name: AAA\n", "            - name: AAA\n              "+key+": x\n", 1)
		fsys := fstest.MapFS{"f.yaml": {Data: []byte(bad)}}
		if _, err := LoadFormats(fsys, "f.yaml"); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("key %s: err = %v, want a rejection naming it", key, err)
		}
	}
}
