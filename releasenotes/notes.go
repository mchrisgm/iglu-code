// Package releasenotes holds the release notes that ship inside the binary
// (spec §15.4) and become "What's new" for people after an upgrade (§29.1).
package releasenotes

import _ "embed"

// YAML is notes.yaml: every note, each tagged with the release it is in.
//
//go:embed notes.yaml
var YAML []byte

// Steps is steps.yaml: what an admin does by hand when upgrading, by release.
//
//go:embed steps.yaml
var Steps []byte
