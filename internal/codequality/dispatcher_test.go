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
