// Bundle resolves a dependency whose precise products must all come from the
// same analysis center and solution, and prints which one was chosen.
//
// This is a dry run: it reports where each file would come from and downloads
// nothing. It asks every data center, so it takes about a minute.
//
//	go run ./examples/bundle
package main

import (
	"context"
	"fmt"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
)

func main() {
	a, err := defaults.App(app.Options{})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer a.Close()

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// "pride-pppar-final" bundles orbit, clock, ERP, bias and attitude files:
	// mixing them from different centers would give wrong results.
	result, err := a.Dependency("pride-pppar-final").On(day).Resolve(context.Background(), resolve.Options{DryRun: true})

	for _, item := range result.Items {
		where := item.URI()
		if item.Err != nil {
			where = item.Err.Error() // why it was not found
		}
		fmt.Printf("%-11s %-10s %s\n", item.Status, item.Requirement.Product, where)
	}

	// The family is what the bundled products share, for example COD/FIN/MGX.
	for _, bundle := range result.Bundles {
		fmt.Printf("bundle %s came from %s\n", bundle.Name, bundle.Family)
	}

	// err is not nil when a required product is missing. The result still
	// says what happened to each one.
	if err != nil {
		fmt.Println("not complete: a required product was not found")
	}
}
