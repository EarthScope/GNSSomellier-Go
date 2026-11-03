package archtest

// These tests enforce the package layering the module is designed around. The
// Python package documents a strict downward dependency rule and breaks it in
// several places, because nothing checks it. Here the rule is a test: an upward
// import, a core package reaching for the network, or signal handling outside
// the command layer fails the build.

import (
	"encoding/json"
	"io"
	"os/exec"
	"strings"
	"testing"
)

const module = "github.com/EarthScope/GNSSomellier-Go"

// layer assigns every internal package a rank. A package may import packages of
// its own rank or lower, never higher.
var layer = map[string]int{
	// Data: embedded spec YAML, no imports beyond embed.
	"specs": 0,
	// Primitives.
	"internal/tmpl":   0,
	"internal/flight": 0,
	// Specification decoding.
	"internal/spec": 1,
	// Pure core: resolution, workspace layout, planning.
	"internal/catalog":   2,
	"internal/workspace": 2,
	"internal/plan":      2,
	"internal/bundle":    2,
	// Effects: the only packages that talk to servers or own durable state.
	"internal/transport": 3,
	"internal/lease":     3,
	"internal/manifest":  3,
	"internal/lockfile":  3,
	"internal/health":    3,
	// Orchestration: goroutine lifetimes, dedupe, leases in use.
	"internal/discover": 4,
	"internal/fetch":    4,
	"internal/resolve":  4,
	// Composition root.
	"internal/client":   5,
	"cmd/gnssommelier":  6,
	"internal/archtest": 6,
}

// core packages must stay pure: no network, no subprocesses, no signals, and
// no reaching into the effects ring.
var core = []string{
	"internal/tmpl", "internal/flight", "internal/spec",
	"internal/catalog", "internal/workspace", "internal/plan",
}

var forbiddenInCore = []string{
	"net", "net/http", "os/exec", "os/signal",
	module + "/internal/transport",
	module + "/internal/lease",
	module + "/internal/manifest",
	module + "/internal/health",
}

type pkg struct {
	ImportPath string
	Imports    []string
	Deps       []string
}

func listPackages(t *testing.T) []pkg {
	t.Helper()
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not on PATH")
	}
	out, err := exec.Command(gobin, "list", "-deps=false", "-json", module+"/...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	var pkgs []pkg
	dec := json.NewDecoder(strings.NewReader(string(out)))
	for {
		var p pkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		pkgs = append(pkgs, p)
	}
	if len(pkgs) == 0 {
		t.Fatal("go list returned no packages")
	}
	return pkgs
}

func rel(path string) string { return strings.TrimPrefix(path, module+"/") }

func TestEveryPackageHasALayer(t *testing.T) {
	for _, p := range listPackages(t) {
		if _, ok := layer[rel(p.ImportPath)]; !ok {
			t.Errorf("%s has no layer; add it to archtest.layer", rel(p.ImportPath))
		}
	}
}

func TestNoUpwardImports(t *testing.T) {
	for _, p := range listPackages(t) {
		from := rel(p.ImportPath)
		for _, imp := range p.Imports {
			if !strings.HasPrefix(imp, module+"/") {
				continue
			}
			to := rel(imp)
			if layer[to] > layer[from] {
				t.Errorf("%s (layer %d) imports %s (layer %d)", from, layer[from], to, layer[to])
			}
		}
	}
}

func TestCoreIsPure(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not on PATH")
	}
	for _, c := range core {
		out, err := exec.Command(gobin, "list", "-deps", "-f", "{{.ImportPath}}", module+"/"+c).Output()
		if err != nil {
			t.Fatalf("go list %s: %v", c, err)
		}
		deps := map[string]bool{}
		for _, d := range strings.Fields(string(out)) {
			deps[d] = true
		}
		for _, f := range forbiddenInCore {
			if deps[f] {
				t.Errorf("core package %s depends on %s", c, f)
			}
		}
	}
}

// Process signals are translated into context causes in exactly one place.
func TestOnlyTheCommandHandlesSignals(t *testing.T) {
	for _, p := range listPackages(t) {
		for _, imp := range p.Imports {
			if imp == "os/signal" && rel(p.ImportPath) != "cmd/gnssommelier" {
				t.Errorf("%s imports os/signal; only cmd/gnssommelier may", rel(p.ImportPath))
			}
		}
	}
}
