// Search finds a product for one day and prints where it is.
//
//	go run ./examples/search
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
)

func main() {
	// An App knows every product and every data center. Close it when done.
	a, err := defaults.App(app.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// Ask for CODE's final orbit for that day, from the CDDIS data center.
	// Remove Sources to ask every center that has orbits (slower).
	report, err := a.Query().
		ForProduct("ORBIT").
		On(day).
		Where("prodquality", "FINAL").
		Where("analysiscenter", "COD").
		FromHostSources("CDDIS").
		Search(context.Background())
	if err != nil {
		log.Fatal(err)
	}

	for _, file := range report.Results {
		fmt.Println(file.Filename)
		fmt.Println("  at", file.URI())
	}
	fmt.Println(len(report.Results), "file(s) found")
}
