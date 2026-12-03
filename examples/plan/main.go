// Plan shows where a query would look, without contacting any server.
// Use it to understand why a search does or does not find something.
//
//	go run ./examples/plan
package main

import (
	"fmt"
	"log"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
)

func main() {
	a, err := defaults.App(app.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// Targets plans the query. Each target is one directory on one server,
	// and the start of the filename to look for there. The more the query
	// pins down, the longer that known start is. Names without a readable form use
	// the field's code: PPP is the project, SMP the sampling, V the version.
	targets, err := a.Query().
		ForProduct("ORBIT").
		On(day).
		Where("prodquality", "FINAL").
		Where("analysiscenter", "COD").
		Where("PPP", "OPS").
		Where("SMP", "05M").
		Where("V", "0").
		Targets()
	if err != nil {
		log.Fatal(err)
	}

	for _, t := range targets {
		fmt.Printf("%-6s %s/%s\n", t.Source, t.Server.URL(), t.Dir)
		fmt.Printf("       files starting %s\n", t.Prefix)
	}
	fmt.Println(len(targets), "place(s) to look")
}
