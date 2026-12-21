package agentapi

import (
	"context"
	"net/http"
	"regexp"
)

// SiteSpec is one hosted site the igloo serves (spec §24.1, §24.2). Iglu's
// edge reaches it on Relay (a live port, through a relay to 127.0.0.1:Port)
// or Static (a live folder, served by the agent); a snapshot never comes here.
type SiteSpec struct {
	// ID is the site's UUID; a managed process runs as iglu-site-<ID>.
	ID     string `json:"id"`
	Type   string `json:"type"` // live_port or static_live
	Port   int    `json:"port,omitempty"`
	Relay  int    `json:"relay,omitempty"`
	Static int    `json:"static,omitempty"`
	// Folder is an absolute path under /home/dev/work.
	Folder  string       `json:"folder,omitempty"`
	Process *SiteProcess `json:"process,omitempty"`
}

// SiteProcess is a managed process: argv, never a shell line.
type SiteProcess struct {
	Argv    []string          `json:"argv"`
	Workdir string            `json:"workdir,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// SitesRequest is POST /sites/apply: every site the igloo serves now. A site
// not named is stopped and its unit removed.
type SitesRequest struct {
	Sites []SiteSpec `json:"sites"`
}

// SiteState is one site's health as the agent sees it.
type SiteState struct {
	ID string `json:"id"`
	// Up says something answers on the site's port, or its folder exists.
	Up    bool   `json:"up"`
	Error string `json:"error,omitempty"`
}

// SitesApplied answers POST /sites/apply.
type SitesApplied struct {
	Sites []SiteState `json:"sites"`
}

// Ports answers GET /ports: the listening TCP sockets, with their processes.
type Ports struct {
	Ports []Listener `json:"ports"`
}

// SiteID is a site's UUID as it may appear in a unit name.
var SiteID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// The ranges sites listen on in an igloo (spec §24.1).
const (
	// RelayFirst is the first loopback relay port.
	RelayFirst = 40000
	// RelayLast is the last loopback relay port.
	RelayLast = 40999
	// StaticFirst is the first static folder port.
	StaticFirst = 41000
	// StaticLast is the last static folder port.
	StaticLast = 41999
)

// ListeningPorts implements GET /ports.
func (c *Client) ListeningPorts(ctx context.Context) (Ports, error) {
	var out Ports
	return out, c.do(ctx, http.MethodGet, "/ports", nil, &out)
}

// ApplySites implements POST /sites/apply.
func (c *Client) ApplySites(ctx context.Context, req SitesRequest) (SitesApplied, error) {
	var out SitesApplied
	return out, c.do(ctx, http.MethodPost, "/sites/apply", req, &out)
}
