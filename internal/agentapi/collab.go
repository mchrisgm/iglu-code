package agentapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
)

// CollabPort is where the owner's editor finds the collaboration server on
// the igloo's loopback, and CollabGuestPorts the first of the ports where the
// guests' editors do (spec §12.19). None can be hosted.
const (
	CollabPort       = 8086
	CollabGuestPorts = 41980
	// MaxCollabPeople bounds a Collab: ten guests, and support staff.
	MaxCollabPeople = 20
)

// CollabExtensions is where the template keeps the extensions of a guest's
// editor.
const CollabExtensions = "/opt/iglu/collab/extensions"

// Collab is POST /collab: who works in the igloo beside its owner (spec
// §12.19, §20). It replaces what the agent had.
type Collab struct {
	// Server is the collaboration server's address, and Token what the owner
	// is known by there. Both are empty while nobody shares VS Code.
	Server string         `json:"server,omitempty"`
	Token  string         `json:"token,omitempty"`
	People []CollabPerson `json:"people"`
	// Hidden are the names and patterns that the owner's editor never shows
	// anyone (sharing.deny_globs), beside those of git and .env files.
	Hidden []string `json:"hidden,omitempty"`
}

// The roles of a CollabPerson. Support staff work as the igloo's own user.
const (
	CollabPair    = "pair"
	CollabWatch   = "watch"
	CollabSupport = "support"
)

// CollabPerson is one person and what they get of their own in the igloo.
type CollabPerson struct {
	// ID is the user's id in Iglu.
	ID       string `json:"id"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Editor   bool   `json:"editor,omitempty"`
	Terminal bool   `json:"terminal,omitempty"`
	// Token is what a guest is known by at the collaboration server.
	Token string `json:"token,omitempty"`
}

// CollabHash names c's content, as EditorHash does.
func CollabHash(c Collab) string {
	b, _ := json.Marshal(c)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// SetCollab implements POST /collab.
func (c *Client) SetCollab(ctx context.Context, req Collab) error {
	return c.do(ctx, http.MethodPost, "/collab", req, nil)
}

// PersonConn implements POST /collab/connect: a connection to person's own
// editor or terminal ("vscode" or "terminal"), for as long as ctx lasts. A
// *Refused with status 404 means that it does not run, one with 412 that it
// cannot on this node's kernel.
func (c *Client) PersonConn(ctx context.Context, person, app string) (Stream, error) {
	return c.stream(ctx, "/collab/connect?"+url.Values{"person": {person}, "app": {app}}.Encode())
}
