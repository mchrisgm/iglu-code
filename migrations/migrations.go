// Package migrations holds Iglu's goose SQL migrations, embedded in the binary
// and applied on startup (spec §27).
//
// Migrations are expand/contract only (spec §15.4): a release may add tables and
// columns and stop using old ones, but destructive changes wait for a later
// release, so versions N and N-1 can run against the same schema.
package migrations

import "embed"

// FS contains every migration file, in goose's NNNNN_name.sql format.
//
//go:embed *.sql
var FS embed.FS
