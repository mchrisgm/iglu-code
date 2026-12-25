package igloos

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestAnIgloosAppsAreItsChoiceThatTheTemplateShips(t *testing.T) {
	all := []string{"vscode", "jupyterlab", "rstudio", "terminal"}
	for settings, want := range map[string]string{
		`{}`: "vscode", // nothing chosen: code-server, as before apps were chosen
		`{"workspace.apps":["jupyterlab","vscode"]}`:                                  "jupyterlab vscode",
		`{"workspace.apps":["vscode","rstudio"],"workspace.default_app":"rstudio"}`:   "rstudio vscode",
		`{"workspace.apps":["vscode","terminal"],"features.terminal":false}`:          "vscode",
		`{"workspace.apps":["vscode","terminal","desktop"],"features.terminal":true}`: "vscode terminal",
		`{"workspace.apps":["vscode"],"workspace.default_app":"jupyterlab"}`:          "vscode",
	} {
		if got := strings.Join(AppsOf([]byte(settings), all), " "); got != want {
			t.Errorf("%s: %q, want %q", settings, got, want)
		}
	}
	if got := AppsOf([]byte(`{"workspace.apps":["jupyterlab"]}`), []string{"vscode"}); len(got) != 0 {
		t.Errorf("a template without JupyterLab gave %v", got)
	}
	for settings, want := range map[string]string{`{}`: "desktop", `{"workspace.apps":["vscode"],"workspace.default_app":"terminal","features.terminal":true}`: "desktop terminal"} {
		if got := strings.Join(AppsOf([]byte(settings), []string{"desktop", "terminal"}), " "); got != want {
			t.Errorf("in Windows, %s: %q, want %q", settings, got, want)
		}
	}
	for apps, ok := range map[string]bool{"vscode": true, "vscode jupyterlab": true, "": false, "vscode vscode": false, "emacs": false} {
		list := strings.Fields(apps)
		if err := checkApps(list); (err == nil) != ok {
			t.Errorf("%q: %v", apps, err)
		}
	}
}

func TestAppsChangeLiveAndEachAddOrRemoveIsAudited(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	e := ents{"workspace.apps": `["vscode","jupyterlab","terminal"]`, "features.terminal": "true"}
	maps.Copy(e, generous)
	id, d, r := f.running(t, e)
	if _, err := f.pool.Exec(ctx, `UPDATE templates SET apps = '{vscode,jupyterlab,terminal}'`); err != nil {
		t.Fatal(err)
	}
	// The build started code-server, as no app was chosen.
	if len(d.apps) != 1 || !slices.Equal(d.apps[0].Apps, []string{"vscode"}) {
		t.Fatalf("at the build %+v", d.apps)
	}
	set := func(settings string) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || $2::jsonb WHERE id = $1`, id, settings); err != nil {
			t.Fatal(err)
		}
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	set(`{"workspace.apps":["vscode","jupyterlab"],"workspace.default_app":"jupyterlab"}`)
	if last := d.apps[len(d.apps)-1]; len(d.apps) != 2 || !slices.Equal(last.Apps, []string{"jupyterlab", "vscode"}) || last.FileDownloads {
		t.Fatalf("after adding JupyterLab %+v", d.apps)
	}
	set(`{}`) // nothing changed: nothing pushed
	set(`{"workspace.apps":["jupyterlab","terminal"],"features.terminal":true}`)
	if len(d.apps) != 3 || !slices.Equal(d.apps[2].Apps, []string{"jupyterlab", "terminal"}) {
		t.Fatalf("after swapping code-server for the terminal %+v", d.apps)
	}
	if f.audits(t, "igloo.app.add", "success") != 2 || f.audits(t, "igloo.app.remove", "success") != 1 {
		t.Errorf("adds %d, removes %d", f.audits(t, "igloo.app.add", "success"), f.audits(t, "igloo.app.remove", "success"))
	}

	// Turning the terminal off in policy takes the app away at the next pass.
	e["features.terminal"] = "false"
	f.Entitlements = e
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if last := d.apps[len(d.apps)-1]; !slices.Equal(last.Apps, []string{"jupyterlab"}) {
		t.Errorf("with the terminal off %+v", last)
	}

	// An app that will not start is recorded with why.
	d.appsDown = "vscode"
	set(`{"workspace.apps":["jupyterlab","vscode"]}`)
	var rec appsRecord
	var raw []byte
	if err := f.pool.QueryRow(ctx, `SELECT apps_json FROM igloos WHERE id = $1`, id).Scan(&raw); err != nil || json.Unmarshal(raw, &rec) != nil {
		t.Fatal(err)
	}
	if len(rec.States) != 2 || rec.States[1].Active || rec.States[1].Error == "" {
		t.Errorf("states %+v", rec.States)
	}
}

// RStudio added in Edit settings brings R with it, or it could not start (§12.15).
func TestAddingRStudioInstallsRWhenTheIglooHasNone(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	e := ents{"workspace.apps": `["vscode","rstudio"]`, "runtimes.allowed": `{"r": ["4.*"]}`}
	maps.Copy(e, generous)
	id, d, r := f.running(t, e)
	sum := strings.Repeat("c", 64)
	f.exec(t, `UPDATE templates SET apps = '{vscode,rstudio}'`)
	f.exec(t, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, published_at) VALUES
		('r', '4.5.1', 'supported', '`+sum+`', '`+sum+`', now()), ('r', '4.6.2', 'current', '`+sum+`', '`+sum+`', now())`)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"workspace.apps":["vscode","rstudio"],"runtimes.allowed":{"r":["4.*"]}}' WHERE id = $1`, id)
	for range 2 { // installed once
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(d.runtimes) != 1 || d.runtimes[0].Defaults["r"] != "4.6.2" {
		t.Fatalf("the agent was asked %+v", d.runtimes)
	}
}
