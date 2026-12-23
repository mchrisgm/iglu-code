package agentapi

import (
	"context"
	"net/http"
	"time"
)

// PatchTimeout bounds POST /patch: refreshing the package lists and the
// security upgrade (spec §12.7). It stays under the igloo's StuckAfter.
const PatchTimeout = 10 * time.Minute

// PackageChange is one package the upgrade installed or changed. From is
// empty for a package it newly installed.
type PackageChange struct {
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
}

// Patched is the answer to POST /patch: what changed, by package name.
type Patched struct {
	Changed []PackageChange `json:"changed"`
	// Restart says that Windows needs to start again to finish.
	Restart bool `json:"restart,omitempty"`
}

// Patch implements POST /patch. It may take up to PatchTimeout.
func (c *Client) Patch(ctx context.Context) (Patched, error) {
	var out Patched
	long := *c.hc
	long.Timeout = PatchTimeout
	return out, c.call(ctx, &long, http.MethodPost, "/patch", nil, &out)
}
