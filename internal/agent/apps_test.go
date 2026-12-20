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
		b, err := os.ReadFile(filepath.Join(root, p))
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
		"etc/rstudio/rserver.conf":                    "www-port=8083\nwww-address=0.0.0.0\nauth-none=1\nserver-user=dev\n",
		"etc/rstudio/rsession.conf":                   "allow-file-downloads=0\nallow-file-uploads=0\n",
		"etc/systemd/system/iglu-terminal.service":    "ttyd --port 8084 --interface eth0 --writable bash -l",
	} {
		if !strings.Contains(read(file), want) {
			t.Errorf("%s lacks %q:\n%s", file, want, read(file))
		}
	}
	if !strings.Contains(read("etc/iglu/jupyter/jupyter_server_config.json"), `"port": 8082`) {
		t.Error("JupyterLab is not on 8082")
	}

	// Downloads on: only RStudio's file changes, so only it restarts.
	sd.calls = nil
	if _, err := a.apply(ctx, agentapi.AppsRequest{Apps: []string{"jupyterlab", "rstudio", "terminal"}, FileDownloads: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(sd.calls, "restart iglu-rstudio.service") || slices.Contains(sd.calls, "restart iglu-jupyterlab.service") || slices.Contains(sd.calls, "daemon-reload") {
		t.Errorf("calls %v", sd.calls)
	}
	if !strings.Contains(read("etc/rstudio/rsession.conf"), "allow-file-downloads=1\n") {
		t.Error("downloads stayed off in RStudio")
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
