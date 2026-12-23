// Package scripts carries the host scripts a program runs itself.
package scripts

import _ "embed"

// CheckStorageEncryption is check-storage-encryption.sh, which iglu-hostd
// runs for Iglu (spec §18), so that a check asked for from the dashboard and
// one an operator starts by hand are the same check.
//
//go:embed check-storage-encryption.sh
var CheckStorageEncryption string
