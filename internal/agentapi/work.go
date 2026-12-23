package agentapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

// WorkBytesHeader carries, on GET /work-archive, how many bytes of file
// content the tar holds, so Iglu can refuse a folder over its cap before
// anything moves (spec §12.7 "Move to new template").
const WorkBytesHeader = "X-Iglu-Work-Bytes"

// Restored is the answer to POST /work-archive: what was unpacked.
type Restored struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// WorkArchive implements GET /work-archive: a tar of the dev user's work
// folder, and its size in file bytes. The caller closes the stream. Only ctx
// bounds it, since a large folder takes as long as it takes. Folders named in
// without are left out, wherever they are; an agent from before that sends them.
func (c *Client) WorkArchive(ctx context.Context, without ...string) (io.ReadCloser, int64, error) {
	long := *c.hc
	long.Timeout = 0
	resp, err := c.send(ctx, &long, http.MethodGet, "/work-archive?"+url.Values{"without": without}.Encode(), "", nil)
	if err != nil {
		return nil, 0, err
	}
	size, err := strconv.ParseInt(resp.Header.Get(WorkBytesHeader), 10, 64)
	if err != nil || size < 0 {
		_ = resp.Body.Close()
		return nil, 0, fmt.Errorf("the agent sent no valid %s", WorkBytesHeader)
	}
	return resp.Body, size, nil
}

// RestoreWork implements POST /work-archive: it unpacks a tar from
// WorkArchive into the work folder. Only ctx bounds it.
func (c *Client) RestoreWork(ctx context.Context, tar io.Reader) (Restored, error) {
	long := *c.hc
	long.Timeout = 0
	resp, err := c.send(ctx, &long, http.MethodPost, "/work-archive", "application/x-tar", tar)
	if err != nil {
		return Restored{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var out Restored
	return out, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
}
