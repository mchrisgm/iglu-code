package agentapi

import (
	"context"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/release"
)

// Protocol numbers what an agent can do for Iglu. Raise it, and add a line to
// docs/compatibility.md, when Iglu starts to need something that older agents do
// not have. Iglu works with this number and the one before (spec §15.4).
//
//	0  agents from before protocols were numbered
//	1  POST /agent/update, with the editor extensions; a copy of the igloo's
//	   disk enrols as an igloo of its own; GET /work-archive?without=;
//	   POST /sanitise; POST /collab, with an editor and a terminal for each guest
const Protocol = 1

// ProtocolUpdate is the first protocol whose agents can update themselves.
const ProtocolUpdate = 1

// ProtocolCopy is the first protocol whose agents notice that their disk was
// copied to another igloo (spec §25.1).
const ProtocolCopy = 1

// ProtocolGuests is the first protocol whose agents run an editor and a
// terminal for each guest and support person (spec §12.19).
const ProtocolGuests = 1

// Supported says whether this Iglu still works with an agent of a protocol. A
// newer one counts: it is there while a server goes back to its last version.
func Supported(protocol int) bool { return protocol >= Protocol-1 }

// UpdateTimeout is how long an agent may take to fetch and check a new agent,
// and to install the editor extensions.
const UpdateTimeout = 5 * time.Minute

// Update is a new agent, and the editor extensions of the same release.
type Update struct {
	release.File
	Clients []release.File `json:"clients,omitempty"`
}

// Update implements POST /agent/update: the agent fetches the files that u
// describes from Iglu, checks their signatures, installs the extensions and
// starts as the new agent.
func (c *Client) Update(ctx context.Context, u Update) error {
	long := *c.hc
	long.Timeout = UpdateTimeout
	return c.call(ctx, &long, http.MethodPost, "/agent/update", u, nil)
}
