// Package cliapi is what the iglu command and the server agree on (spec
// §24.7): names, scopes and versions. It imports nothing of the server, so
// the command stays small.
package cliapi

import (
	"strconv"
	"strings"
)

// ClientID is the iglu command's name as an OAuth client. It is a public
// client: it has no secret, because none could be kept in it.
const ClientID = "iglu-cli"

// Scopes of a CLI token.
const (
	ScopeTunnel     = "tunnel"
	ScopeIgloosRead = "igloos:read"
	// ScopeMCP lets the AI assistants on the computer use Iglu (spec §26.4).
	ScopeMCP = "mcp"
	// ScopeMCPWork lets them do all their person can, but for admin work, and
	// ScopeMCPAdmin that too (extension spec §52). Policies must allow both.
	ScopeMCPWork  = "mcp:work"
	ScopeMCPAdmin = "mcp:admin"
)

// AssistantScopes are what an assistant that connects to the server itself may
// be given. The iglu command never gets the last.
var AssistantScopes = []string{ScopeMCP, ScopeMCPWork, ScopeMCPAdmin}

// Scopes are what a CLI gets when it names none. It may ask for ScopeMCP
// and ScopeMCPWork too, which iglu login --mcp does.
var Scopes = []string{ScopeIgloosRead, ScopeTunnel}

// Grant types of POST /api/device/token.
const (
	DeviceGrant  = "urn:ietf:params:oauth:grant-type:device_code"
	RefreshGrant = "refresh_token"
)

const (
	// MinVersion is the oldest iglu command the server still talks to (spec
	// §15.4). Raise it when a change to the API or the tunnel breaks older
	// ones.
	MinVersion = "0.1.0"
	// DownloadURL is where the current command is.
	DownloadURL = "https://github.com/mchrisgm/iglu-code/releases/latest"
)

// Behind says how far version a is behind b: whether it is older, and by how
// many minor versions when the major one is the same. A version that is not
// a release, such as a development build's (Go calls one v0.0.0-…), is never
// behind.
func Behind(a, b string) (older bool, minors int) {
	x, okX := parse(a)
	y, okY := parse(b)
	if !okX || !okY {
		return false, 0
	}
	for i := range x {
		if x[i] != y[i] {
			if older = x[i] < y[i]; older && i == 1 {
				minors = y[1] - x[1]
			}
			return older, minors
		}
	}
	return false, 0
}

// parse reads the three numbers of a release version, such as v1.2.3. What
// follows them (-rc.1, +build) is left out.
func parse(version string) (out [3]int, ok bool) {
	core, _, _ := strings.Cut(strings.TrimPrefix(version, "v"), "-")
	core, _, _ = strings.Cut(core, "+")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, out != [3]int{}
}
