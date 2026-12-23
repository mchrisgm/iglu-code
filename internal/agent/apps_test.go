package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// systemd stands in for systemctl: it records each call and keeps which
// units run.
type systemd struct {
	calls   []string
	running map[string]bool
	broken  string // a unit that fails to start
}

func (s *systemd) run(_ context.Context, args ...string) ([]byte, error) {
	s.calls = append(s.calls, strings.Join(args, " "))
	unit := args[len(args)-1]
	switch args[0] {
	case "is-active":
		if s.running[unit] {
			return []byte("active\n"), nil
		}
		return []byte("failed\n"), errors.New("exit status 3")
	case "disable":
		delete(s.running, unit)
	case "restart":
		s.running[unit] = unit != s.broken
	case "enable":
		if slices.Contains(args, "--now") {
			s.running[unit] = unit != s.broken
		}
	}
	return nil, nil
}

func TestAppsRunAsUnitsAndChangeLive(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	sd := &systemd{running: map[string]bool{"code-server.service": true}}
	a := Apps{Root: root, Systemctl: sd.run}
	read := func(p string) string {
		b, err := os.ReadFile(filepath.Join(root, p)) //nolint:gosec // a file under the test's own temp folder
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	got, err := a.apply(ctx, agentapi.AppsRequest{Apps: []string{"jupyterlab", "rstudio", "terminal"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Apps) != 3 || !got.Apps[0].Active || !got.Apps[1].Active || !got.Apps[2].Active {
		t.Fatalf("states %+v", got.Apps)
	}
	if sd.running["code-server.service"] || !slices.Contains(sd.calls, "daemon-reload") {
		t.Errorf("code-server left running or units not reloaded: %v", sd.calls)
	}
	for file, want := range map[string]string{
		"etc/iglu/jupyter/jupyter_server_config.json": `"token": ""`,
		"etc/systemd/system/iglu-jupyterlab.service":  "User=dev",
		"etc/rstudio/rserver.conf":                    "www-port=8083\nwww-address=0.0.0.0\nauth-none=1\nserver-user=dev\nrsession-which-r=/opt/iglu/runtimes/.wrappers/R\n",
		"etc/rstudio/rsession.conf":                   "allow-file-downloads=0\nallow-file-uploads=0\n",
		"etc/systemd/system/iglu-terminal.service":    "ttyd --port 8084 --interface eth0 --writable bash -l",
	} {
		if !strings.Contains(read(file), want) {
			t.Errorf("%s lacks %q:\n%s", file, want, read(file))
		}
	}
	// The firm's package registries reach the apps, and R in RStudio (§9, §12.15).
	for _, unit := range []string{"iglu-jupyterlab", "iglu-rstudio", "iglu-terminal"} {
		if !strings.Contains(read("etc/systemd/system/"+unit+".service"), "EnvironmentFile=-/etc/iglu/packages.env\n") {
			t.Errorf("%s does not load packages.env", unit)
		}
	}
	if !strings.Contains(read("etc/rstudio/rserver.conf"), "rsession-path=/etc/rstudio/iglu-rsession.sh\n") {
		t.Error("rserver does not start sessions through Iglu's script")
	}
	if st, err := os.Stat(filepath.Join(root, "etc/rstudio/iglu-rsession.sh")); err != nil || st.Mode().Perm() != 0o755 ||
		!strings.Contains(read("etc/rstudio/iglu-rsession.sh"), "export R_PROFILE=/usr/lib/R/etc/Rprofile.site\n") {
		t.Errorf("the session script %v %v", st, err)
	}
	if !strings.Contains(read("etc/iglu/jupyter/jupyter_server_config.json"), `"port": 8082`) {
		t.Error("JupyterLab is not on 8082")
	}
	// Downloads and uploads off: no /files/ handler, the upload hook, and the
	// download menu items disabled.
	for file, want := range map[string]string{
		"etc/iglu/jupyter/jupyter_server_config.json": `"files_handler_class": null`,
		"etc/jupyter/labconfig/page_config.json":      `"@jupyterlab/filebrowser-extension:download": true`,
		"etc/iglu/jupyter/iglu_jupyter.py":            `raise HTTPError(403`,
		"etc/systemd/system/iglu-jupyterlab.service":  "PYTHONPATH=/etc/iglu/jupyter\nTimeoutStopSec=15\n",
	} {
		if !strings.Contains(read(file), want) {
			t.Errorf("%s lacks %q:\n%s", file, want, read(file))
		}
	}
	for _, header := range []string{agentapi.JupyterUser, agentapi.JupyterGuard} {
		if !strings.Contains(read("etc/iglu/jupyter/iglu_jupyter.py"), `"`+header+`"`) {
			t.Errorf("JupyterLab doesn't know the header %s of Iglu's proxy", header)
		}
	}
	if c := read("etc/iglu/jupyter/jupyter_server_config.json"); !strings.Contains(c, `"pre_save_hook": "iglu_jupyter.refuse_uploads"`) ||
		!strings.Contains(c, `"identity_provider_class": "iglu_jupyter.Identity"`) || !strings.Contains(c, `"disable_check_xsrf": true`) ||
		!strings.Contains(c, `"contents_manager_class": "jupyter_server.services.contents.filemanager.AsyncFileContentsManager"`) {
		t.Error("JupyterLab uploads are not refused")
	}

	// Downloads on: RStudio and JupyterLab restart, the terminal does not.
	sd.calls = nil
	if _, err := a.apply(ctx, agentapi.AppsRequest{Apps: []string{"jupyterlab", "rstudio", "terminal"}, FileDownloads: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(sd.calls, "restart iglu-rstudio.service") || !slices.Contains(sd.calls, "restart iglu-jupyterlab.service") ||
		slices.Contains(sd.calls, "restart iglu-terminal.service") || slices.Contains(sd.calls, "daemon-reload") {
		t.Errorf("calls %v", sd.calls)
	}
	if !strings.Contains(read("etc/rstudio/rsession.conf"), "allow-file-downloads=1\n") {
		t.Error("downloads stayed off in RStudio")
	}
	if c := read("etc/iglu/jupyter/jupyter_server_config.json"); strings.Contains(c, "files_handler_class") || !strings.Contains(c, "pre_save_hook") {
		t.Errorf("JupyterLab with downloads on, uploads off:\n%s", c)
	}
	if !strings.Contains(read("etc/jupyter/labconfig/page_config.json"), `"@jupyterlab/filebrowser-extension:download": false`) {
		t.Error("the download menu stayed off")
	}

	// A broken app is reported, and /status reports the last request's apps.
	sd.broken = "code-server.service"
	got, err = a.apply(ctx, agentapi.AppsRequest{Apps: []string{"vscode"}})
	if err != nil || len(got.Apps) != 1 || got.Apps[0].Active || got.Apps[0].Error != "systemd reports it failed" {
		t.Errorf("broken app %+v, %v", got, err)
	}
	if sd.running["iglu-jupyterlab.service"] || sd.running["iglu-terminal.service"] {
		t.Error("apps left out still run")
	}
	if st := a.lastStates(ctx); len(st) != 1 || st[0].App != "vscode" {
		t.Errorf("last states %+v", st)
	}

	for _, bad := range [][]string{{"desktop"}, {"vscode", "vscode"}, {"../x"}} {
		if _, err := a.apply(ctx, agentapi.AppsRequest{Apps: bad}); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
