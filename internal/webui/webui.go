// Package webui holds the built web app, embedded in the server binary so Iglu
// ships as one file (spec §3). The files come from `make web-build`, which
// compiles web/ into dist/ next to this file; they are not committed.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Files returns the web app: index.html at the root and hashed files under
// assets/.
func Files() fs.FS {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // "dist" is a constant, valid path: this cannot happen
	}
	return files
}
