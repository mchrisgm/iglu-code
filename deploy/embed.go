// Package deploy carries the deployment files a command prints.
package deploy

import _ "embed"

// GatewayNFT is igloo-gateway.nft, the igloo gateway's forwarding rules.
//
//go:embed igloo-gateway.nft
var GatewayNFT string
