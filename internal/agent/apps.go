package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Apps runs the igloo's workspace apps as systemd units (spec §12.15).
type Apps struct {
	// Root prefixes every path; "/" in an igloo, a scratch folder in tests.
	Root string
	// Systemctl runs systemctl with args: daemon-reload, enable, disable,
	// restart and is-active, on the units below only.
	Systemctl func(ctx context.Context, args ...string) ([]byte, error)
}

// DefaultApps runs the real systemctl.
func DefaultApps() Apps {
	return Apps{Root: "/", Systemctl: func(ctx context.Context, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, "systemctl", args...).CombinedOutput() //nolint:gosec // fixed verbs and unit names
	}}
}

// appUnits are each app's unit. code-server's comes with the template; the
// agent writes the others, all running as dev.
var appUnits = map[string]string{
	"vscode": "code-server.service", "jupyterlab": "iglu-jupyterlab.service",
	"rstudio": "iglu-rstudio.service", "terminal": "iglu-terminal.service",
}

// appsState is where the last request is kept, so /status can report on it.
const appsState = "etc/iglu/apps.json"

// appFile is one file an app needs, rewritten when its content changes.
type appFile struct {
	app, path string
	content   []byte
	mode      os.FileMode // 0 is 0644
}

// appFiles are the files the request calls for. JupyterLab listens on all
// addresses without a token behind Iglu's sign-in (only Iglu's host can reach
// 8082); RStudio runs in single-user mode as dev, the user auth-none signs
// people in as; ttyd writes to a login shell on eth0.
func appFiles(req agentapi.AppsRequest) []appFile {
	onOff := map[bool]string{true: "1", false: "0"}
	// Downloads off: no /files/ handler (Iglu's proxy also refuses it and
	// /nbconvert/) and no Download menu items. Uploads off: the pre-save hook
	// refuses what JupyterLab's uploader sends (spec §12.15, D-435).
	server := map[string]any{
		"ip": "0.0.0.0", "port": agentapi.AppPorts["jupyterlab"], "base_url": "/", "allow_remote_access": true,
		"open_browser": false, "root_dir": "/home/dev",
		// Iglu's proxy keeps every cookie from the apps, and Jupyter's own check
		// compares one with a header. The proxy asks for the page's origin instead.
		"disable_check_xsrf":      true,
		"identity_provider_class": "iglu_jupyter.Identity",
	}
	// The file browser opens in work; ~/tutorials sits beside it (spec §29.3).
	contents := map[string]any{"preferred_dir": "work"}
	if !req.FileDownloads {
		contents["files_handler_class"] = nil
	}
	if !req.FileUploads {
		contents["pre_save_hook"] = "iglu_jupyter.refuse_uploads"
		// The default large-file manager runs the hook on a chunked upload's
		// first chunk only, so later chunks could slip past it.
		server["contents_manager_class"] = "jupyter_server.services.contents.filemanager.AsyncFileContentsManager"
	}
	jupyter, _ := json.MarshalIndent(map[string]any{
		"ServerApp":        server,
		"IdentityProvider": map[string]any{"token": ""},
		"ContentsManager":  contents,
	}, "", "  ")
	pageConfig, _ := json.MarshalIndent(map[string]any{"disabledExtensions": map[string]bool{
		"@jupyterlab/docmanager-extension:download": !req.FileDownloads, "@jupyterlab/filebrowser-extension:download": !req.FileDownloads,
	}}, "", "  ")
	unit := func(desc, exec string, extra ...string) []byte {
		var b strings.Builder
		fmt.Fprintf(&b, "# Written by iglu-agent (spec §12.15); changes here are replaced.\n[Unit]\nDescription=%s\nAfter=network-online.target\n\n[Service]\n", desc)
		b.WriteString("User=dev\nGroup=dev\nWorkingDirectory=/home/dev/work\nEnvironmentFile=-/etc/iglu/proxy.env\nEnvironmentFile=-/etc/iglu/packages.env\nEnvironment=HOME=/home/dev USER=dev\n")
		for _, e := range extra {
			b.WriteString(e + "\n")
		}
		fmt.Fprintf(&b, "ExecStart=%s\nRestart=on-failure\nRestartSec=5\n\n[Install]\nWantedBy=multi-user.target\n", exec)
		return []byte(b.String())
	}
	return []appFile{
		{app: "jupyterlab", path: "etc/iglu/jupyter/jupyter_server_config.json", content: append(jupyter, '\n')},
		{app: "jupyterlab", path: "etc/iglu/jupyter/iglu_jupyter.py", content: []byte(jupyterHook)},
		{app: "jupyterlab", path: "etc/jupyter/labconfig/page_config.json", content: append(pageConfig, '\n')},
		{app: "jupyterlab", path: "etc/systemd/system/iglu-jupyterlab.service", content: unit("JupyterLab for the dev user",
			"/usr/local/bin/jupyter lab --config=/etc/iglu/jupyter/jupyter_server_config.json", "Environment=PYTHONPATH=/etc/iglu/jupyter")},
		{app: "rstudio", path: "etc/rstudio/rserver.conf", content: []byte(fmt.Sprintf("# Written by iglu-agent (spec §12.15).\nwww-port=%d\nwww-address=0.0.0.0\nauth-none=1\nserver-user=dev\n"+
			// shortcut: R through the runtime wrapper (D-430) is untested with rsession; check it on the first real data-plus build.
			"rsession-which-r=/opt/iglu/runtimes/.wrappers/R\nrsession-path=/etc/rstudio/iglu-rsession.sh\n", agentapi.AppPorts["rstudio"]))},
		{app: "rstudio", path: "etc/rstudio/iglu-rsession.sh", content: []byte(rsessionScript), mode: 0o755},
		{app: "rstudio", path: "etc/rstudio/rsession.conf", content: []byte("# Written by iglu-agent (spec §12.15).\nallow-file-downloads=" + onOff[req.FileDownloads] +
			"\nallow-file-uploads=" + onOff[req.FileUploads] + "\n")},
		{app: "rstudio", path: "etc/systemd/system/iglu-rstudio.service", content: unit("RStudio Server for the dev user (single-user mode)",
			// shortcut: single-user mode is untested in an igloo (D-433); check rserver's pid and data folders on the first real build.
			"/usr/lib/rstudio-server/bin/rserver")},
		{app: "terminal", path: "etc/systemd/system/iglu-terminal.service", content: unit("A browser terminal for the dev user",
			fmt.Sprintf("/usr/local/bin/ttyd --port %d --interface eth0 --writable bash -l", agentapi.AppPorts["terminal"]))},
	}
}

