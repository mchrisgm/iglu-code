package igloos

import (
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
	for apps, ok := range map[string]bool{"vscode": true, "vscode jupyterlab": true, "": false, "vscode vscode": false, "emacs": false} {
		list := strings.Fields(apps)
		if err := checkApps(list); (err == nil) != ok {
			t.Errorf("%q: %v", apps, err)
		}
	}
}
