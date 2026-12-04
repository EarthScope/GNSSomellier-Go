// Download fetches a product into a directory, then finds it there.
//
//	go run ./examples/download
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
)

func main() {
	// BaseDir is the local cache: downloads go there, and searches look
	// there first. This example uses a temporary directory.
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

	ctx := context.Background()
	day := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

	// Wuhan's final Earth-rotation file: a small one.
	query := a.Query().
		ForProduct("ERP").
		On(day).
		Where("prodquality", "FINAL").
		Where("analysiscenter", "WUM").
		FromHostSources("CDDIS")

	// Download fetches what the query finds.
	outcomes, _, err := query.Download(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for _, o := range outcomes {
		fmt.Println(o.Status, o.Path)
	}

	// The same query again finds the file in the cache. No server is asked.
	report, err := query.Search(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for _, file := range report.Results {
		fmt.Println("found in the cache:", file.Local())
	}
}
