package agentapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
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
	Folder string `json:"folder,omitempty"`
	// Index names a live folder's index file (empty is index.html), and
	// NoFallback stops a missing path from answering with it (spec §24.2).
	Index      string       `json:"index,omitempty"`
	NoFallback bool         `json:"no_fallback,omitempty"`
	Process    *SiteProcess `json:"process,omitempty"`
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

// SnapshotRequest is POST /sites/snapshot: a live folder to copy for a
// published snapshot, within Iglu's limits (spec §24.2).
type SnapshotRequest struct {
	Folder   string `json:"folder"`
	MaxBytes int64  `json:"max_bytes"`
	MaxFiles int    `json:"max_files"`
}

// StageRequest is POST /downloads/stage: files of the work folder, by their
// paths relative to it, for a download request (spec §16.2).
type StageRequest struct {
	Paths    []string `json:"paths"`
	MaxBytes int64    `json:"max_bytes"`
}

// MaxStagedFiles is how many files one download request carries (spec §16.2).
const MaxStagedFiles = 20

// StageFiles implements POST /downloads/stage: a tar of the files under
// their paths, or a 413 (SnapshotTooLarge) when they are over MaxBytes. The
// caller closes it.
func (c *Client) StageFiles(ctx context.Context, req StageRequest) (io.ReadCloser, error) {
	long := *c.hc
	long.Timeout = 0
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	resp, err := c.send(ctx, &long, http.MethodPost, "/downloads/stage", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// SnapshotTooLarge is the agent's 413 when a folder is over the limits.
const SnapshotTooLarge = http.StatusRequestEntityTooLarge

// SnapshotFolder implements POST /sites/snapshot: a tar of the folder's
// regular files, never a dotfile or a symlink. The caller closes it.
func (c *Client) SnapshotFolder(ctx context.Context, req SnapshotRequest) (io.ReadCloser, error) {
	long := *c.hc
	long.Timeout = 0
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	resp, err := c.send(ctx, &long, http.MethodPost, "/sites/snapshot", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Hostable says whether any site may ever use port p (spec §24.1): never SSH, a
// Windows desktop, whose recording and controls are in Iglu's own connection,
// Iglu's own agent and app ports, the collaboration port or the relay and
// static ranges.
func Hostable(p int) bool {
	return p >= 1 && p <= 65535 && p != 22 && p != DesktopPort && (p < 8080 || p > 8089) && p != 8788 && (p < 40000 || p > 41999)
}

// IndexName is a file name a static site may use as its index: not a path and
// not a dotfile.
var IndexName = regexp.MustCompile(`^[^./\\\x00][^/\\\x00]{0,127}$`)
