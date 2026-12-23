package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// personalFiles are what a person's programs keep of them in the home folder,
// by kind (spec §12.16). A pattern is matched in its own folder only.
var personalFiles = []struct {
	what  string
	paths []string
}{
	{agentapi.CleanHistory, []string{
		".*_history", ".*history", ".lesshst", ".viminfo", ".wget-hsts", ".local/state/lesshst", ".local/share/fish/fish_history",
		".ipython/profile_*/history.sqlite", ".ipython/profile_*/db", ".local/share/nvim/shada", ".local/state/nvim/shada", ".vim/.netrwhist",
		".local/share/rstudio", ".local/share/recently-used.xbel", ".local/share/Trash",
	}},
	{agentapi.CleanSSH, []string{".ssh"}},
	{agentapi.CleanGit, []string{".git-credentials", ".git-credential-cache", ".cache/git", ".gitconfig", ".config/git"}},
	{agentapi.CleanSignIns, []string{
		".netrc", "_netrc", ".aws", ".azure", ".kube", ".docker", ".gnupg", ".password-store", ".pgpass", ".my.cnf", ".mylogin.cnf", ".odbc.ini",
		".npmrc", ".yarnrc", ".yarnrc.yml", ".pypirc", ".pip", ".condarc", ".config/pip", ".config/uv", ".m2/settings.xml", ".m2/settings-security.xml",
		".gradle/gradle.properties", ".nuget/NuGet", ".config/NuGet", ".cargo/credentials", ".cargo/credentials.toml", ".gem/credentials",
		".terraformrc", ".terraform.d/credentials.tfrc.json", ".vault-token", ".databrickscfg", ".snowflake", ".snowsql", ".dbt", ".Renviron",
		".config/gh", ".config/hub", ".config/glab-cli", ".config/gcloud", ".config/rclone", ".config/github-copilot", ".config/containers",
		".claude", ".claude.json", ".codex", ".gemini", ".continue", ".local/share/keyrings", ".local/share/jupyter/runtime",
		".local/share/jupyter/notebook_secret", ".jupyter/jupyter_server_config.json", ".jupyter/jupyter_notebook_config.json",
	}},
	{agentapi.CleanDotfiles, []string{dotfilesDir, dotfilesDir + ".iglu-new"}},
	{agentapi.CleanEditor, []string{editorUser, ".local/share/code-server/logs", ".local/share/code-server/coder-logs", ".local/share/code-server/coder.json", ".config/code-server"}},
	{agentapi.CleanTemp, []string{".cache", ".iglu", ".local/share/docker", ".local/share/containers"}},
}

// cannotClean is a reason the person can act on.
type cannotClean struct{ msg string }

func (e cannotClean) Error() string { return e.msg }

// sanitise is POST /sanitise: it makes this igloo, a working copy, ready to
// become a team template (spec §12.16). It is not undone, so the request names
// the copy by its address and any other igloo refuses.
func (s *Server) sanitise(w http.ResponseWriter, r *http.Request) {
	var req agentapi.SanitiseRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18))
	dec.DisallowUnknownFields()
	err := dec.Decode(&req)
	if err == nil {
		err = req.Check()
	}
	if err == nil && !onlyCertificates(req.CA) {
		err = errors.New("the certificate authority of Iglu is not a certificate")
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	mine, err := os.ReadFile(filepath.Join(s.Dir, "mac"))
	if err != nil || !strings.EqualFold(string(mine), req.MAC) {
		http.Error(w, "this is not the working copy that was named", http.StatusConflict)
		return
	}
	got, err := s.clean(r.Context(), req)
	var told cannotClean
	switch {
	case errors.As(err, &told):
		http.Error(w, told.msg, http.StatusUnprocessableEntity)
	case err != nil:
		slog.Error("the copy was not cleaned", "event", "agent.sanitise_failed", "error", err.Error())
		http.Error(w, "the copy was not cleaned", http.StatusInternalServerError)
	default:
		slog.Info("the copy was cleaned", "kept_work", req.KeepWork)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(got)
	}
}

