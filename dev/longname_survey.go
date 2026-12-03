//go:build ignore

// longname_survey lists one week of IGS long-name products on live servers and
// counts the version digits and compression suffixes actually in use, to judge
// whether the planner could bind them. It is read-only.
//
//	go run dev/longname_survey.go
package main

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"sort"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	pkgcatalog "github.com/EarthScope/GNSSomellier-Go/pkg/catalog"
)

// {AAA}{V}{PPP}{TTT}_{epoch}_{LEN}_{SMP}_[{station}_]{CNT}.{FMT}{suffix}
var longName = regexp.MustCompile(`^([A-Z0-9]{3})([0-9])([A-Z0-9]{3})([A-Z]{3})_\d{11}_[0-9A-Z]{3}_[0-9A-Z]{3}_(?:[A-Z0-9]{9}_)?([A-Z]{3})\.([A-Z0-9]{3})(.*)$`)

func main() {
	cl, err := app.New(app.Options{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	for _, tc := range []struct{ center, protocol, dir string }{
		{"CDDIS", "ftps", "gnss/products/2349/"},
		{"BKG", "https", "root_ftp/IGS/products/2349/"},
		{"CDDIS", "ftps", "gnss/products/2390/"},
	} {
		var srv pkgcatalog.Server
		c, _ := cl.Catalog().Center(tc.center)
		for _, s := range c.Servers() {
			if s.Protocol.String() == tc.protocol {
				srv = s
			}
		}
		entries, err := cl.Network().List(ctx, srv, tc.dir, "")
		if err != nil {
			fmt.Printf("%s %s: %v\n", tc.center, tc.dir, err)
			continue
		}
		versions, suffixes := map[string]int{}, map[string]int{}
		// versionsOf maps center+project+type+content+format to the version
		// digits seen, to find products published under more than one.
		versionsOf := map[string]map[string]bool{}
		// suffixesOf does the same for one exact name stem.
		suffixesOf := map[string]map[string]bool{}
		matched := 0
		for _, e := range entries {
			m := longName.FindStringSubmatch(e.Name)
			if m == nil {
				continue
			}
			matched++
			versions[m[2]]++
			suffixes[m[7]]++
			k := m[1] + m[3] + m[4] + m[5] + m[6]
			if versionsOf[k] == nil {
				versionsOf[k] = map[string]bool{}
			}
			versionsOf[k][m[2]] = true
			stem := e.Name[:len(e.Name)-len(m[7])]
			if suffixesOf[stem] == nil {
				suffixesOf[stem] = map[string]bool{}
			}
			suffixesOf[stem][m[7]] = true
		}
		multiV, multiS := 0, 0
		var examples []string
		for k, vs := range versionsOf {
			if len(vs) > 1 {
				multiV++
				if len(examples) < 4 {
					examples = append(examples, fmt.Sprintf("%s%v", k, keys(vs)))
				}
			}
		}
		for _, ss := range suffixesOf {
			if len(ss) > 1 {
				multiS++
			}
		}
		fmt.Printf("%s %s: %d entries, %d long-name files\n", tc.center, tc.dir, len(entries), matched)
		fmt.Printf("  version digits: %v\n", counts(versions))
		fmt.Printf("  suffixes:       %v\n", counts(suffixes))
		fmt.Printf("  products published under more than one version digit: %d of %d %v\n", multiV, len(versionsOf), examples)
		fmt.Printf("  files present under more than one suffix: %d of %d\n", multiS, len(suffixesOf))
	}
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func counts(m map[string]int) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool { return m[ks[i]] > m[ks[j]] })
	var out []string
	for _, k := range ks {
		out = append(out, fmt.Sprintf("%q×%d", k, m[k]))
	}
	return out
}
