package hostapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/release"
)

// ReleaseHeader describes the program in the body of update, as base64 of
// release.File's JSON.
const ReleaseHeader = "X-Iglu-Release"

// UpdateTimeout is how long update may take, most of it to send the program.
const UpdateTimeout = 5 * time.Minute

// Running is the answer to version.
type Running struct {
	Version string `json:"version"`
}

// Version says which iglu-hostd runs on the node; "" for one from before it
// could update itself.
func (c *Client) Version(ctx context.Context) (string, error) {
	var out Running
	err := c.call(ctx, "version", struct{}{}, &out)
	var refused *Error
	if errors.As(err, &refused) && refused.Status == http.StatusNotFound {
		return "", nil
	}
	return out.Version, err
}

// Update sends the node the iglu-hostd that f describes (spec §15.4). It checks the
// signature and starts as that one.
func (c *Client) Update(ctx context.Context, f release.File, program io.Reader) error {
	about, err := json.Marshal(f)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/update", program)
	if err != nil {
		return err
	}
	req.Header.Set(ReleaseHeader, base64.StdEncoding.EncodeToString(about))
	req.Header.Set("Content-Type", "application/octet-stream")
	long := *c.http
	long.Timeout = UpdateTimeout
	return send(&long, req, mostAnswer, nil)
}