// cleaning is one run of clean.
type cleaning struct {
	// home is the folder being cleaned, and root the system it is in.
	home  *os.Root
	root  string
	found map[string]*agentapi.SanitiseItem
	// repos are the git folders in the home, and links those into the dotfiles.
	repos, links []string
}

func (s *Server) clean(ctx context.Context, req agentapi.SanitiseRequest) (agentapi.SanitiseReport, error) {
	report := agentapi.SanitiseReport{KeptWork: req.KeepWork, Items: []agentapi.SanitiseItem{}}
	// Nothing of dev's runs from here on: a shell writes its history as it ends.
	if err := s.StopDev(ctx); err != nil {
		return report, err
	}
	home, err := openHome(s.Files.Root)
	if err != nil {
		return report, err
	}
	defer func() { _ = home.Close() }()
	c := &cleaning{home: home, root: s.Files.Root, found: map[string]*agentapi.SanitiseItem{}}
	kinds := []string{agentapi.CleanHistory, agentapi.CleanSSH, agentapi.CleanGit, agentapi.CleanSignIns, agentapi.CleanDotfiles, agentapi.CleanEditor,
		agentapi.CleanSecrets, agentapi.CleanAgent, agentapi.CleanTemp, agentapi.CleanWork, agentapi.CleanGitRemotes}
	for _, k := range kinds {
		c.found[k] = &agentapi.SanitiseItem{What: k}
	}
	if err := c.inHome(s, req.KeepWork); err != nil {
		return report, err
	}
	if err := c.outside(ctx, s, req); err != nil {
		return report, err
	}
	for _, k := range kinds {
		report.Items = append(report.Items, *c.found[k])
	}
	if s.Sync != nil {
		s.Sync()
	}
	return report, nil
}

// inHome cleans dev's home. dev made every name in it, so all of it goes
// through the home's os.Root.
func (c *cleaning) inHome(s *Server, keepWork bool) error {
	// First what the lock set aside comes back, so it goes with the rest.
	if err := s.setLock(false); err != nil {
		return err
	}
	if err := c.look(); err != nil {
		return err
	}
	for _, l := range c.links {
		if err := c.remove(agentapi.CleanDotfiles, l); err != nil {
			return err
		}
	}
	if err := c.personal(); err != nil {
		return err
	}
	if !keepWork {
		if err := c.work(); err != nil {
			return err
		}
	}
	for _, repo := range c.repos {
		if err := c.forget(repo); err != nil {
			return err
		}
	}
	return c.skeleton(s.Files.Root)
}

