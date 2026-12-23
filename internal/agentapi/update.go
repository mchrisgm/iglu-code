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
//	1  POST /agent/update
const Protocol = 1

// ProtocolUpdate is the first protocol whose agents can update themselves.
const ProtocolUpdate = 1

// Supported says whether this Iglu still works with an agent of a protocol. A
// newer one counts: it is there while a server goes back to its last version.
func Supported(protocol int) bool { return protocol >= Protocol-1 }

// UpdateTimeout is how long an agent may take to fetch and check a new agent.
const UpdateTimeout = 5 * time.Minute

// Update implements POST /agent/update: the agent fetches the program f
// describes from Iglu, checks its signature and starts as that one.
func (c *Client) Update(ctx context.Context, f release.File) error {
	long := *c.hc
	long.Timeout = UpdateTimeout
	return c.call(ctx, &long, http.MethodPost, "/agent/update", f, nil)
}
