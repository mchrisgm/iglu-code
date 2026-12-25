package windowstest

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/codequality"
)

// checks tries the firm's checks of commits and pushes (spec §12.12, §12.21), with every
// check that a profile may have.
func checks(t *testing.T, i *iglu, c *agentapi.Client) {
	t.Helper()
	profile := codequality.Profile{Hooks: codequality.HookIDs(), MaxFileKB: 5000, RuffTOML: "line-length = 100\n\n[lint]\nselect = [\"E\", \"F\", \"I\", \"B\"]\n", Prettierrc: "{\n  \"printWidth\": 100\n}\n"}
	apply := func(t *testing.T, mode, secrets string) {
		t.Helper()
		must(t, c.ApplyHooks(t.Context(), agentapi.HooksRequest{Mode: mode, PreCommitConfig: codequality.PreCommitConfig(profile), RuffTOML: profile.RuffTOML, Prettierrc: profile.Prettierrc, Fixes: codequality.Fixes(profile),
			SecretMode: secrets, SecretRules: codequality.SecretRulesTOML([]codequality.SecretRule{{ID: "firm-token", Description: "The firm's token", Regex: "FIRM-[0-9]{6}"}})}))
	}
	want := func(t *testing.T, says string, all ...string) {
		t.Helper()
		for _, w := range all {
			if !strings.Contains(says, w) {
				t.Errorf("no %q", w)
			}
		}
	}
	const stopped, wentOn = "Iglu: the firm's code-quality checks stopped this commit.", "The commit goes ahead"
	file := func(name, content string) string {
		return `[IO.File]::WriteAllText("$PWD\` + name + `", "` + content + "\")"
	}

	t.Run("commits are checked", func(t *testing.T) {
		apply(t, "enforce", "block")
		says := i.answers(t, c, 'c', "git init -q checks; cd checks; git config user.name A; git config user.email a@firm.example; git commit -q --allow-empty -m first",
			file("a.env", "token = FIRM-123456`n")+"; git add a.env; git commit -q -m firm",
			file("a.env", "mine = s3cret in a file`n")+"; git add a.env; git commit -q -m personal",
			"git rm -q --cached a.env; Remove-Item a.env",
			file("bad.py", "import os`n")+"; "+file("a&md x&.js", "let  a=1`n")+"; "+file("n.ipynb", strings.ReplaceAll(strings.Replace(notebook("1"), `"outputs":[]`, `"outputs":[{"name":"stdout","output_type":"stream","text":["1"]}]`, 1), `"`, "`\""))+"; "+file("b.txt", "x  `n")+"; git add .; git commit -q -m bad",
			"Test-Path x", "git log --oneline | Measure-Object | ForEach-Object Count",
			"git rm -q -r -f --cached .; Remove-Item *.py, *.js, *.ipynb, *.txt; "+file("good.py", "print(1)`n")+"; "+file("a&b.js", "let a = 1;`n")+"; git add .; git commit -m good",
			"New-Item C:\\ProgramData\\Iglu\\public\\code-quality\\x -ErrorAction Stop")
		want(t, says, "Iglu: the secret scan stopped this pre-commit", "personal-secret-key-file", "ruff check", "F401", "] a&md x&.js", "nbstripout", stopped, "ruff check --fix .", "[Test-Path x] False", "Count] 1 ", "2 files changed", "denied")
		if n := strings.Count(says, "Iglu: the secret scan stopped this pre-commit"); n != 2 || strings.Contains(says, "could not run") || strings.Contains(says, "No parser") {
			t.Errorf("%d commits were stopped for a secret", n)
		}
	})

	t.Run("a repository on another drive", func(t *testing.T) {
		says := i.answers(t, c, 'd', `subst X: "$PWD"; cd X:\checks`, file("bad.py", "import os`n")+"; git add .; git commit -q -m bad", "git rm -q -f --cached bad.py; Remove-Item bad.py; "+file("more.py", "print(2)`n")+"; git add .; git commit -m more", "git status --short", "C:; subst X: /d")
		want(t, says, "F401", stopped, "1 file changed", "[git status --short]  (0)")
	})

	t.Run("pushes are checked, and warnings stop nothing", func(t *testing.T) {
		says := i.answers(t, c, 'e', "git init -q --bare remote.git; cd checks; git remote add origin ../remote.git; git push -q origin HEAD:main",
			file("a.env", "token = FIRM-123456`n")+"; git add a.env; git commit -q --no-verify -m skipped; git push -q origin HEAD:main")
		want(t, says, "origin HEAD:main]  (0)", "Iglu: the secret scan stopped this pre-push")
		apply(t, "warn", "warn")
		says = i.answers(t, c, 'f', "cd checks", file("a.env", "token = FIRM-654321`n")+"; "+file("bad.py", "import os`n")+"; git add .; git commit -m warned; git push origin HEAD:main")
		want(t, says, "The pre-commit goes ahead", "The pre-push goes ahead", wentOn, "2 files changed", "HEAD -> main")
	})

	st, err := c.Status(t.Context())
	must(t, err)
	blocks, found := 0, []string{}
	for _, n := range st.HookBlocks {
		blocks += n
	}
	for _, e := range st.SecretEvents {
		found = append(found, e.Hook+" "+e.Outcome+" "+e.Rule+" "+e.File)
	}
	slices.Sort(found)
	if want := []string{"pre-commit blocked firm-token a.env", "pre-commit blocked personal-secret-key-file a.env", "pre-commit warned firm-token a.env", "pre-push blocked firm-token a.env", "pre-push warned firm-token a.env"}; blocks != 2 || !slices.Equal(slices.Compact(found), want) || !strings.HasSuffix(st.SecretEvents[0].Repo, "/work/checks") {
		t.Errorf("the agent reports %d stopped commits, %q in %+v", blocks, found, st.SecretEvents)
	}
	if out, err := exec.CommandContext(t.Context(), "git", "config", "--system", "core.autocrlf").Output(); err != nil || strings.TrimSpace(string(out)) != "input" {
		t.Errorf("core.autocrlf is %s, %v", out, err)
	}
	must(t, errors.Join(os.RemoveAll(filepath.Join(work, "checks")), os.RemoveAll(filepath.Join(work, "remote.git"))))
}
