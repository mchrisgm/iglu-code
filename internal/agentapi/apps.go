package agentapi

import (
	"context"
	"net/http"
	"net/url"
)

// AppPorts are the ports the Linux workspace apps listen on in an igloo
// (spec §12.15); 8081 is the agent's own. The desktop app is Windows-only.
var AppPorts = map[string]int{"vscode": 8080, "jupyterlab": 8082, "rstudio": 8083, "terminal": 8084}

// JupyterUser is the header in which Iglu's workspace proxy tells JupyterLab
// who asks. Only Iglu reaches JupyterLab from outside the igloo.
const JupyterUser = "X-Iglu-User"

// JupyterGuard is the header with which the proxy asks JupyterLab to keep a
// guest who may not run code from changing results. It is in the answer of one
// that does (internal/agent/jupyter/iglu_jupyter.py).
const JupyterGuard = "X-Iglu-Guard"

// JupyterUserOf is JupyterUser's value for a person.
func JupyterUserOf(id, name string) string { return id + " " + url.PathEscape(name) }

// AppsRequest is POST /apps/apply: the apps the igloo runs, and the
// download and upload controls each applies in its own way (spec §12.15).
// An app not named is stopped and not started at boot.
type AppsRequest struct {
	Apps          []string `json:"apps"`
	FileDownloads bool     `json:"file_downloads"`
	FileUploads   bool     `json:"file_uploads"`
}

// AppState is one app's health as systemd sees it.
type AppState struct {
	App    string `json:"app"`
	Active bool   `json:"active"`
	// Error is why it is not running, in the agent's words; empty if it is.
	Error string `json:"error,omitempty"`
}

// AppsApplied answers POST /apps/apply with each requested app's state.
type AppsApplied struct {
	Apps []AppState `json:"apps"`
}

// ApplyApps implements POST /apps/apply.
func (c *Client) ApplyApps(ctx context.Context, req AppsRequest) (AppsApplied, error) {
	var out AppsApplied
	return out, c.do(ctx, http.MethodPost, "/apps/apply", req, &out)
}
