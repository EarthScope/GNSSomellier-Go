package template

import (
	"testing"
)

func TestRenderComplete(t *testing.T) {
	tpl := Compile("{YYYY}/{DDD}/products")
	got, ok := tpl.Render(Values{"YYYY": "2025", "DDD": "015"})
	if !ok || got != "2025/015/products" {
		t.Fatalf("Render = %q, %v", got, ok)
	}
}

func TestRenderPassthrough(t *testing.T) {
	tpl := Compile("CODE/{YYYY}/{TTT}")
	got, ok := tpl.Render(Values{"YYYY": "2025"})
	if ok {
		t.Fatal("expected incomplete render")
	}
	if got != "CODE/2025/{TTT}" {
		t.Fatalf("Render = %q", got)
	}
}

func TestFieldsOrderedUnique(t *testing.T) {
	tpl := Compile("{A}{B}_{A}.{C}")
	want := []string{"A", "B", "C"}
	got := tpl.Fields()
	if len(got) != len(want) {
		t.Fatalf("Fields = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Fields = %v, want %v", got, want)
		}
	}
}

// The IGS long product filename is the shape that matters most: some fields are
// pinned by the center, the rest must stay as capture groups.
func TestRegexMixedBinding(t *testing.T) {
	tpl := Compile("{AAA}{V}{PPP}{TTT}_{YYYY}{DDD}{HH}{MM}_{LEN}_{SMP}_ORB.SP3.*")
	pat := map[string]string{
		"AAA": "[A-Z]{3}", "V": "[0-9]", "PPP": "[A-Z]{3}", "TTT": "[A-Z]{3}",
		"YYYY": `\d{4}`, "DDD": `\d{3}`, "HH": `\d{2}`, "MM": `\d{2}`,
		"LEN": "[0-9]{2}[A-Z]", "SMP": "[0-9]{2}[A-Z]",
	}
	bound := Values{"AAA": "WUM", "TTT": "RAP", "YYYY": "2025", "DDD": "015", "HH": "00", "MM": "00"}
	rx, err := tpl.Regex(bound, func(f string) string { return pat[f] })
	if err != nil {
		t.Fatal(err)
	}

	const name = "WUM0MGXRAP_20250150000_01D_05M_ORB.SP3.gz"
	got := Extract(rx, name)
	if got == nil {
		t.Fatalf("no match for %q using %s", name, rx)
	}
	// Unbound fields must be recovered by name — this is what replaces the
	// Python infer_from_regex substring hunt.
	for field, want := range map[string]string{"V": "0", "PPP": "MGX", "LEN": "01D", "SMP": "05M"} {
		if got[field] != want {
			t.Errorf("field %s = %q, want %q", field, got[field], want)
		}
	}
	// A bound field is a literal, so it is not a capture group.
	if _, ok := got["AAA"]; ok {
		t.Error("bound field AAA should not capture")
	}
	// Wrong center must not match, since AAA was pinned.
	if Extract(rx, "COD0MGXRAP_20250150000_01D_05M_ORB.SP3.gz") != nil {
		t.Error("pinned AAA=WUM matched a COD filename")
	}
}

// A trailing ".*" is the specs' compression marker. Every name allows a
// compression suffix, so the marker matches what it always did for real files.
func TestRegexDotStarPreserved(t *testing.T) {
	tpl := Compile("leap.sec.*")
	rx, err := tpl.Regex(nil, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if Extract(rx, "leap.sec.gz") == nil {
		t.Errorf("%s did not match leap.sec.gz", rx)
	}
	// The literal dot must stay escaped.
	if Extract(rx, "leapXsec.gz") != nil {
		t.Error("literal dot was not escaped")
	}
}

func TestRegexDuplicateFieldName(t *testing.T) {
	tpl := Compile("{X}-{X}")
	rx, err := tpl.Regex(nil, func(string) string { return "[a-z]+" })
	if err != nil {
		t.Fatalf("duplicate field name should not error: %v", err)
	}
	if got := Extract(rx, "ab-cd"); got["X"] != "ab" {
		t.Errorf("X = %q, want ab", got["X"])
	}
}

func TestRegexAnchored(t *testing.T) {
	tpl := Compile("{A}.SP3")
	rx, _ := tpl.Regex(nil, func(string) string { return "[A-Z]{3}" })
	if Extract(rx, "xxABC.SP3yy") != nil {
		t.Error("regex should be fully anchored")
	}
}

func BenchmarkRender(b *testing.B) {
	tpl := Compile("{YYYY}/{DDD}/products")
	v := Values{"YYYY": "2025", "DDD": "015"}
	for b.Loop() {
		tpl.Render(v)
	}
}

func BenchmarkCompile(b *testing.B) {
	for b.Loop() {
		Compile("{AAA}{V}{PPP}{TTT}_{YYYY}{DDD}{HH}{MM}_{LEN}_{SMP}_ORB.SP3.*")
	}
}

func TestFieldsReturnsCopy(t *testing.T) {
	tpl := Compile("{A}{B}")
	tpl.Fields()[0] = "ZZZ"
	if got := tpl.Fields(); got[0] != "A" || got[1] != "B" {
		t.Errorf("Fields = %v after mutation", got)
	}
}