// rsessionScript starts each RStudio session with the variables shells get:
// rserver does not hand its own on, and the runtime store's R reads the
// firm's CRAN mirror only through R_PROFILE (spec §9, §12.15).
const rsessionScript = `#!/bin/sh
# Written by iglu-agent (spec §12.15); changes here are replaced.
set -a
for f in /etc/iglu/proxy.env /etc/iglu/packages.env; do [ -r "$f" ] && . "$f"; done
set +a
export R_PROFILE=` + rProfile + `
exec /usr/lib/rstudio-server/bin/rsession "$@"
`

// jupyterHook names whoever Iglu's proxy says is there, so that people who
// share a notebook see each other by name (spec §12.19), and refuses uploads.
// jupyter_server lets a pre-save hook's tornado HTTPError reject the save;
// JupyterLab's uploader sends every file, notebooks too, as type "file" in
// base64, which editors never save as.
// shortcut: a client calling the contents API itself can still send text, which pasting allows anyway.
const jupyterHook = `"""Written by iglu-agent (spec §12.15); changes here are replaced."""
from urllib.parse import unquote

from jupyter_server.auth.identity import IdentityProvider, User
from tornado.web import HTTPError


class Identity(IdentityProvider):
    def get_user(self, handler):
        username, _, name = handler.request.headers.get("` + agentapi.JupyterUser + `", "").partition(" ")
        if not name:
            return super().get_user(handler)
        name = unquote(name)
        words = name.split()
        initials = (words[0][0] + words[-1][0] if len(words) > 1 else name[:1]).upper()
        return User(username=username, name=name, display_name=name, initials=initials)


def refuse_uploads(model, path, contents_manager, **kwargs):
    if model.get("type") == "file" and model.get("format") == "base64":
        raise HTTPError(403, "Uploading files is not part of your access.")
`

