// Custom-dependency loads your own list of products from a YAML file and
// resolves it. Run it from the repository root, so the file path is right.
//
//	go run ./examples/custom-dependency
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
)

func main() {
	a, err := defaults.App(app.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	// Load the dependency, then tell the App about it.
	dependency, err := specifications.LoadDependency("examples/custom-dependency/my-products.yaml")
	if err != nil {
		log.Fatal(err)
	}
	if err := a.AddDependency(dependency); err != nil {
		log.Fatal(err)
	}

	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// From here it is used by name, like a built-in one. DryRun reports where
	// each file is without downloading it.
	result, err := a.Dependency("my-products").On(day).Resolve(context.Background(), resolve.Options{DryRun: true})
	if err != nil {
		log.Fatal(err)
	}
	for _, item := range result.Items {
		fmt.Printf("%-8s %-6s %s\n", item.Status, item.Requirement.Product, item.URI())
	}
}
