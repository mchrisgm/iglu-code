package agentapi

import (
	"context"
	"net/http"
	"time"
)

// SSHPort is where the igloo's own SSH server listens for Iglu's gateway
// (spec §26.3); the firewall opens it to Iglu's address alone.
const SSHPort = 22

// SSHKeyLife is how long a session key may be used to sign in. A session that
// has begun lasts longer than its key.
const SSHKeyLife = time.Minute

// SSHSession is POST /ssh/session: the public half of the key Iglu made for
// one session, as an authorized_keys line without options or a comment.
type SSHSession struct {
	PublicKey string `json:"public_key"`
}

// SSHReady is its answer: the igloo's own host key, which Iglu then expects.
// It arrives over the agent's pinned TLS, so an igloo that was reset or
// restored needs no other pinning.
type SSHReady struct {
	HostKey string `json:"host_key"`
}

// SSHSession implements POST /ssh/session.
func (c *Client) SSHSession(ctx context.Context, req SSHSession) (SSHReady, error) {
	var out SSHReady
	err := c.do(ctx, http.MethodPost, "/ssh/session", req, &out)
	return out, err
}
