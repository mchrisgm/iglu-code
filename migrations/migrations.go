// Package migrations holds Iglu's goose SQL migrations, embedded in the binary
// and applied on startup (spec §27).
//
// Migrations are expand/contract only (spec §15.4): a release may add tables and
// columns and stop using old ones, but destructive changes wait for a later
// release, so versions N and N-1 can run against the same schema.
//
// A migration that takes something away, or that an older release could not
// write to, says which release stopped using it in a line of its own:
//
//	-- contract: v1.3.0
//
// `iglu-admin upgrade` then keeps every server older than that away from it.
package migrations

import "embed"

// FS contains every migration file, in goose's NNNNN_name.sql format.
//
//go:embed *.sql
var FS embed.FS
