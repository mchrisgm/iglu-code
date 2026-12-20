package agentapi

import (
	"context"
	"net/http"
	"time"
)

// RuntimesTimeout bounds POST /runtimes/apply: downloading and unpacking a
// few runtimes from the store on the igloo subnet (spec §12.22).
const RuntimesTimeout = 20 * time.Minute

// Runtime is one version to have installed, by its artifact's SHA-256 in
// the runtime store.
type Runtime struct {
	Lang    string `json:"lang"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

// RuntimesRequest is POST /runtimes/apply: the versions the igloo should
// have, and the default version of each language among them.
type RuntimesRequest struct {
	Runtimes []Runtime         `json:"runtimes"`
	Defaults map[string]string `json:"defaults"`
}

// RuntimesApplied says which versions were installed now and which were
// there already, as lang@version, and which Python and R versions have a
// Jupyter kernel and which could not get one.
type RuntimesApplied struct {
	Installed []string `json:"installed"`
	Present   []string `json:"present"`
	Kernels   []string `json:"kernels"`
	NoKernel  []string `json:"no_kernel"`
}

// ApplyRuntimes implements POST /runtimes/apply. It may take up to
// RuntimesTimeout.
func (c *Client) ApplyRuntimes(ctx context.Context, req RuntimesRequest) (RuntimesApplied, error) {
	var out RuntimesApplied
	long := *c.hc
	long.Timeout = RuntimesTimeout
	return out, c.call(ctx, &long, http.MethodPost, "/runtimes/apply", req, &out)
}
