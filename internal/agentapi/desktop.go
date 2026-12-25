package agentapi

import (
	"context"
	"net/http"
	"time"
)

// Windows igloos (spec §12.18) are reached over remote desktop, by Iglu's
// guacd alone, as one local user.
const (
	DesktopPort = 3389
	DesktopUser = "iglu"
)

// Where the agent keeps its things in a Windows igloo. State is for the agent
// alone, Public is readable by the user, and Run has the sockets that the
// user's programs reach the agent on. The template puts Iglu's own programs in
// Programs.
const (
	WindowsPrograms = `C:\Program Files\Iglu`
	WindowsHome     = `C:\Users\` + DesktopUser
	WindowsState    = `C:\ProgramData\Iglu\state`
	WindowsPublic   = `C:\ProgramData\Iglu\public`
	WindowsRun      = `C:\ProgramData\Iglu\run`
	WindowsSpool    = `C:\ProgramData\Iglu\hooks` // HooksSpool there
)

// Desktop is POST /desktop: the user's new password, which nobody sees,
// whether they are an administrator (features.sudo), and the address of the
// server that activates Windows, or nothing to leave that as it is.
type Desktop struct {
	Password         string `json:"password"`
	Sudo             bool   `json:"sudo"`
	ActivationServer string `json:"activation_server,omitempty"`
}

// DesktopReady is the answer: the SHA-256 of the certificate that the remote
// desktop service shows, which guacd is told to expect.
type DesktopReady struct {
	CertSHA256 string `json:"cert_sha256"`
}

// DesktopState is the part of GET /status that only a Windows igloo has.
type DesktopState struct {
	// Missing is what Iglu has yet to give of DesktopParts. The agent keeps
	// them in memory only, so they are gone when Windows or the agent starts
	// again, and Iglu gives them again.
	Missing []string `json:"missing,omitempty"`
	// Drives says what went wrong with attached network drives, by slug.
	Drives map[string]string `json:"drives,omitempty"`
}

// The parts that a Windows igloo is given.
const (
	DesktopPassword = "password"
	DesktopConfig   = "config"
	DesktopSecrets  = "secrets"
	DesktopData     = "data"
)

// DesktopParts are all of them.
var DesktopParts = []string{DesktopPassword, DesktopConfig, DesktopSecrets, DesktopData}

// DesktopTimeout bounds POST /desktop: Windows starts its remote desktop service
// some time after the agent.
const DesktopTimeout = 3 * time.Minute

// SetDesktop implements POST /desktop.
func (c *Client) SetDesktop(ctx context.Context, d Desktop) (DesktopReady, error) {
	var out DesktopReady
	long := *c.hc
	long.Timeout = DesktopTimeout
	return out, c.call(ctx, &long, http.MethodPost, "/desktop", d, &out)
}
