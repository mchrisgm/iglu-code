package agentapi

import (
	"context"
	"net/http"
)

// GPU is GET /gpu (spec §12.17): how busy the igloo's graphics cards are,
// taken together, as nvidia-smi says inside it. A shared card counts what
// every igloo on it does.
type GPU struct {
	// Cards is how many cards or slices there are; 0 without a GPU.
	Cards int `json:"cards"`
	// Use is the share of the last moments a program ran on them, 0 to 1; nil
	// where the driver does not say, as for a slice that a program has open. An
	// empty slice has 0.
	Use *float64 `json:"use,omitempty"`
	// Memory and MemoryMax are bytes.
	Memory    uint64 `json:"memory"`
	MemoryMax uint64 `json:"memory_max"`
}

// GPU asks the agent for GET /gpu.
func (c *Client) GPU(ctx context.Context) (GPU, error) {
	var g GPU
	err := c.do(ctx, http.MethodGet, "/gpu", nil, &g)
	return g, err
}
