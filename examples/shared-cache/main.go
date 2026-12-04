// Shared-cache shows two programs using one directory, as two ECS tasks with
// a shared file system would.
//
// The first task ("fetch") downloads a dependency into the directory. The
// second ("use") finds the same files there without contacting any server.
// Nothing is passed between them except the dependency's name and the date.
//
//	go run ./examples/shared-cache                    # both, in a temporary directory
//	go run ./examples/shared-cache fetch /mnt/shared  # the first task
//	go run ./examples/shared-cache use /mnt/shared    # the second task
//
// Two things to know:
//
//   - The tasks do not lock the directory. If two "fetch" tasks run at once,
//     both may download the same file. That is wasteful but safe: a file is
//     written under a temporary name and renamed when it is whole, so a
//     reader never sees half a file.
//   - "use" may run before "fetch" has finished. It then reports that the set
//     is not complete, and should be run again later.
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

const dependency = "gipsyx-final"

var day = time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)

func main() {
	if len(os.Args) == 3 {
		role, dir := os.Args[1], os.Args[2]
		switch role {
		case "fetch":
			fetch(dir)
		case "use":
			use(dir)
		default:
			log.Fatalf("unknown role %q: want fetch or use", role)
		}
		return
	}

	// No arguments: run both tasks, one after the other.
	dir, err := os.MkdirTemp("", "gnssommelier-shared-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	fetch(dir)
	use(dir)
}

// fetch is the first task: it makes the dependency complete in dir.
func fetch(dir string) {
	a, err := defaults.App(app.Options{BaseDir: dir})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	result, err := a.Dependency(dependency).On(day).Resolve(context.Background(), resolve.Options{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("fetch: the files are in", dir)
	for _, item := range result.Items {
		fmt.Printf("  %-8s %s\n", item.Status, item.Requirement.Product)
	}
}

// use is the second task: it has its own App on the same directory, and only
// looks there. LocalOnly means no server is contacted.
func use(dir string) {
	a, err := defaults.App(app.Options{BaseDir: dir})
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	result, err := a.Dependency(dependency).On(day).Resolve(context.Background(), resolve.Options{LocalOnly: true})
	if err != nil {
		// Some file is not there yet. The result says which.
		fmt.Println("use: the set is not complete yet; run fetch first, or try again later")
		for _, item := range result.Items {
			fmt.Printf("  %-8s %s\n", item.Status, item.Requirement.Product)
		}
		os.Exit(1)
	}
	fmt.Println("use: found every file without asking a server")
	for _, item := range result.Items {
		fmt.Printf("  %-14s %s\n", item.Requirement.Product, item.Path)
	}
}
