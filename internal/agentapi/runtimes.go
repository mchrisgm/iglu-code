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
// have, the default version of each language among them, and the
// repositories whose pinned version is not allowed, with the version each
// uses instead.
type RuntimesRequest struct {
	Runtimes  []Runtime         `json:"runtimes"`
	Defaults  map[string]string `json:"defaults"`
	Overrides []Override        `json:"overrides,omitempty"`
	// Remove are versions to take out (a blocked one after its grace
	// period); their SHA-256 is not needed.
	Remove []Runtime `json:"remove,omitempty"`
	// Selected are the R, .NET and Rust versions repositories use, which mise
	// cannot switch: Iglu's own wrappers for R, Rscript and dotnet run the
	// selected version in that folder. Pinned is set when it is a fallback
	// from a version policy does not allow. Each folder named here has its
	// selections replaced (spec §12.22).
	Selected []Override `json:"selected,omitempty"`
}

// Override makes the repository in Dir (a folder in the work folder) use
// Version of Lang in place of the Pinned one, which policy does not allow
// (spec §12.22). Version must be among the request's runtimes.
type Override struct {
	Dir     string `json:"dir"`
	Lang    string `json:"lang"`
	Version string `json:"version"`
	Pinned  string `json:"pinned"`
}

// RuntimesApplied says which versions were installed now and which were
// there already, as lang@version, and which Python and R versions have a
// Jupyter kernel and which could not get one.
type RuntimesApplied struct {
	Installed []string `json:"installed"`
	Present   []string `json:"present"`
	Kernels   []string `json:"kernels"`
	NoKernel  []string `json:"no_kernel"`
	// Overridden are the overrides written, as dir/lang.
	Overridden []string `json:"overridden"`
	// Removed are the versions taken out, as lang@version.
	Removed []string `json:"removed"`
}

// ApplyRuntimes implements POST /runtimes/apply. It may take up to
// RuntimesTimeout.
func (c *Client) ApplyRuntimes(ctx context.Context, req RuntimesRequest) (RuntimesApplied, error) {
	var out RuntimesApplied
	long := *c.hc
	long.Timeout = RuntimesTimeout
	return out, c.call(ctx, &long, http.MethodPost, "/runtimes/apply", req, &out)
}

// RuntimesList is the index of an exported runtime folder, one "lang version
// sha256" line per artifact, each stored beside it under its SHA-256 (§12.7).
const RuntimesList = "runtimes.list"
