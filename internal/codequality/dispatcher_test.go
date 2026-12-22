package codequality

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The dispatcher with a stand-in pre-commit that fails on the firm's config
// whenever $FAIL is set, and records each config it was given.
func TestTheDispatcherWarnsOrEnforcesThenRunsTheRepositorysHooks(t *testing.T) {
	for _, tool := range []string{"git", "sh"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("needs " + tool)
		}
	}
	dispatcher, err := filepath.Abs("../../deploy/template/iglu-hooks")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	cfg, spool, bin, repo := filepath.Join(root, "cfg"), filepath.Join(root, "spool"), filepath.Join(root, "bin"), filepath.Join(root, "repo")
	for _, d := range []string{cfg, spool, bin, repo} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(root, "ran")
	write(filepath.Join(bin, "pre-commit"), "#!/bin/sh\necho \"$3\" >>"+log+"\ncase $3 in "+cfg+"/*) [ -z \"${FAIL:-}\" ] ;; *) exit 0 ;; esac\n", 0o755) //nolint:gosec // an executable stand-in
	write(filepath.Join(cfg, "pre-commit-config.yaml"), "repos: []\n", 0o600)
	write(filepath.Join(cfg, "fixes"), "ruff check: ruff check --fix .\n", 0o600)

	git := func(env []string, args ...string) (string, error) {
		cmd := exec.Command("git", args...) //nolint:gosec // fixed git commands in a test repository
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "IGLU_CODE_QUALITY="+cfg, "IGLU_HOOKS_SPOOL="+spool,
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		cmd.Env = append(cmd.Env, env...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@example.invalid"}, {"config", "user.name", "t"}, {"config", "core.hooksPath", dispatcher}} {
		if out, err := git(nil, args...); err != nil {
			t.Fatal(out)
		}
	}
	commit := func(mode string, fail bool) (string, error) {
		t.Helper()
		write(filepath.Join(cfg, "mode"), mode+"\n", 0o600)
		write(filepath.Join(repo, "a.txt"), mode+"\n", 0o600)
		if out, err := git(nil, "add", "a.txt"); err != nil {
			t.Fatal(out)
		}
		var env []string
		if fail {
			env = []string{"FAIL=1"}
		}
		return git(env, "commit", "-qm", mode)
	}

	out, err := commit("enforce", true)
	if err == nil || !strings.Contains(out, "stopped this commit") || !strings.Contains(out, "ruff check --fix .") {
		t.Errorf("enforce: %v %s", err, out)
	}
	if blocks, _ := os.ReadFile(filepath.Join(spool, "blocks")); strings.Count(string(blocks), "\n") != 1 { //nolint:gosec // a test folder
		t.Errorf("blocks counted: %q", blocks)
	}
	if out, err := commit("warn", true); err != nil || !strings.Contains(out, "The commit goes ahead") {
		t.Errorf("warn: %v %s", err, out)
	}
	if out, err := commit("enforce", false); err != nil {
		t.Errorf("enforce, clean: %v %s", err, out)
	}

	// The repository's own config runs after the firm's; off skips the firm's.
	write(filepath.Join(repo, ".pre-commit-config.yaml"), "repos: []\n", 0o600)
	if out, err := git(nil, "add", ".pre-commit-config.yaml"); err != nil {
		t.Fatal(out)
	}
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	if out, err := commit("off", true); err != nil {
		t.Errorf("off: %v %s", err, out)
	}
	ran, _ := os.ReadFile(log) //nolint:gosec // a test folder
	if strings.TrimSpace(string(ran)) != filepath.Join(repo, ".pre-commit-config.yaml") {
		t.Errorf("off ran %q", ran)
	}
}

