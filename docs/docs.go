// Package docs embeds the user guide, which the help panel shows by page
// (spec §29.1).
package docs

import _ "embed"

// UserGuide is user-guide.md.
//
//go:embed user-guide.md
var UserGuide []byte
