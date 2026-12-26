package agent

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/repoconfig"
)

const setupFile = "version: 1\nsetup:\n  - {name: Install, run: [uv, sync]}\n  - {name: Seed, run: [python, seed.py], timeout_minutes: 5}\n"

func TestASetupStepComesFromTheCloneAndOnlyFromTheFileIgluChecked(t *testing.T) {
	root := t.TempDir()
	j, m := testJobs(t, root)
	s := &Server{Jobs: j}
	s.Files.Root = root
	c := jobClient(t, s)
	repo := filepath.Join(root, "home/dev/work/risk")
	file := filepath.Join(repo, repoconfig.File)
	if err := errors.Join(os.Mkdir(repo, 0o750), os.WriteFile(file, []byte(setupFile), 0o600)); err != nil {
		t.Fatal(err)
	}
	step := agentapi.SetupStep{ID: jobID, Dir: "risk", File: repoconfig.File, SHA256: repoconfig.Digest([]byte(setupFile)), Step: 1, MemoryBytes: 1 << 30}

	refused := func(what string, status int, change func(*agentapi.SetupStep)) {
		t.Helper()
		req := step
		change(&req)
		var no *agentapi.Refused
		if err := c.RunSetup(context.Background(), req); !errors.As(err, &no) || no.Status != status {
			t.Errorf("%s: %v", what, err)
		}
	}
	refused("another file's hash", http.StatusConflict, func(r *agentapi.SetupStep) { r.SHA256 = repoconfig.Digest(nil) })
	refused("no such step", http.StatusConflict, func(r *agentapi.SetupStep) { r.Step = 2 })
	refused("no such clone", http.StatusConflict, func(r *agentapi.SetupStep) { r.Dir = "other" })
	refused("a way out", http.StatusBadRequest, func(r *agentapi.SetupStep) { r.Dir = ".." })
	refused("another file", http.StatusBadRequest, func(r *agentapi.SetupStep) { r.File = "package.json" })
	if m.args != nil {
		t.Fatalf("a refused step ran: %q", m.args)
	}

	// A link out of the work folder is not followed.
	out := filepath.Join(root, "etc.yml")
	if err := errors.Join(os.WriteFile(out, []byte(setupFile), 0o600), os.Mkdir(filepath.Join(root, "home/dev/work/linked"), 0o750),
		os.Symlink(out, filepath.Join(root, "home/dev/work/linked", repoconfig.File))); err != nil {
		t.Fatal(err)
	}
	refused("a link", http.StatusConflict, func(r *agentapi.SetupStep) { r.Dir = "linked" })

	if err := c.RunSetup(context.Background(), step); err != nil {
		t.Fatal(err)
	}
	until(t, "it runs", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.args != nil })
	for _, want := range []string{"--uid=dev", "--working-directory=/home/dev/work/risk", "--property=RuntimeMaxSec=300"} {
		if !slices.Contains(m.args, want) {
			t.Errorf("no %s in %q", want, m.args)
		}
	}
	if got := m.args[len(m.args)-2:]; !slices.Equal(got, []string{"python", "seed.py"}) {
		t.Errorf("it runs %q", got)
	}
	m.end(gone, nil)
	if e := ended(t, j, m); e.Run != jobID || e.Result != "succeeded" {
		t.Errorf("%+v", e)
	}
}

func TestTheRepositorysVariablesReachDevsShellsAndNoOneElses(t *testing.T) {
	f, _ := testFiles(t)
	path := filepath.Join(f.Root, repoProfile)
	if _, err := f.apply(agentapi.Config{Env: map[string]string{"APP_ENV": "it's $(id) `id`", "ZONE": "fx\nrates"}}); err != nil {
		t.Fatal(err)
	}
	shell := func(user string) string {
		out, err := exec.CommandContext(t.Context(), "/bin/bash", "-c", `id() { echo `+user+`; }; . "$1"; printf '%s|%s' "$APP_ENV" "$ZONE"`, "t", path).Output() //nolint:gosec // G204: the test's own words
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if got := shell("dev"); got != "it's $(id) `id`|fx\nrates" {
		t.Errorf("dev has %q", got)
	}
	if got := shell("root"); got != "|" {
		t.Errorf("root has %q", got)
	}
	for name, value := range map[string]string{"PATH": "/tmp", "LD_PRELOAD": "x.so", "HTTPS_PROXY": "x", "app": "x", "BIG": strings.Repeat("x", 1025)} {
		if _, err := f.apply(agentapi.Config{Env: map[string]string{name: value}}); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if _, err := f.apply(agentapi.Config{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file stays: %v", err)
	}
}
