package specifications

import (
	"strings"
	"testing"
	"testing/fstest"
)

// A key the Go resolver does not implement must fail the load rather than be
// dropped, so a spec never silently loses meaning (PRIDE's bundles would
// otherwise stop keeping orbit and clock from one centre).
func TestLoadDependenciesRejectsUnknownKeys(t *testing.T) {
	cases := map[string]struct{ yaml, key string }{
		"top level": {
			yaml: "name: x\nbundles:\n  - name: b\n    members: [ORBIT]\n    coherence: [AAA]\ndependencies:\n  - spec: ORBIT\n",
			key:  "bundles",
		},
		"dependency": {
			yaml: "name: x\ndependencies:\n  - spec: LEAP_SEC\n    refresh_on_force: false\n",
			key:  "refresh_on_force",
		},
		"preference": {
			yaml: "name: x\npreferences:\n  - parameter: AAA\n    sorting: [COD]\n    order: asc\ndependencies:\n  - spec: ORBIT\n",
			key:  "order",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fsys := fstest.MapFS{"d.yaml": {Data: []byte(tc.yaml)}}
			_, err := LoadDependencyFS(fsys, "d.yaml")
			if err == nil {
				t.Fatalf("loaded a spec with %q; want an error", tc.key)
			}
			if !strings.Contains(err.Error(), tc.key) || !strings.Contains(err.Error(), "d.yaml") {
				t.Fatalf("error %q should name the key %q and the file", err, tc.key)
			}
		})
	}
}

func TestLoadDependenciesAcceptsSupportedKeys(t *testing.T) {
	const doc = `name: x
description: d
package: P
task: PPP
preferences:
  - parameter: TTT
    sorting: [FIN, RAP]
    description: d
dependencies:
  - spec: ORBIT
    required: false
    description: d
    constraints:
      TTT: FIN
`
	s, err := LoadDependencyFS(fstest.MapFS{"d.yaml": {Data: []byte(doc)}}, "d.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Requirements) != 1 || s.Requirements[0].IsRequired() || len(s.Preferences) != 1 {
		t.Fatalf("parsed %+v", s)
	}
}