// personal removes personalFiles.
func (c *cleaning) personal() error {
	for _, kind := range personalFiles {
		for _, p := range kind.paths {
			if err := c.removeAll(kind.what, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// look walks the home once for git folders and links into the dotfiles.
func (c *cleaning) look() error {
	return walkRoot(c.home, ".", func(name string, info fs.FileInfo) error {
		if info.Mode()&fs.ModeSymlink != 0 {
			to, err := c.home.Readlink(name)
			if err != nil {
				return err
			}
			if !path.IsAbs(to) {
				to = path.Join(devHome, path.Dir(name), to)
			}
			if inDir(path.Clean(to), devHome+"/"+dotfilesDir) {
				c.links = append(c.links, name)
			}
			return nil
		}
		// A folder with these three is one git uses, whatever its name: a bare
		// clone or a submodule's.
		if info.IsDir() && c.isDir(name+"/objects") && c.has(name+"/HEAD") && c.has(name+"/config") {
			c.repos = append(c.repos, name)
		}
		return nil
	})
}

func (c *cleaning) has(name string) bool {
	_, err := c.home.Lstat(name)
	return err == nil
}

func (c *cleaning) isDir(name string) bool {
	info, err := c.home.Lstat(name)
	return err == nil && info.IsDir()
}

// removeAll removes what a pattern matches, in folders that are really there. A
// link to something is refused, as what it leads to would stay.
func (c *cleaning) removeAll(what, pattern string) error {
	dir, base := path.Split(pattern)
	dir = path.Clean(dir)
	dirs := []string{dir}
	if strings.ContainsAny(dir, "*") {
		var err error
		if dirs, err = c.match(path.Dir(dir), path.Base(dir)); err != nil {
			return err
		}
	}
	for _, d := range dirs {
		names, err := c.match(d, base)
		if err != nil {
			return err
		}
		for _, n := range names {
			if c.leads(n) {
				return linked(n)
			}
			if err := c.remove(what, n); err != nil {
				return err
			}
		}
	}
	return nil
}

// leads reports whether name is a link to a file or folder. One to /dev/null,
// or to nothing, is how people turn a history off.
func (c *cleaning) leads(name string) bool {
	to, err := c.home.Readlink(name)
	if err != nil {
		return false
	}
	if path.IsAbs(to) {
		to = filepath.Join(c.root, to)
	} else {
		to = filepath.Join(c.home.Name(), path.Dir(name), to)
	}
	info, err := os.Stat(to)
	return err == nil && (info.IsDir() || info.Mode().IsRegular()) || err != nil && !errors.Is(err, fs.ErrNotExist)
}

// match lists what is in dir under names that fit pattern. A link on the way
// to dir is refused: what it leads to would stay behind unseen.
func (c *cleaning) match(dir, pattern string) ([]string, error) {
	at := "."
	for _, part := range strings.Split(dir, "/") {
		at = path.Join(at, part)
		info, err := c.home.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, linked(at)
		}
		if !info.IsDir() {
			return nil, nil
		}
	}
	if !strings.Contains(pattern, "*") {
		if name := path.Join(dir, pattern); c.has(name) {
			return []string{name}, nil
		}
		return nil, nil
	}
	f, err := c.home.Open(dir)
	if err != nil {
		return nil, err
	}
	names, err := f.Readdirnames(-1)
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	var out []string
	for _, n := range names {
		if ok, _ := path.Match(pattern, n); ok {
			out = append(out, path.Join(dir, n))
		}
	}
	slices.Sort(out)
	return out, nil
}

func linked(name string) error {
	return cannotClean{"~/" + name + " is a link, so Iglu cannot clean what it leads to. Make it a real folder in the igloo, save the igloo and publish again."}
}

// remove counts and removes name, a link itself rather than what it names.
func (c *cleaning) remove(what, name string) error {
	info, err := c.home.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	c.count(what, info)
	if info.IsDir() {
		if err := walkRoot(c.home, name, func(_ string, info fs.FileInfo) error { c.count(what, info); return nil }); err != nil {
			return err
		}
	}
	return c.home.RemoveAll(name)
}

func (c *cleaning) count(what string, info fs.FileInfo) {
	if item := c.found[what]; !info.IsDir() {
		item.Files++
		if info.Mode().IsRegular() {
			item.Bytes += info.Size()
		}
	}
}

// work empties the work folder and removes the clones elsewhere in the home.
// Those below a hidden folder stay: they are how tools such as pyenv install
// themselves.
func (c *cleaning) work() error {
	const work = "work"
	names, err := c.match(work, "*")
	if err != nil {
		return err
	}
	for _, repo := range c.repos {
		clone := path.Dir(repo)
		switch {
		case path.Base(repo) != ".git":
			clone = repo // a bare one
		case clone == ".":
			clone = repo // the home folder itself is a clone: only its history goes
		}
		if hidden := strings.HasPrefix(clone, ".") || strings.Contains(clone, "/."); !hidden || clone == ".git" {
			names = append(names, clone)
		}
	}
	for _, n := range names {
		if err := c.remove(agentapi.CleanWork, n); err != nil {
			return err
		}
	}
	return nil
}

// keptSettings are the settings of a clone that say how it is stored. The
// rest goes: remotes, credentials, the person's name and commands git runs.
var keptSettings = map[string][]string{
	"core":       {"repositoryformatversion", "filemode", "bare", "logallrefupdates", "ignorecase", "precomposeunicode", "symlinks", "autocrlf", "eol"},
	"extensions": {"objectformat", "refstorage", "noop"},
}

// forget rewrites the settings of a clone that stays and removes its logs,
// which hold the addresses it was cloned from and who worked in it.
func (c *cleaning) forget(repo string) error {
	name := path.Join(repo, "config")
	info, err := c.home.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // removed with the clone
	}
	if err != nil {
		return err
	}
	f, err := regular(c.home.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0))
	if err != nil {
		return cannotClean{"The settings of the clone in ~/" + path.Dir(repo) + " cannot be read."}
	}
	const most = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(f, most+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if len(raw) > most {
		return cannotClean{"The settings of the clone in ~/" + path.Dir(repo) + " are over 1 MB."}
	}
	c.count(agentapi.CleanGitRemotes, info)
	if err := c.asOwner(name, storageSettings(raw), 0o644); err != nil {
		return err
	}
	stale := []string{"logs", "FETCH_HEAD", "ORIG_HEAD", "config.worktree"}
	if trees, err := c.match(path.Join(repo, "worktrees"), "*"); err == nil {
		for _, t := range trees {
			rel := strings.TrimPrefix(t, repo+"/")
			stale = append(stale, rel+"/logs", rel+"/config.worktree")
		}
	}
	for _, n := range stale {
		if err := c.remove(agentapi.CleanGitRemotes, path.Join(repo, n)); err != nil {
			return err
		}
	}
	return nil
}

// storageSettings is a clone's settings file with keptSettings alone.
func storageSettings(raw []byte) []byte {
	var out bytes.Buffer
	keys := []string(nil)
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(nil, len(raw)+1)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			section := strings.ToLower(strings.Trim(line, "[] \t"))
			if keys = keptSettings[section]; keys != nil {
				out.WriteString("[" + section + "]\n")
			}
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(value)
		if slices.Contains(keys, key) && plainSetting(value) {
			out.WriteString("\t" + key + " = " + value + "\n")
		}
	}
	return out.Bytes()
}

// plainSetting is a word such as true, 1 or sha256.
func plainSetting(v string) bool {
	return v != "" && len(v) <= 32 && !strings.ContainsFunc(v, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	})
}

