// Dependency resolves a named set of products for one day: every file a
// processing run needs. Files already in the cache are not downloaded again.
//
//	go run ./examples/dependency
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
)

func main() {
	cache, err := os.MkdirTemp("", "gnssommelier-example-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(cache)

	a, err := defaults.App(app.Options{BaseDir: cache})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// "gipsyx-final" is built in: the six JPL files a GipsyX run needs.
	result, err := a.Dependency("gipsyx-final").On(day).Resolve(context.Background(), resolve.Options{})
	if err != nil {
		log.Fatal(err) // a required product could not be found or downloaded
	}

	// One line per product: what happened, and where the file is.
	for _, item := range result.Items {
		fmt.Printf("%-8s %-14s %s\n", item.Status, item.Requirement.Product, item.Path)
	}

	// Ask for one product's path by name.
	orbits, _ := result.Path("JPL_GNSS_POS")
	fmt.Println("satellite positions:", orbits)
}
