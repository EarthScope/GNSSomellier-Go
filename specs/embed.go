// Package specs holds the YAML specifications the catalog is built from.
//
// The files are a vendored copy of gpm-specs (the Python packages' spec data),
// embedded so the binary needs nothing on disk. They are refreshed only by
// scripts/sync-specs.sh; SOURCE records the upstream commit they came from.
// This package is data: it imports nothing beyond embed.
package specs

import "embed"

// FS holds meta/, products/, centers/ and local/.
//
//go:embed meta/*.yaml products/*.yaml centers/*.yaml local/*.yaml
var FS embed.FS
