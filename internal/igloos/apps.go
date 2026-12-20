package igloos

import (
	"encoding/json"
	"fmt"
	"slices"
)

// Apps are the workspace apps, in the order the spec lists them (§12.15).
var Apps = []string{"vscode", "jupyterlab", "rstudio", "terminal", "desktop"}

// checkApps refuses an app list that is empty, repeats an app or names one
// Iglu does not know.
func checkApps(apps []string) error {
	if len(apps) == 0 {
		return fmt.Errorf("igloos: a template ships at least one workspace app")
	}
	for i, a := range apps {
		if !slices.Contains(Apps, a) || slices.Contains(apps[:i], a) {
			return fmt.Errorf("igloos: %q is not a workspace app, or is listed twice", a)
		}
	}
	return nil
}

// AppsOf are the apps an igloo runs, the first being the one Open opens
// (spec §12.15): the igloo's workspace.apps setting, its workspace.default_app
// first, less what the template does not ship and, with features.terminal
// off, the terminal. An igloo whose setting names none gets code-server
// (D-432).
func AppsOf(settings []byte, shipped []string) []string {
	var s struct {
		Apps     []string `json:"workspace.apps"`
		Default  string   `json:"workspace.default_app"`
		Terminal *bool    `json:"features.terminal"`
	}
	_ = json.Unmarshal(settings, &s) // settings were checked when stored
	if len(s.Apps) == 0 {
		s.Apps = []string{"vscode"}
	}
	if i := slices.Index(s.Apps, s.Default); i > 0 {
		s.Apps = append([]string{s.Default}, slices.Delete(slices.Clone(s.Apps), i, i+1)...)
	}
	out := []string{}
	for _, a := range s.Apps {
		if !slices.Contains(shipped, a) || slices.Contains(out, a) || a == "terminal" && s.Terminal != nil && !*s.Terminal {
			continue
		}
		out = append(out, a)
	}
	return out
}