// asOwner writes a file in the home as dev's.
func (c *cleaning) asOwner(name string, data []byte, mode os.FileMode) error {
	if _, err := replaceIn(c.home, name, data, mode); err != nil {
		return err
	}
	info, err := c.home.Stat(".")
	if err != nil {
		return err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("the dev user's home folder has no owner")
	}
	return c.home.Lchown(name, int(owner.Uid), int(owner.Gid))
}

// skeleton puts back the distribution's own start files where the person's
// were links into their dotfiles.
func (c *cleaning) skeleton(root string) error {
	for _, n := range []string{".bashrc", ".profile", ".bash_logout"} {
		text, err := os.ReadFile(filepath.Join(root, "etc/skel", n)) //nolint:gosec // G304: the system's own folder
		if errors.Is(err, fs.ErrNotExist) || c.has(n) {
			continue
		}
		if err == nil {
			err = c.asOwner(n, text, 0o644)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// outside cleans what Iglu and the system keep outside the home, and ends with
// the agent's own state, so a run that stops before it can be asked again.
func (c *cleaning) outside(ctx context.Context, s *Server, req agentapi.SanitiseRequest) error {
	root := s.Files.Root
	// With sudo a person may have worked as root too.
	if r, err := os.OpenRoot(filepath.Join(root, "root")); err == nil {
		err = (&cleaning{home: r, root: root, found: c.found}).personal()
		if err = errors.Join(err, r.Close()); err != nil {
			return fmt.Errorf("/root: %w", err)
		}
	}
	for dir, what := range map[string]string{
		filepath.Dir(agentapi.SecretsFile) + "/personal": agentapi.CleanSecrets,
		"/var/spool/cron/crontabs":                       agentapi.CleanSecrets,
		"/var/spool/cron/atjobs":                         agentapi.CleanSecrets,
		"/var/lib/systemd/linger":                        agentapi.CleanSecrets,
		"/tmp":                                           agentapi.CleanTemp,
		"/var/tmp":                                       agentapi.CleanTemp,
		"/var/log/journal":                               agentapi.CleanTemp,
		agentapi.HooksSpool:                              agentapi.CleanTemp,
		// Volumes, the settings of containers with their passwords, and images,
		// which the scan does not look into.
		"/var/lib/docker":     agentapi.CleanTemp,
		"/var/lib/containerd": agentapi.CleanTemp,
		"/var/lib/containers": agentapi.CleanTemp,
	} {
		if err := c.empty(what, filepath.Join(root, dir)); err != nil {
			return err
		}
	}
	// What Iglu applied for this igloo goes the way it came.
	err := errors.Join(s.Files.secrets(nil, nil), writeData(root, nil), s.Files.repoEnv(nil), s.Commands.set(false, nil), removeIfThere(s.Files.Sudoers))
	if s.Sites != nil {
		_, serr := s.Sites.apply(ctx, agentapi.SitesRequest{})
		err = errors.Join(err, serr)
	}
	if s.SSH != nil {
		err = errors.Join(err, s.SSH.apply(ctx, agentapi.Config{}))
	}
	if err != nil {
		return err
	}
	c.found[agentapi.CleanAgent].Files++ // the CA pin
	if _, err := replace(filepath.Join(root, agentapi.InternalCAFile), []byte(req.CA), 0o644); err != nil {
		return err
	}
	if err := s.Files.UpdateCAs(); err != nil {
		return err
	}
	for name, text := range map[string]string{agentapi.EnrolKeyFile: req.EnrolKey, agentapi.BuildIDFile: req.BuildID} {
		if _, err := replace(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			return err
		}
	}
	// Empty, systemd gives each igloo made from the template an id of its own.
	if err := os.Truncate(filepath.Join(root, "etc/machine-id"), 0); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return c.empty(agentapi.CleanAgent, s.Dir, "mac")
}

// empty removes what is in dir, one of the system's folders, but for keep.
func (c *cleaning) empty(what, dir string, keep ...string) error {
	r, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	f, err := r.Open(".")
	if err != nil {
		return err
	}
	names, err := f.Readdirnames(-1)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	in := &cleaning{home: r, found: c.found}
	for _, n := range names {
		if slices.Contains(keep, n) {
			continue
		}
		if err := in.remove(what, n); err != nil {
			return fmt.Errorf("%s: %w", dir, err)
		}
	}
	return nil
}

// StopDev ends every program of the dev user, and Docker with its containers,
// and keeps the services from starting them again.
func StopDev(ctx context.Context) error {
	uid, _, err := DevOwner()
	if err != nil {
		return err
	}
	units := []string{"stop", "docker.socket", "docker.service", "containerd.service"}
	for _, u := range appUnits {
		units = append(units, u)
	}
	_ = exec.CommandContext(ctx, "systemctl", units...).Run() //nolint:gosec // fixed unit names; one that is not there is fine
	return stopAll("/proc", uid, syscall.Kill)
}

// stopAll kills the processes of uid until there are none: one may start
// another meanwhile.
func stopAll(proc string, uid int, kill func(int, syscall.Signal) error) error {
	want := strconv.Itoa(uid)
	for try := range 50 {
		left := 0
		dirs, err := filepath.Glob(filepath.Join(proc, "[0-9]*"))
		if err != nil {
			return err
		}
		for _, d := range dirs {
			pid, err := strconv.Atoi(filepath.Base(d))
			if err != nil {
				continue
			}
			// Not the folder's owner: that is root for a program that hides itself.
			var mine, ended bool
			for line := range strings.Lines(readText(filepath.Join(d, "status"))) {
				if v, ok := strings.CutPrefix(line, "Uid:"); ok {
					mine = slices.Contains(strings.Fields(v), want)
				} else if v, ok := strings.CutPrefix(line, "State:"); ok {
					ended = strings.HasPrefix(strings.TrimSpace(v), "Z") // it waits to be read
				}
			}
			if mine && !ended {
				left++
				_ = kill(pid, syscall.SIGKILL)
			}
		}
		if left == 0 {
			return nil
		}
		if try > 0 {
			time.Sleep(100 * time.Millisecond)
		}
	}
	return errors.New("the dev user's programs do not stop")
}