// The secret scan, with a stand-in gitleaks that finds a secret whenever
// $LEAK is set and records its arguments.
func TestTheDispatcherScansCommitsAndPushesForSecrets(t *testing.T) {
	for _, tool := range []string{"git", "sh", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("needs " + tool)
		}
	}
	dispatcher, err := filepath.Abs("../../deploy/template/iglu-hooks")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	cfg, spool, bin, repo, remote := filepath.Join(root, "cfg"), filepath.Join(root, "spool"), filepath.Join(root, "bin"), filepath.Join(root, "repo"), filepath.Join(root, "remote.git")
	for _, d := range []string{cfg, spool, bin, repo} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(root, "gitleaks-args")
	write(filepath.Join(bin, "gitleaks"), `#!/bin/sh
echo "$*" >>`+log+`
while [ $# -gt 0 ]; do [ "$1" = --report-path ] && report=$2; shift; done
if [ -n "${LEAK:-}" ]; then
	echo '[{"RuleID":"firm-token","File":"a.txt","StartLine":1,"Secret":"REDACTED","Match":"REDACTED","Commit":"abc"}]' >"$report"
	exit 3
fi
echo '[]' >"$report"
`, 0o755) //nolint:gosec // an executable stand-in
	git := func(dir string, env []string, args ...string) (string, error) {
		cmd := exec.Command("git", args...) //nolint:gosec // fixed git commands in a test repository
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "IGLU_CODE_QUALITY="+cfg, "IGLU_HOOKS_SPOOL="+spool,
			"IGLU_SCAN="+filepath.Join(root, "scan"), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		cmd.Env = append(cmd.Env, env...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := git(root, nil, "init", "-q", "--bare", remote); err != nil {
		t.Fatal(out)
	}
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@example.invalid"}, {"config", "user.name", "t"},
		{"config", "core.hooksPath", dispatcher}, {"remote", "add", "origin", remote}} {
		if out, err := git(repo, nil, args...); err != nil {
			t.Fatal(out)
		}
	}
	commit := func(mode string, leak bool) (string, error) {
		t.Helper()
		write(filepath.Join(cfg, "secret-mode"), mode+"\n", 0o600)
		write(filepath.Join(repo, "a.txt"), mode+"\n", 0o600)
		if out, err := git(repo, nil, "add", "a.txt"); err != nil {
			t.Fatal(out)
		}
		var env []string
		if leak {
			env = []string{"LEAK=1"}
		}
		return git(repo, env, "commit", "-qm", mode)
	}

	if out, err := commit("block", true); err == nil || !strings.Contains(out, "the secret scan stopped this pre-commit") {
		t.Errorf("block: %v %s", err, out)
	}
	if out, err := commit("warn", true); err != nil || !strings.Contains(out, "The pre-commit goes ahead") {
		t.Errorf("warn: %v %s", err, out)
	}
	events, _ := os.ReadFile(filepath.Join(spool, "secrets")) //nolint:gosec // a test folder
	lines := strings.Split(strings.TrimSpace(string(events)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"outcome":"blocked"`) || !strings.Contains(lines[1], `"outcome":"warned"`) ||
		!strings.Contains(lines[0], `"rule":"firm-token","file":"a.txt","line":1`) || !strings.Contains(lines[0], `"repo":"`+remote+`"`) ||
		strings.Contains(string(events), "REDACTED") {
		t.Errorf("events noted: %s", events)
	}

	// A push of a new branch scans what no remote has yet; block stops it.
	write(filepath.Join(cfg, "secret-mode"), "block\n", 0o600)
	if out, err := git(repo, []string{"LEAK=1"}, "push", "-q", "origin", "HEAD:main"); err == nil || !strings.Contains(out, "the secret scan stopped this pre-push") {
		t.Errorf("push, block: %v %s", err, out)
	}
	head, _ := git(repo, nil, "rev-parse", "HEAD")
	args, _ := os.ReadFile(log) //nolint:gosec // a test folder
	if !strings.Contains(string(args), "--log-opts="+strings.TrimSpace(head)+" --not --remotes") {
		t.Errorf("gitleaks was given %s", args)
	}
	if out, err := git(repo, nil, "push", "-q", "origin", "HEAD:main"); err != nil {
		t.Errorf("push, clean: %v %s", err, out)
	}
	if !strings.Contains(string(args), "--config "+filepath.Join(cfg, "gitleaks.toml")) {
		t.Errorf("without personal secrets, not the firm's config: %s", args)
	}
	// With personal secrets the agent's per-user config is used instead.
	if err := os.MkdirAll(filepath.Join(root, "scan"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(root, "scan", "gitleaks.toml"), "[extend]\n", 0o600)
	if out, err := git(repo, nil, "commit", "-q", "--allow-empty", "-m", "personal"); err != nil {
		t.Errorf("personal: %v %s", err, out)
	}
	if args, _ := os.ReadFile(log); !strings.Contains(string(args), "--config "+filepath.Join(root, "scan", "gitleaks.toml")) { //nolint:gosec // a test folder
		t.Errorf("with personal secrets, gitleaks was given %s", args)
	}
	// Off: gitleaks is not run at all.
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	if out, err := commit("off", true); err != nil {
		t.Errorf("off: %v %s", err, out)
	}
	if _, err := os.Stat(log); err == nil {
		t.Error("off still ran gitleaks")
	}
}

// The real pre-commit and nbstripout take a notebook's outputs out before
// they are committed (spec §12.12).
func TestNotebookOutputsAreTakenOutBeforeACommit(t *testing.T) {
	for _, tool := range []string{"git", "sh", "pre-commit", "nbstripout"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("needs " + tool) // CI installs both at the template's versions
		}
	}
	dispatcher, err := filepath.Abs("../../deploy/template/iglu-hooks")
	if err != nil {
		t.Fatal(err)
	}
	cfg, repo := t.TempDir(), t.TempDir()
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	profile := Profile{Hooks: []string{"nbstripout"}}
	write(filepath.Join(cfg, "pre-commit-config.yaml"), PreCommitConfig(profile))
	write(filepath.Join(cfg, "fixes"), Fixes(profile))
	write(filepath.Join(cfg, "mode"), "enforce\n")
	write(filepath.Join(repo, "pnl.ipynb"), `{"cells": [{"cell_type": "code", "execution_count": 3, "id": "a1", "metadata": {}, "source": ["print(pnl)"],
		"outputs": [{"name": "stdout", "output_type": "stream", "text": ["desk 7 lost 41 million\n"]}]}],
		"metadata": {}, "nbformat": 4, "nbformat_minor": 5}`)
	git := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...) //nolint:gosec // fixed git commands in a test repository
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "IGLU_CODE_QUALITY="+cfg, "IGLU_HOOKS_SPOOL="+t.TempDir(), "PRE_COMMIT_HOME="+t.TempDir(),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@example.invalid"}, {"config", "user.name", "t"},
		{"config", "core.hooksPath", dispatcher}, {"add", "pnl.ipynb"}} {
		if out, err := git(args...); err != nil {
			t.Fatal(out)
		}
	}
	if out, err := git("commit", "-qm", "with outputs"); err == nil || !strings.Contains(out, "nbstripout removed their outputs") {
		t.Fatalf("a notebook with outputs was committed: %v %s", err, out)
	}
	if out, err := git("add", "pnl.ipynb"); err != nil {
		t.Fatal(out)
	}
	if out, err := git("commit", "-qm", "without"); err != nil {
		t.Fatalf("the cleaned notebook: %v %s", err, out)
	}
	if out, err := git("show", "HEAD:pnl.ipynb"); err != nil || strings.Contains(out, "41 million") || !strings.Contains(out, "print(pnl)") {
		t.Errorf("committed %s, %v", out, err)
	}
}
