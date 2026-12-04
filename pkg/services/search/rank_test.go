package search_test

import (
	"slices"
	"testing"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
)

func TestPosition(t *testing.T) {
	p := search.Preference{Field: "TTT", Order: []string{"FIN", "RAP"}}
	for value, want := range map[string]int{"FIN": 0, "fin": 0, "RAP": 1, "ULT": 2, "": 2} {
		if got := p.Position(value); got != want {
			t.Errorf("Position(%q) = %d, want %d", value, got, want)
		}
	}
}

func result(name, source string, protocol catalog.Protocol, values map[string]string) search.Result {
	return search.Result{Filename: name, Source: source, Server: catalog.Server{Protocol: protocol, Host: source}, Values: values}
}

func TestRank(t *testing.T) {
	prefs := []search.Preference{
		{Field: "TTT", Order: []string{"FIN", "RAP"}},
		{Field: "AAA", Order: []string{"COD", "WUM"}},
	}
	rs := []search.Result{
		result("rap-ftp", "x", catalog.FTP, map[string]string{"TTT": "RAP", "AAA": "COD"}),
		result("fin-wum-https", "x", catalog.HTTPS, map[string]string{"TTT": "FIN", "AAA": "WUM"}),
		result("fin-cod-https", "x", catalog.HTTPS, map[string]string{"TTT": "FIN", "AAA": "COD"}),
		result("fin-cod-s3", "x", catalog.S3, map[string]string{"TTT": "FIN", "AAA": "COD"}),
		result("ult-local", "local", catalog.File, map[string]string{"TTT": "ULT", "AAA": "ESA"}),
		result("unranked", "x", catalog.FTP, map[string]string{"TTT": "XYZ"}),
	}
	search.Rank(rs, prefs)
	var got []string
	for _, r := range rs {
		got = append(got, r.Filename)
	}
	want := []string{
		"ult-local",     // already local outranks every preference
		"fin-cod-s3",    // then preferences in order; protocol only breaks the tie
		"fin-cod-https", //
		"fin-wum-https", // the second preference after the first
		"rap-ftp",       // protocol never outranks a preference
		"unranked",      // a value no preference lists sorts last
	}
	if !slices.Equal(got, want) {
		t.Errorf("Rank order = %v\n want %v", got, want)
	}
}

func TestLocalPath(t *testing.T) {
	local := search.Result{Server: catalog.Server{Protocol: catalog.File, Base: "/data"}, Dir: "2025/015", Filename: "f.SP3"}
	if got := local.LocalPath(); got != "/data/2025/015/f.SP3" {
		t.Errorf("LocalPath() = %q", got)
	}
	remote := search.Result{Server: catalog.Server{Protocol: catalog.HTTPS, Host: "example.org"}, Dir: "a", Filename: "b"}
	if got := remote.LocalPath(); got != "" {
		t.Errorf("LocalPath() of a server's file = %q, want empty", got)
	}
}
