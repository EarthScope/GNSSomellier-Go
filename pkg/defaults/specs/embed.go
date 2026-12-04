// Package specs holds the YAML specifications the catalog is built from.
//
// Most files are a vendored copy of gpm-specs (the Python packages' spec
// data), embedded so the binary needs nothing on disk. They were copied from
// EarthScope/GNSS-PPP-ETL at commit 8758b874 by scripts/sync-specs.sh, which
// was removed in b6f7be8.
//
// Some files are this implementation's own, and the sync leaves them alone:
//
//   - every file with "gipsyx" in its name: the JPL native GipsyX parameter,
//     format, products, offerings at JPL, cache layout and dependencies, each
//     in the folder for its kind;
//   - query/, the readable names for parameters;
//   - dependencies/, the built-in dependencies.
//
// This package is data: it imports nothing beyond embed.
package specs

import "embed"

// FS holds meta/, query/, formats/, products/, centers/, cache/ and
// dependencies/. Upstream keeps the format spec in products/ and calls cache/
// local/; the sync moves and renames them.
//
//go:embed meta/*.yaml query/*.yaml formats/*.yaml products/*.yaml centers/*.yaml cache/*.yaml dependencies/*.yaml
var FS embed.FS
