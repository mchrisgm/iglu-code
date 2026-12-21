// Package tutorials embeds Iglu's built-in tutorials (spec §29.3). Each YAML
// file is one tutorial in the format internal/learning reads.
package tutorials

import "embed"

// Files holds the built-in tutorials.
//
//go:embed *.yaml
var Files embed.FS
