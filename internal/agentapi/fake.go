package agentapi

import "context"

// Fake is the mock agent (spec §30): it answers as an enrolled agent in a
// healthy igloo would.
// shortcut: status, sync, apply-config, clone and patch only; it clones nothing, and
// reports the repositories it is given. Jobs, the file tree and staged downloads join it with the features that call them (§23, §16, row 15).
type Fake struct {
	Version string
	Repos   []RepoStatus
}

// ApplyConfig implements the agent's POST /apply-config.
func (f Fake) ApplyConfig(context.Context, Config) (Applied, error) { return Applied{}, nil }

// Clone implements the agent's POST /clone: it clones nothing.
func (f Fake) Clone(_ context.Context, req CloneRequest) (Cloned, error) {
	return Cloned{Dir: req.Dir}, nil
}

// Sync implements the agent's POST /sync.
func (f Fake) Sync(context.Context) error { return nil }

// Status implements the agent's GET /status.
func (f Fake) Status(context.Context) (Status, error) {
	return Status{Version: f.Version, UptimeSeconds: 1, DiskTotal: 10 << 30, DiskUsed: 2 << 30, Repos: append([]RepoStatus{}, f.Repos...)}, nil
}

// Patch implements the agent's POST /patch with a made-up upgrade.
func (f Fake) Patch(context.Context) (Patched, error) {
	return Patched{Changed: []PackageChange{{Name: "libexample1", From: "1.2.3-1", To: "1.2.3-1+deb12u1"}, {Name: "libsample2", From: "0.9.1-4", To: "0.9.1-5"}}}, nil
}
