package agentapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"
)

// SocketPath is the agent's local socket for in-igloo clients: the Iglu
// editor extensions (spec §12.20). It is mode 0660, group dev.
const SocketPath = "/run/iglu/agent.sock"

// EditorInfo is POST /editor: what Iglu lets in-igloo clients read on the
// socket (GET /v1/igloo there). It never holds credentials. Actions with
// side effects are not offered on the socket; Links are Iglu deep links that
// run them in the browser under the signed-in user's own session.
type EditorInfo struct {
	IglooID string `json:"igloo_id"`
	Name    string `json:"name"`
	// Status is the igloo's, as Iglu has it (running, quarantined); the agent
	// says patching while it installs updates.
	Status          string `json:"status"`
	Template        string `json:"template"`
	TemplateVersion string `json:"template_version"`
	// TemplateUpdate is the template's newer current version, if any.
	TemplateUpdate string   `json:"template_update,omitempty"`
	Apps           []string `json:"apps"`
	Cores          int      `json:"cores"`
	MemoryMB       int      `json:"memory_mb"`
	DiskGB         int      `json:"disk_gb"`
	// IdleStopAt is when Iglu saves and stops the igloo if nobody uses it;
	// absent when idle stop is off.
	IdleStopAt *time.Time       `json:"idle_stop_at,omitempty"`
	Links      EditorLinks      `json:"links"`
	Sources    []EditorSource   `json:"sources"`
	Ports      []EditorPort     `json:"ports"`
	Sites      []EditorSite     `json:"sites"`
	Jobs       []EditorJob      `json:"jobs"`
	Tutorials  []EditorTutorial `json:"tutorials"`
	// Discoverable are sources the owner may ask for access to (§8.4).
	Discoverable []EditorDiscoverable `json:"discoverable"`
	// Fallbacks are the repository pins an allowed version stands in for
	// (§12.22). The agent adds them when it answers; Iglu does not send them.
	Fallbacks []EditorFallback `json:"fallbacks,omitempty"`
	// CommandsRecorded says the commands typed in the igloo's terminals are
	// recorded (§12.13), which the editors show for as long as it is so.
	CommandsRecorded bool `json:"commands_recorded,omitempty"`
}

// EditorFallback is a version a repository pins that the policy does not
// allow, and the one used instead.
type EditorFallback struct {
	Dir    string `json:"dir"`
	Lang   string `json:"lang"`
	Pinned string `json:"pinned"`
	Used   string `json:"used"`
}

// EditorLinks are deep links into Iglu, each tagged source=editor.
type EditorLinks struct {
	Igloo      string `json:"igloo"`
	Finish     string `json:"finish"`
	Settings   string `json:"settings"`
	SavePoints string `json:"save_points"`
	// HostPort opens the host dialog; clients add &port=N. RenameSite opens a
	// site's own dialog; clients add &site=NAME.
	// Help opens Iglu's help panel.
	Help       string `json:"help"`
	HostPort   string `json:"host_port"`
	RenameSite string `json:"rename_site"`
	// Downloads opens the Downloads panel (§16.2); empty when files may not
	// leave the igloo.
	Downloads string `json:"downloads,omitempty"`
	// Report opens Report a problem about this igloo (§13.5).
	Report string `json:"report"`
}

// EditorSource is an attached data source: metadata and snippets only.
type EditorSource struct {
	// Slug names the source to POST /v1/data-test.
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	Kind        string            `json:"kind"`
	Environment string            `json:"environment"`
	Mode        string            `json:"mode"`
	Status      string            `json:"status"`
	EnvVars     []string          `json:"env_vars"`
	Snippets    map[string]string `json:"snippets"`
}

// EditorDiscoverable is a source that is listed but not the owner's to use;
// URL asks for it in Iglu.
type EditorDiscoverable struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Environment string `json:"environment"`
	URL         string `json:"url"`
}

// EditorPort is a port a process in the igloo listens on.
type EditorPort struct {
	Port    int    `json:"port"`
	Process string `json:"process"`
}

// EditorSite is one of the igloo's hosted sites.
type EditorSite struct {
	Name  string `json:"name"`
	State string `json:"state"`
	URL   string `json:"url"`
}

// EditorJob is a scheduled job of the igloo.
type EditorJob struct {
	Name       string     `json:"name"`
	NextRun    *time.Time `json:"next_run,omitempty"`
	LastResult string     `json:"last_result"`
	// RunURL asks in the browser whether to run it now.
	RunURL string `json:"run_url,omitempty"`
}

// EditorTutorial is a tutorial and the owner's progress in it.
type EditorTutorial struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Required bool   `json:"required"`
	Done     bool   `json:"done"`
	// URL opens the tutorial in Iglu.
	URL string `json:"url"`
}

// SetEditor implements POST /editor.
func (c *Client) SetEditor(ctx context.Context, info EditorInfo) error {
	return c.do(ctx, http.MethodPost, "/editor", info, nil)
}

// EditorHash names info's content, so Iglu sends it again only when the
// agent's copy differs (GET /status reports the agent's EditorHash).
func EditorHash(info EditorInfo) string {
	b, _ := json.Marshal(info)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
