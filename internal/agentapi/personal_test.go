package agentapi

import (
	"fmt"
	"strings"
	"testing"
)

func TestEditorSettingsCheck(t *testing.T) {
	many := map[string]string{}
	for i := range MaxSnippets + 1 {
		many[fmt.Sprintf("snippets/s%d.json", i)] = "{}"
	}
	for name, tc := range map[string]struct {
		s    EditorSettings
		want string // "" when it is fine
	}{
		"all kinds":     {EditorSettings{Files: map[string]string{"settings.json": "{}", "keybindings.json": "[]", "snippets/python.json": "{}", "snippets/été 1.code-snippets": "{}"}, Extensions: []string{"ms-python.python"}}, ""},
		"nothing":       {EditorSettings{}, ""},
		"another file":  {EditorSettings{Files: map[string]string{"globalStorage/state.vscdb": ""}}, "not an editor settings file"},
		"out of folder": {EditorSettings{Files: map[string]string{"snippets/../../../.bashrc.json": ""}}, "not an editor settings file"},
		"hidden":        {EditorSettings{Files: map[string]string{"snippets/.x.json": ""}}, "not an editor settings file"},
		"no name":       {EditorSettings{Files: map[string]string{"snippets/": ""}}, "not an editor settings file"},
		"not text":      {EditorSettings{Files: map[string]string{"settings.json": "a\x00b"}}, "not a text file"},
		"bad encoding":  {EditorSettings{Files: map[string]string{"settings.json": "\xff"}}, "not a text file"},
		"too big":       {EditorSettings{Files: map[string]string{"settings.json": strings.Repeat("a", MaxEditorSettings)}}, "larger than 1 MB"},
		"many snippets": {EditorSettings{Files: many}, "more than 50 snippet"},
		"an option":     {EditorSettings{Extensions: []string{"--uninstall-extension"}}, "not an extension's name"},
		"a local file":  {EditorSettings{Extensions: []string{"/tmp/a.vsix"}}, "not an extension's name"},
	} {
		err := tc.s.Check()
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

func TestDotfilesRequestCheck(t *testing.T) {
	for script, ok := range map[string]bool{
		"install.sh": true, "setup/linux.sh": true, "-x.sh": true,
		"": false, ".": false, "..": false, "../x.sh": false, "/etc/x.sh": false, "a/../b.sh": false, "a\nb": false,
	} {
		err := DotfilesRequest{URL: "https://github.com/a/dotfiles", Script: script}.Check()
		if ok != (err == nil) {
			t.Errorf("script %q: %v", script, err)
		}
	}
	if (DotfilesRequest{URL: "file:///etc", Script: "install.sh"}).Check() == nil {
		t.Error("a repository that is not https was accepted")
	}
}
