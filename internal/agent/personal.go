package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// editorUser is code-server's User folder in dev's home, where the person's
// own settings, key bindings and snippets are.
const editorUser = ".local/share/code-server/User"

// openOwn opens a file of dev's for reading. A person whose dotfiles link
// settings.json into ~/.dotfiles often uses the full path, which os.Root
// refuses, so one such link is followed by name, still inside the home.
func openOwn(home *os.Root, rel string) (*os.File, error) {
	f, err := regular(home.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0))
	if err == nil {
		return f, nil
	}
	if target, lerr := home.Readlink(rel); lerr == nil {
		if in, ok := inHome(target); ok {
			return regular(home.OpenFile(in, os.O_RDONLY|syscall.O_NONBLOCK, 0))
		}
	}
	return nil, err
}

// editorFiles reads the person's settings, key bindings and snippets.
func editorFiles(root string) (map[string]string, error) {
	files := map[string]string{}
	home, err := openHome(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = home.Close() }()
	names := []string{"settings.json", "keybindings.json"}
	if dir, err := home.OpenFile(editorUser+"/snippets", os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
		entries, err := dir.ReadDir(1000)
		_ = dir.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("the snippets folder: %w", err)
		}
		for _, e := range entries {
			if name := "snippets/" + e.Name(); !e.IsDir() && agentapi.EditorFile(name) {
				names = append(names, name)
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the snippets folder: %w", err)
	}
	left := int64(agentapi.MaxEditorSettings + 1) // Check refuses that much
	for _, name := range names {
		f, err := openOwn(home, filepath.Join(editorUser, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		text, err := io.ReadAll(io.LimitReader(f, left))
		_ = f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		files[name] = string(text)
		left -= int64(len(text))
	}
	return files, nil
}

// asCodeServer runs code-server's command line as dev with what its unit
// gives it: the proxy, and the gallery the firm chose. dev's own profile is
// left out, so it cannot break this.
func (s *Server) asCodeServer(ctx context.Context, args ...string) ([]byte, error) {
	const env = `set -a; CODE_SERVER_CONFIG=/etc/iglu/code-server.yaml; for f in proxy packages; do [ ! -r /etc/iglu/$f.env ] || . /etc/iglu/$f.env; done; exec /usr/bin/code-server "$@"`
	return s.Dev(ctx, filepath.Join(s.Files.Root, devHome), append([]string{"/bin/sh", "-c", env, "code-server"}, args...))
}

// ownExtensions are the installed extensions the template did not bring.
func (s *Server) ownExtensions(ctx context.Context) ([]string, error) {
	out, err := s.asCodeServer(ctx, "--list-extensions")
	if err != nil {
		return nil, fmt.Errorf("the extensions cannot be listed: %w", err)
	}
	skip, err := s.shippedExtensions()
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for line := range strings.Lines(strings.ToLower(string(out))) {
		if id := strings.TrimSpace(line); agentapi.ExtensionID.MatchString(id) && !slices.Contains(skip, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// shippedExtensions are the extensions the template brings, in lower case.
func (s *Server) shippedExtensions() ([]string, error) {
	b, err := os.ReadFile(filepath.Join(s.Files.Root, agentapi.TemplateExtensions)) //nolint:gosec // a fixed path
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return strings.Fields(strings.ToLower(string(b))), nil
}

func (s *Server) exportSettings(w http.ResponseWriter, r *http.Request) {
	var out agentapi.EditorSettings
	var err error
	if out.Files, err = editorFiles(s.Files.Root); err == nil {
		out.Extensions, err = s.ownExtensions(r.Context())
	}
	if err == nil {
		err = out.Check()
	}
	if err != nil {
		slog.Warn("the editor settings were not read", "error", err.Error())
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) importSettings(w http.ResponseWriter, r *http.Request) {
	var in agentapi.EditorSettings
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 7*agentapi.MaxEditorSettings))
	dec.DisallowUnknownFields()
	err := dec.Decode(&in)
	if err == nil {
		err = in.Check()
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := writeEditorFiles(s.Files.Root, in.Files); err != nil {
		slog.Error("the editor settings were not written", "error", err.Error())
		http.Error(w, "the editor settings were not written", http.StatusInternalServerError)
		return
	}
	slog.Info("editor settings written", "files", len(in.Files))
	w.WriteHeader(http.StatusNoContent)
}

// writeEditorFiles writes the person's settings as dev's, readable by dev
// alone: people keep tokens in them.
func writeEditorFiles(root string, files map[string]string) error {
	if len(files) == 0 {
		return nil
	}
	if err := devDirs(root, ".local", ".local/share", ".local/share/code-server", editorUser, editorUser+"/snippets"); err != nil {
		return err
	}
	home, err := openHome(root)
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	for name, text := range files {
		rel := filepath.Join(editorUser, name)
		if _, err := replaceIn(home, rel, []byte(text), 0o600); err != nil {
			return err
		}
		if err := giveToDev(home, rel); err != nil {
			return err
		}
	}
	return nil
}

// giveToDev makes rel, not what it links to, belong to the owner of the home.
func giveToDev(home *os.Root, rel string) error {
	info, err := home.Stat(".")
	if err != nil {
		return err
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); ok {
		return home.Lchown(rel, int(owner.Uid), int(owner.Gid))
	}
	return nil
}

func (s *Server) installExtension(w http.ResponseWriter, r *http.Request) {
	var req agentapi.ExtensionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&req); err != nil || !agentapi.ExtensionID.MatchString(req.ID) {
		http.Error(w, "the request does not name an extension", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if shipped, err := s.shippedExtensions(); err == nil && slices.Contains(shipped, strings.ToLower(req.ID)) {
		_ = json.NewEncoder(w).Encode(agentapi.ExtensionInstalled{Shipped: true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), agentapi.ExtensionTimeout)
	defer cancel()
	out, err := s.asCodeServer(ctx, "--install-extension", req.ID)
	if err != nil {
		reason := lastLine(out, "")
		if len(strings.TrimSpace(string(out))) == 0 {
			reason = "code-server did not install it: " + err.Error()
		}
		if ctx.Err() != nil {
			reason = "it took longer than 2 minutes"
		}
		slog.Warn("an extension was not installed", "extension", req.ID, "error", err.Error(), "code-server", reason)
		http.Error(w, reason, http.StatusUnprocessableEntity)
		return
	}
	slog.Info("an extension was installed", "extension", req.ID)
	_ = json.NewEncoder(w).Encode(agentapi.ExtensionInstalled{})
}

// linkedDotfiles are linked into the home folder when a dotfiles repository
// has no install script (spec §26.2).
var linkedDotfiles = []string{".bashrc", ".gitconfig", ".vimrc", ".tmux.conf"}

// dotfilesDir is where the person's dotfiles repository goes, in the home.
const dotfilesDir = ".dotfiles"

func (s *Server) dotfiles(w http.ResponseWriter, r *http.Request) {
	var req agentapi.DotfilesRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	err := dec.Decode(&req)
	if err == nil {
		err = req.Check()
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	home, err := openHome(s.Files.Root)
	if err != nil {
		slog.Error("the dotfiles were not applied", "error", err.Error())
		http.Error(w, "the home folder cannot be opened", http.StatusInternalServerError)
		return
	}
	defer func() { _ = home.Close() }()
	got := s.applyDotfiles(r.Context(), home, req)
	slog.Info("dotfiles", "script", got.Script, "linked", len(got.Linked), "problem", got.Problem)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(got)
}

// applyDotfiles clones the repository and runs its script, or links the
// known files. Asked again after a stop halfway, it uses the clone it made.
func (s *Server) applyDotfiles(ctx context.Context, home *os.Root, req agentapi.DotfilesRequest) agentapi.DotfilesResult {
	if problem := s.cloneDotfiles(ctx, home, req); problem != "" {
		return agentapi.DotfilesResult{Problem: problem}
	}
	info, err := home.Stat(filepath.Join(dotfilesDir, req.Script))
	if err != nil || !info.Mode().IsRegular() {
		linked, err := linkDotfiles(home)
		if err != nil {
			return agentapi.DotfilesResult{Linked: linked, Problem: err.Error()}
		}
		return agentapi.DotfilesResult{Linked: linked}
	}
	// A login shell first, as in dev's own terminal: the language versions,
	// the registries and the proxy are in its profile.
	argv := []string{"/bin/bash", "-lc", `exec "$@"`, "bash", "./" + req.Script}
	if info.Mode()&0o100 == 0 {
		argv = slices.Insert(argv, 4, "/bin/bash")
	}
	ctx, cancel := context.WithTimeout(ctx, agentapi.DotfilesTimeout)
	defer cancel()
	out, err := s.Dev(ctx, filepath.Join(s.Files.Root, devHome, dotfilesDir), argv)
	got := agentapi.DotfilesResult{Script: req.Script, Output: strings.TrimSpace(strings.ToValidUTF8(masker(s.secretValues())(string(out)), "\uFFFD"))}
	got.Output = strings.ReplaceAll(got.Output, "\x00", "")
	switch {
	case err != nil && ctx.Err() != nil:
		got.Problem = req.Script + " ran longer than 5 minutes and was stopped"
	case err != nil:
		got.Problem = req.Script + " failed: " + err.Error()
	}
	return got
}

// cloneDotfiles puts the repository in ~/.dotfiles through a folder beside
// it, so a clone cut short is never taken for a whole one. The credential
// travels as in clone.
func (s *Server) cloneDotfiles(ctx context.Context, home *os.Root, req agentapi.DotfilesRequest) (problem string) {
	const making = dotfilesDir + ".iglu-new"
	dir := filepath.Join(s.Files.Root, devHome)
	env := []string{"PATH=" + rootPath, "HOME=" + dir, "GIT_TERMINAL_PROMPT=0"}
	if _, err := home.Lstat(dotfilesDir); err == nil {
		out, err := s.Git.Run(ctx, []string{"git", "-C", filepath.Join(dir, dotfilesDir), "config", "--get", "remote.origin.url"}, env, nil)
		if err == nil && strings.TrimSpace(string(out)) == req.URL {
			return ""
		}
		return "~/.dotfiles is already there and holds something else"
	}
	if err := home.RemoveAll(making); err != nil {
		return "the clone could not start: " + err.Error()
	}
	env = append(env, s.Files.proxyEnv()...)
	if req.Authorization != "" {
		u, _ := url.Parse(req.URL) // Check parsed it
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http."+u.Scheme+"://"+u.Host+"/.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: "+req.Authorization)
	}
	ctx, cancel := context.WithTimeout(ctx, agentapi.CloneTimeout)
	defer cancel()
	out, err := s.Git.Run(ctx, []string{"git", "clone", "--", req.URL, filepath.Join(dir, making)}, env, nil)
	if err == nil {
		err = home.Rename(making, dotfilesDir)
	}
	if err != nil {
		return "the repository was not cloned: " + lastLine(out, req.Authorization)
	}
	return ""
}

// linkDotfiles links the known files of ~/.dotfiles into the home, keeping
// what was there as NAME.before-dotfiles.
func linkDotfiles(home *os.Root) (linked []string, err error) {
	for _, name := range linkedDotfiles {
		target := filepath.Join(dotfilesDir, name)
		if _, err := home.Lstat(target); err != nil {
			continue // the repository does not have it
		}
		if have, err := home.Readlink(name); err == nil && have == target {
			linked = append(linked, name)
			continue
		}
		if err := home.Rename(name, name+".before-dotfiles"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return linked, fmt.Errorf("%s could not be put aside: %w", name, err)
		}
		if err := home.Symlink(target, name); err != nil {
			return linked, fmt.Errorf("%s could not be linked: %w", name, err)
		}
		if err := giveToDev(home, name); err != nil {
			return linked, err
		}
		linked = append(linked, name)
	}
	return linked, nil
}

// rootPath is the PATH for commands the agent runs.
const rootPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// AsDev runs argv as the dev user in dir with a plain environment and no
// input, and returns the last of what it printed. When ctx ends, everything
// in its process group is killed.
func AsDev(ctx context.Context, dir string, argv []string) ([]byte, error) {
	dev, err := user.Lookup("dev")
	if err != nil {
		return nil, err
	}
	uid, _ := strconv.ParseUint(dev.Uid, 10, 32)
	gid, _ := strconv.ParseUint(dev.Gid, 10, 32)
	return runGroup(ctx, dir, argv, &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)})
}

// runGroup is AsDev for the user cred names, or for the agent's own.
func runGroup(ctx context.Context, dir string, argv []string, cred *syscall.Credential) ([]byte, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // argv is built in this file from checked requests
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + rootPath, "HOME=" + devHome, "USER=dev", "LOGNAME=dev", "SHELL=/bin/bash", "LANG=C.UTF-8"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred, Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// A program it left running keeps the output open; that is not waited for.
	cmd.WaitDelay = 2 * time.Second
	var out outputTail
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	return out, err
}

// outputTail keeps the last tailSize bytes written to it.
type outputTail []byte

const tailSize = 64 << 10

func (t *outputTail) Write(p []byte) (int, error) {
	*t = append(*t, p...)
	if over := len(*t) - tailSize; over > 0 {
		*t = slices.Delete(*t, 0, over)
	}
	return len(p), nil
}
