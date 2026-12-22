package configio

import (
	"errors"
	"maps"
	"net/http"
	"net/http/cgi" //nolint:gosec // G504: Httpoxy was fixed in Go 1.6.3, and this serves one test
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const gitToken = "s3cret-token"

// gitServer serves a repository with git's own HTTP backend, behind a token,
// and gives its address, its folder and a way to run git in a clone.
func gitServer(t *testing.T) (GitRepo, string, func(args ...string) string) {
	t.Helper()
	root := t.TempDir()
	bare, clone := filepath.Join(root, "config.git"), filepath.Join(root, "clone")
	run := func(args ...string) string {
		t.Helper()
		c := exec.CommandContext(t.Context(), "git", args...) //nolint:gosec // G204: the test's own arguments
		c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=Dana", "GIT_AUTHOR_EMAIL=dana@example.com",
			"GIT_COMMITTER_NAME=Dana", "GIT_COMMITTER_EMAIL=dana@example.com")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	run("init", "-q", "--bare", "-b", "main", bare)
	run("-C", bare, "config", "http.receivepack", "true")
	path := strings.TrimSpace(run("--exec-path"))
	backend := &cgi.Handler{Path: filepath.Join(path, "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "REMOTE_USER=iglu"}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, _ := r.BasicAuth(); user == "" || password != gitToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/moved.git"):
			http.Redirect(w, r, "/config.git"+strings.TrimPrefix(r.URL.Path, "/moved.git")+"?"+r.URL.RawQuery, http.StatusFound) //nolint:gosec // G710: the redirect Iglu must not follow
		case strings.HasPrefix(r.URL.Path, "/broken.git"):
			http.Error(w, "an internal page", http.StatusBadGateway)
		default:
			backend.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	NewGit(server.Client())
	return GitRepo{URL: server.URL + "/config.git", Branch: "main", Token: gitToken}, bare, func(args ...string) string {
		t.Helper()
		if _, err := os.Stat(clone); err != nil {
			run("clone", "-q", bare, clone)
		}
		return run(append([]string{"-C", clone}, args...)...)
	}
}

func TestIgluCommitsWithoutAGitProgramAndGitReadsIt(t *testing.T) {
	repo, bare, clone := gitServer(t)
	ctx := t.Context()
	host := &Git{}

	b, err := host.Open(ctx, repo)
	if err != nil || b.Head() != "" || len(b.Files()) != 0 {
		t.Fatalf("an empty repository opens as %+v, %v", b, err)
	}
	first, err := b.Commit(ctx, "Add Iglu's configuration\n", map[string][]byte{"groups/a.yaml": []byte("slug: a\n"), "groups/b.yaml": []byte("slug: b\n"),
		"settings/01-general.yaml": []byte("category: general\n"), "manifest.yaml": []byte("format: yaml\n")})
	if err != nil {
		t.Fatal(err)
	}

	// Someone works on it with git: a file of theirs, an edit, a link.
	clone("pull", "-q")
	dir := filepath.Join(filepath.Dir(bare), "clone")
	for path, body := range map[string]string{"README.md": "Ours\n", "groups/a.yaml": "slug: a\nname: Edited\n", "groups/notes.txt": "x", "roles/r/deep.yaml": "slug: r\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, path)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "groups/link.yaml")); err != nil {
		t.Fatal(err)
	}
	clone("add", ".")
	clone("commit", "-q", "-m", "Edit")
	clone("push", "-q")

	if _, err := b.Commit(ctx, "Too late\n", map[string][]byte{"groups/a.yaml": []byte("x: 1\n")}); !errors.Is(err, ErrGitMoved) {
		t.Fatalf("a commit on a branch that moved on: %v", err)
	}
	b, err = host.Open(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(b.Files())); !slices.Equal(got, []string{"groups/a.yaml", "groups/b.yaml", "roles/r/deep.yaml", "settings/01-general.yaml"}) {
		t.Fatalf("files = %v", got)
	}
	if string(b.Files()["groups/a.yaml"]) != "slug: a\nname: Edited\n" || b.Head() == first {
		t.Fatalf("the edit was not read: %q", b.Files()["groups/a.yaml"])
	}
	second, err := b.Commit(ctx, "Apply change request 1\n", map[string][]byte{"settings/01-general.yaml": nil, "groups/b.yaml": []byte("slug: b\nname: B\n")})
	if err != nil || b.Head() != second || b.Files()["settings/01-general.yaml"] != nil || string(b.Files()["groups/b.yaml"]) != "slug: b\nname: B\n" {
		t.Fatalf("after the second commit: %s, %v, %v", second, slices.Sorted(maps.Keys(b.Files())), err)
	}

	clone("pull", "-q")
	clone("fsck", "--strict")
	if got := strings.Fields(clone("ls-files")); !slices.Equal(got, []string{"README.md", "groups/a.yaml", "groups/b.yaml", "groups/link.yaml", "groups/notes.txt", "manifest.yaml", "roles/r/deep.yaml"}) {
		t.Fatalf("the repository holds %v", got)
	}
	if got := clone("log", "--format=%an %s"); got != "Iglu Apply change request 1\nDana Edit\nIglu Add Iglu's configuration\n" {
		t.Fatalf("history = %q", got)
	}
}

func TestARepositoryIgluCannotUseSaysWhy(t *testing.T) {
	repo, bare, clone := gitServer(t)
	ctx := t.Context()
	host := &Git{}
	b, err := host.Open(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Commit(ctx, "Start\n", map[string][]byte{"groups/a.yaml": []byte("slug: a\n")}); err != nil {
		t.Fatal(err)
	}
	with := func(change func(*GitRepo)) GitRepo {
		r := repo
		change(&r)
		return r
	}
	for name, tc := range map[string]struct {
		repo GitRepo
		says string
	}{
		"a bad token":   {with(func(r *GitRepo) { r.Token = "old" }), "refused Iglu's token"},
		"no repository": {with(func(r *GitRepo) { r.URL = strings.Replace(r.URL, "config.git", "other.git", 1) }), "no such repository"},
		"no branch":     {with(func(r *GitRepo) { r.Branch = "release" }), `no branch "release"`},
		"a redirect":    {with(func(r *GitRepo) { r.URL = strings.Replace(r.URL, "config.git", "moved.git", 1) }), ""},
		"a server down": {with(func(r *GitRepo) { r.URL = strings.Replace(r.URL, "config.git", "broken.git", 1) }), "answered 502"},
	} {
		_, err := host.Open(ctx, tc.repo)
		var p *Problem
		if !errors.As(err, &p) || !strings.Contains(p.Message, tc.says) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.Contains(p.Message, tc.repo.Token) || strings.Contains(p.Message, "internal page") {
			t.Errorf("%s: the problem gives too much away: %s", name, p.Message)
		}
	}

	hook := filepath.Join(bare, "hooks", "update")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil { //nolint:gosec // G306: a hook must be executable
		t.Fatal(err)
	}
	if b, err = host.Open(ctx, repo); err != nil {
		t.Fatal(err)
	}
	var p *Problem
	if _, err := b.Commit(ctx, "Refused\n", map[string][]byte{"groups/b.yaml": []byte("slug: b\n")}); !errors.As(err, &p) || !strings.Contains(p.Message, "refused Iglu's commit") {
		t.Fatalf("a protected branch: %v", err)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}

	// A small pack that unfolds past the limit is refused, not read.
	defer func(was int64) { maxRepo = was }(maxRepo)
	maxRepo = 1 << 20
	clone("pull", "-q")
	big := filepath.Join(filepath.Dir(bare), "clone", "zeros.bin")
	if err := os.WriteFile(big, make([]byte, maxRepo+1), 0o600); err != nil {
		t.Fatal(err)
	}
	clone("add", ".")
	clone("commit", "-q", "-m", "Big")
	clone("push", "-q")
	if _, err := host.Open(ctx, repo); !errors.As(err, &p) || !strings.Contains(p.Message, "larger than 256 MB") {
		t.Fatalf("an oversized file: %v", err)
	}
}