func (s *Server) applyApps(w http.ResponseWriter, r *http.Request) {
	var req agentapi.AppsRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	got, err := s.Apps.apply(r.Context(), req)
	if err != nil {
		slog.Error("the workspace apps were not applied", "error", err.Error())
		http.Error(w, "the workspace apps were not applied", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(got)
}

// apply writes the apps' files, starts and enables the apps asked for,
// restarting those whose files changed, and stops and disables the rest.
func (a Apps) apply(ctx context.Context, req agentapi.AppsRequest) (agentapi.AppsApplied, error) {
	for i, app := range req.Apps {
		if appUnits[app] == "" || slices.Contains(req.Apps[:i], app) {
			return agentapi.AppsApplied{}, fmt.Errorf("%q is not a Linux workspace app, or is named twice", app)
		}
	}
	changed, units := map[string]bool{}, false
	for _, f := range appFiles(req) {
		did, err := replace(filepath.Join(a.Root, f.path), f.content, cmp.Or(f.mode, 0o644))
		if err != nil {
			return agentapi.AppsApplied{}, err
		}
		changed[f.app] = changed[f.app] || did
		units = units || did && strings.HasSuffix(f.path, ".service")
	}
	// Written afresh on every start, which always pushes the apps.
	if err := writeTutorials(a.Root, req.Apps, time.Now()); err != nil {
		slog.Warn("the tutorials in ~/tutorials were not written", "event", "agent.tutorials_failed", "error", err.Error())
	}
	if units {
		if out, err := a.Systemctl(ctx, "daemon-reload"); err != nil {
			return agentapi.AppsApplied{}, fmt.Errorf("systemctl daemon-reload: %w: %s", err, out)
		}
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return agentapi.AppsApplied{}, err
	}
	if _, err := replace(filepath.Join(a.Root, appsState), raw, 0o600); err != nil {
		return agentapi.AppsApplied{}, err
	}
	var errs []error
	for _, app := range slices.Sorted(maps.Keys(appUnits)) {
		unit := appUnits[app]
		var steps [][]string
		switch {
		case !slices.Contains(req.Apps, app):
			steps = [][]string{{"disable", "--now", unit}}
		case changed[app]:
			steps = [][]string{{"enable", unit}, {"restart", unit}}
		default:
			steps = [][]string{{"enable", "--now", unit}}
		}
		for _, args := range steps {
			if out, err := a.Systemctl(ctx, args...); err != nil && args[0] != "disable" { // an app the template lacks has no unit to disable
				errs = append(errs, fmt.Errorf("systemctl %s: %w: %s", strings.Join(args, " "), err, out))
			}
		}
	}
	if len(errs) > 0 {
		slog.Warn("some workspace apps did not start", "error", errors.Join(errs...).Error())
	}
	return agentapi.AppsApplied{Apps: a.states(ctx, req.Apps)}, nil
}

// states asks systemd whether each app is running.
func (a Apps) states(ctx context.Context, apps []string) []agentapi.AppState {
	out := []agentapi.AppState{}
	for _, app := range apps {
		state, _ := a.Systemctl(ctx, "is-active", appUnits[app]) // non-zero exit when not active
		st := agentapi.AppState{App: app, Active: strings.TrimSpace(string(state)) == "active"}
		if !st.Active {
			st.Error = "systemd reports it " + strings.TrimSpace(string(state))
		}
		out = append(out, st)
	}
	return out
}

// lastStates are the states of the apps last asked for, for /status.
func (a Apps) lastStates(ctx context.Context) []agentapi.AppState {
	raw, err := os.ReadFile(filepath.Join(a.Root, appsState)) //nolint:gosec // the agent's own file
	var req agentapi.AppsRequest
	if a.Systemctl == nil || err != nil || json.Unmarshal(raw, &req) != nil {
		return nil
	}
	return a.states(ctx, req.Apps)
}
