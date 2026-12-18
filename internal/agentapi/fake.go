package agentapi

import "context"

// Fake is the mock agent (spec §30): it answers as an enrolled agent in a
// healthy igloo would.
// shortcut: status, sync and apply-config only; jobs, the file tree, git status and staged downloads
// join it with the features that call them (§23, §16, row 15).
type Fake struct {
	Version string
}

// ApplyConfig implements the agent's POST /apply-config.
func (f Fake) ApplyConfig(context.Context, Config) (Applied, error) { return Applied{}, nil }

// Sync implements the agent's POST /sync.
func (f Fake) Sync(context.Context) error { return nil }

// Status implements the agent's GET /status.
func (f Fake) Status(context.Context) (Status, error) {
	return Status{Version: f.Version, UptimeSeconds: 1, DiskTotal: 10 << 30, DiskUsed: 2 << 30}, nil
}
