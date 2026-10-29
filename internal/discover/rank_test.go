package discover

import "testing"

// A final product on FTPS must outrank a rapid one on plain FTP when the
// preference asks for finals; transport is only a tiebreak. Files already in a
// workspace still come first.
func TestPreferencesOutrankProtocol(t *testing.T) {
	rs := []Result{
		{Filename: "rapid-on-ftp", Protocol: "ftp", Values: map[string]string{"AAA": "WUM", "TTT": "RAP"}},
		{Filename: "final-on-ftps", Protocol: "ftps", Values: map[string]string{"AAA": "WUM", "TTT": "FIN"}},
		{Filename: "cod-on-https", Protocol: "https", Values: map[string]string{"AAA": "COD", "TTT": "RAP"}},
		{Filename: "local-copy", Local: true, Values: map[string]string{"AAA": "ESA", "TTT": "RAP"}},
	}
	Rank(rs, []Preference{
		{Field: "AAA", Order: []string{"COD", "WUM"}},
		{Field: "TTT", Order: []string{"FIN", "RAP"}},
	})
	want := []string{"local-copy", "cod-on-https", "final-on-ftps", "rapid-on-ftp"}
	for i, w := range want {
		if rs[i].Filename != w {
			t.Fatalf("order = %v, want %v", names(rs), want)
		}
	}
}

func TestProtocolBreaksTies(t *testing.T) {
	rs := []Result{
		{Filename: "f", Protocol: "https", Values: map[string]string{"AAA": "COD"}},
		{Filename: "f", Protocol: "ftp", Values: map[string]string{"AAA": "COD"}},
	}
	Rank(rs, []Preference{{Field: "AAA", Order: []string{"COD"}}})
	if rs[0].Protocol != "ftp" {
		t.Errorf("equal preference: %s ranked first, want ftp", rs[0].Protocol)
	}
}

func names(rs []Result) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.Filename
	}
	return out
}
