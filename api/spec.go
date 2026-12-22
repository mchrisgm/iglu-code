// Package spec embeds openapi.yaml, which /api/docs renders (spec §28).
package spec

import _ "embed"

// YAML is openapi.yaml.
//
//go:embed openapi.yaml
var YAML []byte
