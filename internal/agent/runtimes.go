package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Runtimes installs language and tool versions from Iglu's runtime store
// side by side, in Root/<lang>/<version>, and makes the defaults the ones
// shells and kernels use (spec §12.22).
type Runtimes struct {
	// Root is where versions are unpacked.
	Root string
	// MiseConfig is mise's system-wide config, which names the defaults.
	MiseConfig string
	// Profile is the shell profile that puts the shims and the defaults
	// mise cannot manage on PATH.
	Profile string
	// Fetch downloads an artifact from the runtime store by its SHA-256.
	Fetch func(ctx context.Context, sha256 string) (io.ReadCloser, error)
	// Kernels is Jupyter's system kernel folder, where each Python and R
	// version gets a kernel.
	Kernels string
	// ProxyEnv is the egress proxy's environment file (KEY=value lines),
	// used to install the kernel packages through the firm's registries. In a
	// Windows igloo Run knows the proxy.
	ProxyEnv string
	// RProfile names R's CRAN mirror (rProfile).
	RProfile string
	// Program is the agent's own in a Windows igloo, for its wrappers are links to
	// it (behind), and "" in a Linux one.
	Program string
	// Run runs argv as root in dir with a fixed environment plus env: only
	// tar, a Rust installer, mise, and an installed Python or R adding its
	// kernel package or the RStudio addin, never a command Iglu names.
	Run func(ctx context.Context, dir string, argv []string, env ...string) ([]byte, error)
	// Pins holds the R, .NET and Rust versions repositories use, as
	// Pins/<repository>/<lang>: the version, then the pin it replaces.
	Pins string
	// WorkDir is where repositories are cloned (Git.WorkDir).
	WorkDir string
	// RAddin is the RStudio addin's source package (§12.20), which the
	// template ships when it has RStudio; each R version gets it installed.
	RAddin string
}

// wrapped are the languages mise cannot switch, with the programs Iglu's
// wrappers stand in for, each in the version's folder (D-430). mise looks for
// Rust's in the user's own ~/.cargo/bin, not in the folder it links (D-1017).
var wrapped = map[string][]string{"r": {"bin/R", "bin/Rscript"}, "dotnet": {"dotnet"},
	"rust": {"bin/cargo", "bin/cargo-clippy", "bin/cargo-fmt", "bin/clippy-driver", "bin/rust-analyzer", "bin/rustc", "bin/rustdoc", "bin/rustfmt"}}

// MiseData is where mise keeps its links and shims, shared by every user.
const MiseData = "/opt/iglu/mise"

// miseEnv is mise's environment, for the agent and every shell: shared
// links and shims, and never a download of its own: versions come from
// the runtime store alone.
var miseEnv = []string{"MISE_DATA_DIR=" + MiseData, "MISE_AUTO_INSTALL=0", "MISE_OFFLINE=1"}

// miseTools are the languages and tools mise 2026.12 switches between from
// a linked folder, with working shims (checked on the shipped version,
// D-421). The others (R, .NET, Quarto, the database CLIs) are not in its
// registry or need a download to find their programs; their default goes
// on PATH through Profile instead.
var miseTools = []string{"python", "node", "java", "go", "uv", "ruff", "prettier", "pre-commit"}

// maxArtifact matches the import's cap (internal/runtimes).
const maxArtifact = 2 << 30

// DefaultRuntimes installs into /opt/iglu/runtimes and downloads from iglu
// (the internal listener's URL) with the agent token kept in state.
func DefaultRuntimes(iglu, state string, hc *http.Client) Runtimes {
	return Runtimes{
		Root: "/opt/iglu/runtimes", MiseConfig: "/etc/mise/config.toml", Profile: "/etc/profile.d/iglu-runtimes.sh",
		Kernels: "/usr/local/share/jupyter/kernels", ProxyEnv: "/etc/iglu/proxy.env", Pins: "/etc/iglu/pins", WorkDir: "/home/dev/work",
		RProfile: rProfile, RAddin: "/opt/iglu/clients/igluaddin.tar.gz",
		Fetch: Fetch(iglu+"/internal/runtimes/", state, hc),
		Run: func(ctx context.Context, dir string, argv []string, env ...string) ([]byte, error) {
			cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // argv is one of the fixed commands in this file
			cmd.Dir = dir
			cmd.Env = append(append([]string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "HOME=/root"}, miseEnv...), env...)
			return cmd.CombinedOutput()
		},
	}
}

// Fetch downloads what Iglu's internal listener has under url by its SHA-256,
// with the agent's token.
func Fetch(url, state string, hc *http.Client) func(ctx context.Context, sum string) (io.ReadCloser, error) {
	return func(ctx context.Context, sum string) (io.ReadCloser, error) {
		token, err := os.ReadFile(filepath.Join(state, "token")) //nolint:gosec // the agent's own state folder
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+sum, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		resp, err := hc.Do(req)
		if err != nil {
			return nil, fmt.Errorf("Iglu cannot be reached: %w", err) //nolint:staticcheck // a name
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("Iglu answered %s to a download", resp.Status) //nolint:staticcheck // a name
		}
		return resp.Body, nil
	}
}

var (
	langPattern    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	versionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]{0,63}$`)
	sumPattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// marker names the artifact a version folder was unpacked from.
const marker = ".iglu-sha256"

func (s *Server) applyRuntimes(w http.ResponseWriter, r *http.Request) {
	var req agentapi.RuntimesRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	got, err := s.Runtimes.apply(r.Context(), req)
	if err == nil {
		got.Overridden = s.Git.overrides(r.Context(), req.Overrides)
	}
	var bad badRequest
	if errors.As(err, &bad) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		slog.Error("installing runtimes failed", "event", "agent.runtimes_failed", "error", err.Error())
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(got)
}

type badRequest struct{ error }

func (rt Runtimes) apply(ctx context.Context, req agentapi.RuntimesRequest) (agentapi.RuntimesApplied, error) {
	got := agentapi.RuntimesApplied{Installed: []string{}, Present: []string{}, Removed: []string{}}
	seen := map[string]bool{}
	for _, v := range req.Runtimes {
		if !langPattern.MatchString(v.Lang) || !versionPattern.MatchString(v.Version) || !sumPattern.MatchString(v.SHA256) {
			return got, badRequest{fmt.Errorf("%q %q is not a runtime with a SHA-256", v.Lang, v.Version)}
		}
		seen[v.Lang+"@"+v.Version] = true
	}
	for lang, version := range req.Defaults {
		if !seen[lang+"@"+version] {
			return got, badRequest{fmt.Errorf("the default %s %s is not among the runtimes", lang, version)}
		}
	}
	for _, o := range req.Overrides {
		if !agentapi.ValidDir(o.Dir) || !seen[o.Lang+"@"+o.Version] || !versionPattern.MatchString(o.Pinned) {
			return got, badRequest{fmt.Errorf("the override of %s in %q is not a folder and an installed version", o.Lang, o.Dir)}
		}
	}
	for _, o := range req.Selected {
		if _, ok := wrapped[o.Lang]; !ok || !agentapi.ValidDir(o.Dir) || !seen[o.Lang+"@"+o.Version] || (o.Pinned != "" && !versionPattern.MatchString(o.Pinned)) {
			return got, badRequest{fmt.Errorf("the selection of %s in %q is not a folder and an installed R, .NET or Rust version", o.Lang, o.Dir)}
		}
	}
	for _, v := range req.Remove {
		if !langPattern.MatchString(v.Lang) || !versionPattern.MatchString(v.Version) || seen[v.Lang+"@"+v.Version] {
			return got, badRequest{fmt.Errorf("%q %q is not a runtime to remove", v.Lang, v.Version)}
		}
	}
	for _, v := range req.Runtimes {
		dest := filepath.Join(rt.Root, v.Lang, v.Version)
		name := v.Lang + "@" + v.Version
		if have, _ := os.ReadFile(filepath.Join(dest, marker)); strings.TrimSpace(string(have)) == v.SHA256 { //nolint:gosec // under Root, from checked names
			got.Present = append(got.Present, name)
			continue
		}
		if err := rt.install(ctx, v, dest); err != nil {
			return got, fmt.Errorf("%s %s: %w", v.Lang, v.Version, err)
		}
		got.Installed = append(got.Installed, name)
	}
	for _, v := range req.Remove {
		if err := rt.remove(ctx, v); err != nil {
			return got, fmt.Errorf("%s %s: %w", v.Lang, v.Version, err)
		}
		got.Removed = append(got.Removed, v.Lang+"@"+v.Version)
	}
	if err := rt.switcher(ctx, req); err != nil {
		return got, err
	}
	if err := rt.select_(req); err != nil {
		return got, err
	}
	got.Kernels, got.NoKernel = rt.kernels(ctx, req.Runtimes)
	rt.addin(ctx, req.Runtimes, false)
	return got, nil
}

// remove takes a version out: its mise link (mise 2026.12 uninstall drops
// a linked version's link and leaves the folder, D-425), its folder and its
// Jupyter kernel. The switcher's reshim then drops its shims. A version not
// there is no error.
func (rt Runtimes) remove(ctx context.Context, v agentapi.Runtime) error {
	if slices.Contains(miseTools, v.Lang) {
		if out, err := rt.Run(ctx, "/", []string{"mise", "uninstall", v.Lang + "@" + v.Version}); err != nil {
			return fmt.Errorf("mise uninstall failed: %w: %s", err, tail(out))
		}
	}
	dest := filepath.Join(rt.Root, v.Lang, v.Version)
	if _, err := remove(filepath.Join(dest, marker)); err != nil { // a folder without it is no version
		return err
	}
	if err := rt.clear(ctx, dest); err != nil {
		if rt.Program == "" {
			return err
		}
		slog.WarnContext(ctx, "a program still uses a language version that was removed; it goes when the agent starts again", "folder", dest, "error", err.Error())
	}
	return os.RemoveAll(filepath.Join(rt.Kernels, v.Lang+"-"+v.Version))
}

// clear removes a version's folder, with what R's installer for Windows noted of it.
func (rt Runtimes) clear(ctx context.Context, dest string) error {
	uninstaller := filepath.Join(dest, "unins000.exe")
	if _, err := os.Stat(uninstaller); rt.Program != "" && err == nil {
		if out, err := rt.Run(ctx, "/", append([]string{uninstaller}, silently...)); err != nil {
			slog.WarnContext(ctx, "R's uninstaller failed", "folder", dest, "error", err.Error(), "output", tail(out))
		}
	}
	return rt.patiently(func() error { return os.RemoveAll(dest) })
}

// silently has the installers for Windows made with Inno Setup ask nothing.
// Source: https://jrsoftware.org/ishelp/topic_setupcmdline.htm
var silently = []string{"/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART"}

// patiently does something to files that a scanner may be looking at, which Windows
// refuses for that moment.
func (rt Runtimes) patiently(do func() error) error {
	err := do()
	for i := 0; err != nil && rt.Program != "" && i < 20; i++ {
		time.Sleep(250 * time.Millisecond)
		err = do()
	}
	return err
}

// Sweep removes what no version is: folders that a program still used when their
// version went, and what an install left that was cut short. Nothing else may
// install meanwhile.
func (rt Runtimes) Sweep(ctx context.Context) {
	if rt.Root == "" {
		return
	}
	folders, _ := filepath.Glob(filepath.Join(rt.Root, "[a-z]*", "*")) // the pattern is fixed
	for _, dest := range folders {
		if _, err := os.Stat(filepath.Join(dest, marker)); err == nil {
			continue
		}
		if err := rt.clear(ctx, dest); err != nil {
			slog.WarnContext(ctx, "what a language version left was not removed", "folder", dest, "error", err.Error())
		}
	}
}

// install downloads one artifact, checks its SHA-256, unpacks it beside the
// version folder and moves it into place, so a failure leaves nothing half
// installed.
func (rt Runtimes) install(ctx context.Context, v agentapi.Runtime, dest string) error {
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0o755); err != nil { //nolint:gosec // runtimes are for every user of the igloo
		return err
	}
	file, err := rt.download(ctx, parent, v.SHA256)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file) }()
	if rt.Program != "" && v.Lang == "r" {
		return rt.installR(ctx, file, v, dest)
	}
	unpack, err := os.MkdirTemp(parent, ".unpack-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(unpack) }()
	if out, err := rt.Run(ctx, unpack, []string{"tar", "-xf", file, "--no-same-owner"}); err != nil {
		return fmt.Errorf("the artifact cannot be unpacked: %w: %s", err, tail(out))
	}
	content, err := single(unpack)
	if err != nil {
		return err
	}
	if v.Lang == "rust" {
		// Rust's tarball is an installer (its install.sh, D-421).
		staged := filepath.Join(unpack, ".installed")
		argv := []string{"sh", "install.sh", "--prefix=" + filepath.ToSlash(staged), "--without=rust-docs,rust-docs-json-preview", "--disable-ldconfig"}
		if out, err := rt.Run(ctx, content, argv); err != nil {
			return fmt.Errorf("the Rust installer failed: %w: %s", err, tail(out))
		}
		content = staged
	}
	if rt.Program != "" && v.Lang == "python" {
		argv := []string{filepath.Join(content, "python.exe"), "-I", "-c", pipScripts, filepath.Join(dest, "python.exe"), filepath.Join(content, "Scripts")}
		if out, err := rt.Run(ctx, "/", argv); err != nil {
			return fmt.Errorf("pip cannot be set up: %w: %s", err, tail(out))
		}
	}
	if err := os.Chmod(content, 0o755); err != nil { //nolint:gosec // as above
		return err
	}
	if err := os.WriteFile(filepath.Join(content, marker), []byte(v.SHA256+"\n"), 0o644); err != nil { //nolint:gosec // as above
		return err
	}
	if err := rt.clear(ctx, dest); err != nil {
		return err
	}
	return rt.patiently(func() error { return os.Rename(content, dest) })
}

// pipScripts makes the programs pip and pip3 in the folder argv[2] for the Python
// argv[1]: its builds for Windows have the module alone.
const pipScripts = `import sys
from pip._vendor.distlib.scripts import ScriptMaker
make = ScriptMaker(None, sys.argv[2])
make.executable, make.variants = sys.argv[1], {"", "X"}
make.make("pip = pip._internal.cli.main:main")
`

// installR runs R's own installer for Windows, whose uninstaller remembers the
// folder. The marker comes last, so a folder that an installer left half done is
// no version.
// Source: https://cran.r-project.org/bin/windows/base/rw-FAQ.html#Can-I-customize-the-installation_003f
func (rt Runtimes) installR(ctx context.Context, file string, v agentapi.Runtime, dest string) error {
	setup := file + ".exe"
	if err := os.Rename(file, setup); err != nil {
		return err
	}
	defer func() { _ = os.Remove(setup) }()
	if err := rt.clear(ctx, dest); err != nil {
		return err
	}
	argv := slices.Concat([]string{setup}, silently, []string{"/TASKS=", "/COMPONENTS=main,x64,translations", "/DIR=" + dest})
	if out, err := rt.Run(ctx, "/", argv); err != nil {
		return errors.Join(fmt.Errorf("the installer failed: %w: %s", err, tail(out)), rt.clear(ctx, dest))
	}
	return os.WriteFile(filepath.Join(dest, marker), []byte(v.SHA256+"\n"), 0o644) //nolint:gosec // as in install
}

// download keeps the artifact in a temporary file under dir if its SHA-256
// is want, and returns the file's path.
func (rt Runtimes) download(ctx context.Context, dir, want string) (string, error) {
	body, err := rt.Fetch(ctx, want)
	if err != nil {
		return "", err
	}
	defer func() { _ = body.Close() }()
	f, err := os.CreateTemp(dir, ".download-")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, maxArtifact+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
	case n > maxArtifact:
		err = errors.New("the artifact is larger than 2 GB")
	case hex.EncodeToString(h.Sum(nil)) != want:
		err = errors.New("the artifact's SHA-256 is not the one Iglu named")
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// single is the folder an archive unpacked into: its one top folder, when
// it has exactly one (most builds), or dir itself (.NET).
func single(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	if len(entries) == 1 && entries[0].IsDir() {
		return filepath.Join(dir, entries[0].Name()), nil
	}
	if len(entries) == 0 {
		return "", errors.New("the artifact is empty")
	}
	return dir, nil
}

// switcher links every version into mise, names the defaults in mise's
// system config, and writes the profile that puts the shims, and the
// defaults mise does not manage, on PATH.
func (rt Runtimes) switcher(ctx context.Context, req agentapi.RuntimesRequest) error {
	for _, v := range req.Runtimes {
		if !slices.Contains(miseTools, v.Lang) {
			continue
		}
		argv := []string{"mise", "link", "--force", v.Lang + "@" + v.Version, filepath.Join(rt.Root, v.Lang, v.Version)}
		if out, err := rt.Run(ctx, "/", argv); err != nil {
			return fmt.Errorf("mise link %s@%s failed: %w: %s", v.Lang, v.Version, err, tail(out))
		}
	}
	langs := make([]string, 0, len(req.Defaults))
	for lang := range req.Defaults {
		langs = append(langs, lang)
	}
	slices.Sort(langs)
	// Repositories' own version files count too (off by default in mise).
	tools := "# Written by the Iglu agent (spec §12.22): the default versions.\n[settings]\nidiomatic_version_file_enable_tools = [\"python\", \"node\", \"java\", \"go\"]\n\n[tools]\n"
	profile := "# Written by the Iglu agent (spec §12.22).\n"
	for _, e := range miseEnv {
		profile += "export " + e + "\n"
	}
	var path []string
	for _, lang := range langs {
		version, dir := req.Defaults[lang], filepath.Join(rt.Root, lang, req.Defaults[lang])
		if slices.Contains(miseTools, lang) {
			tools += strconv.Quote(lang) + " = " + strconv.Quote(version) + "\n"
			continue
		}
		path = append(path, filepath.Join(dir, "bin"))
		if lang == "r" {
			profile += "export R_PROFILE=" + rt.RProfile + "\n" // the firm's CRAN mirror
		}
		if lang == "dotnet" {
			profile += "export DOTNET_ROOT=" + dir + "\n"
			path[len(path)-1] = dir // the dotnet program is at the top of the SDK
		}
	}
	path = append([]string{filepath.Join(rt.Root, ".wrappers")}, path...)
	path = append(path, MiseData+"/shims")
	profile += "case \":$PATH:\" in *\":" + MiseData + "/shims:\"*) ;; *) PATH=\"" + strings.Join(path, ":") + ":$PATH\" ;; esac\nexport PATH\n"
	profile += pinWarning
	files := map[string]string{rt.MiseConfig: tools}
	if rt.Profile != "" { // the template of a Windows igloo has it all in the machine's variables
		files[rt.Profile] = profile
	}
	for file, text := range files {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil { //nolint:gosec // read by every user's shell
			return err
		}
		if err := writeReplace(file, text); err != nil {
			return err
		}
	}
	if out, err := rt.Run(ctx, "/", []string{"mise", "reshim"}); err != nil {
		return fmt.Errorf("mise reshim failed: %w: %s", err, tail(out))
	}
	return nil
}

// overrideScript writes a repository's .mise.local.toml ($2) in folder $1,
// unless the person wrote one of their own, and keeps it out of git. It
// runs as the dev user, so a link in the repository reaches only their files.
const overrideScript = `cd -- "$1" || exit 1
if [ -e .mise.local.toml ] && ! grep -q '^# Written by Iglu' .mise.local.toml; then exit 3; fi
printf '%s' "$2" > .mise.local.toml.iglu && mv -f .mise.local.toml.iglu .mise.local.toml || exit 1
if [ -d .git ]; then mkdir -p .git/info && { grep -qxF /.mise.local.toml .git/info/exclude 2>/dev/null || echo /.mise.local.toml >> .git/info/exclude; }; fi`

// overrides makes each repository use the allowed version in place of the
// one it pins (spec §12.22), and returns the folder/lang of each done. One
// that cannot be written, such as the person's own .mise.local.toml, is
// logged and left alone.
func (g Git) overrides(ctx context.Context, list []agentapi.Override) []string {
	done := []string{}
	if g.Run == nil {
		return done
	}
	byDir := map[string][]agentapi.Override{}
	var dirs []string
	for _, o := range list {
		if byDir[o.Dir] == nil {
			dirs = append(dirs, o.Dir)
		}
		byDir[o.Dir] = append(byDir[o.Dir], o)
	}
	for _, dir := range dirs {
		text := "# Written by Iglu (spec §12.22): this repository pins versions your firm's policy\n# does not allow, so the nearest allowed ones are used instead.\n"
		for _, o := range byDir[dir] {
			text += "# " + o.Lang + " " + o.Pinned + " is pinned; " + o.Version + " is used.\n"
		}
		text += "[tools]\n"
		for _, o := range byDir[dir] {
			text += strconv.Quote(o.Lang) + " = " + strconv.Quote(o.Version) + "\n"
		}
		env := []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
		if out, err := g.Run(ctx, []string{"sh", "-c", overrideScript, "sh", filepath.ToSlash(filepath.Join(g.WorkDir, dir)), text}, env, nil); err != nil {
			slog.WarnContext(ctx, "a repository's version override was not written", "event", "agent.override_skipped", "dir", dir, "error", err.Error(), "output", tail(out))
			continue
		}
		for _, o := range byDir[dir] {
			done = append(done, dir+"/"+o.Lang)
		}
	}
	return done
}

// select_ records the R, .NET and Rust versions repositories use and writes the
// wrappers that run them: Root/.wrappers/<program>, first on PATH, runs the
// version Pins/<repository>/<lang> names when the current folder is in that
// repository, else the default (or the newest installed), and says so when
// it is a fallback.
func (rt Runtimes) select_(req agentapi.RuntimesRequest) error {
	byDir := map[string][]agentapi.Override{}
	for _, o := range req.Selected {
		byDir[o.Dir] = append(byDir[o.Dir], o)
	}
	for dir, list := range byDir {
		folder := filepath.Join(rt.Pins, dir)
		if err := os.RemoveAll(folder); err != nil {
			return err
		}
		if err := os.MkdirAll(folder, 0o755); err != nil { //nolint:gosec // read by every user's wrapper
			return err
		}
		for _, o := range list {
			if err := writeReplace(filepath.Join(folder, o.Lang), o.Version+"\n"+o.Pinned+"\n"); err != nil {
				return err
			}
		}
	}
	wrappers := filepath.Join(rt.Root, ".wrappers")
	if err := os.MkdirAll(wrappers, 0o755); err != nil { //nolint:gosec // on every user's PATH
		return err
	}
	for lang, programs := range wrapped {
		def := req.Defaults[lang]
		if def == "" {
			for _, v := range req.Runtimes {
				if v.Lang == lang && (def == "" || versionLess(def, v.Version)) {
					def = v.Version
				}
			}
		}
		if rt.Program != "" {
			if err := rt.links(wrappers, lang, def); err != nil {
				return err
			}
			continue
		}
		for _, program := range programs {
			path := filepath.Join(wrappers, filepath.Base(program))
			if def == "" {
				if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
				continue
			}
			if err := writeReplace(path, wrapper(rt, lang, program, def)); err != nil {
				return err
			}
			if err := os.Chmod(path, 0o755); err != nil { //nolint:gosec // a program for every user
				return err
			}
		}
	}
	return nil
}

// links makes a language's wrappers in a Windows igloo, where a script cannot stand in
// for a program: each is the agent's own program under another name, which finds
// the default version beside it. None for def "".
func (rt Runtimes) links(wrappers, lang, def string) error {
	beside := filepath.Join(wrappers, lang+defaultVersion)
	if def == "" {
		if _, err := remove(beside); err != nil {
			return err
		}
	} else if _, err := replace(beside, []byte(def), 0o644); err != nil {
		return err
	}
	agent, err := os.Stat(rt.Program)
	if err != nil {
		return err
	}
	for _, program := range wrapped[lang] {
		link := filepath.Join(wrappers, filepath.Base(program)+".exe")
		if is, err := os.Stat(link); def != "" && err == nil && os.SameFile(is, agent) {
			continue
		}
		if _, err := remove(link); err != nil {
			continue // it runs, and does as well as a new one
		}
		if def == "" {
			continue
		}
		if err := os.Link(rt.Program, link); err != nil {
			return err
		}
	}
	return nil
}

const defaultVersion = ".default"

// behind is the program that a link made by links stands for when it is started in the
// folder cwd: the same as wrapper's script does. env goes before what the program gets.
func (rt Runtimes) behind(link, cwd string) (program string, env map[string]string, warning string, _ error) {
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(link)), ".exe") // cmd.exe starts R.EXE
	for lang, programs := range wrapped {
		i := slices.IndexFunc(programs, func(p string) bool { return strings.EqualFold(filepath.Base(p), name) })
		if i < 0 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(filepath.Dir(link), lang+defaultVersion)) //nolint:gosec // the agent's own file
		if err != nil {
			return "", nil, "", fmt.Errorf("this igloo has no %s", lang)
		}
		version := string(raw)
		if rel, err := filepath.Rel(rt.WorkDir, cwd); err == nil && filepath.IsLocal(rel) {
			dir, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
			raw, err := os.ReadFile(filepath.Join(rt.Pins, dir, lang)) //nolint:gosec // as above
			if f := strings.Split(string(raw), "\n"); err == nil && len(f) > 1 {
				if _, err := os.Stat(rt.at(lang, f[0], programs[i])); err == nil {
					version = f[0]
				}
				if f[1] != "" {
					warning = fmt.Sprintf("Iglu: %s pins %s %s, which your firm's policy does not allow; %s is used.", dir, lang, f[1], version)
				}
			}
		}
		switch folder := filepath.Join(rt.Root, lang, version); lang {
		case "dotnet":
			env = map[string]string{"DOTNET_ROOT": folder}
		case "rust": // as in wrapper
			env = map[string]string{"PATH": filepath.Join(folder, "bin") + string(filepath.ListSeparator) + os.Getenv("PATH")}
		}
		return rt.at(lang, version, programs[i]), env, warning, nil
	}
	return "", nil, "", fmt.Errorf("%s is no program of a language", name)
}

// at is where a version has a program, such as bin/R.
func (rt Runtimes) at(lang, version, program string) string {
	if rt.Program != "" {
		program += ".exe"
	}
	return filepath.Join(rt.Root, lang, version, program)
}

// versionLess orders versions by their dotted parts, numbers as numbers.
func versionLess(a, b string) bool {
	pa, pb := strings.FieldsFunc(a, func(r rune) bool { return r == '.' || r == '-' }), strings.FieldsFunc(b, func(r rune) bool { return r == '.' || r == '-' })
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		switch {
		case ea == nil && eb == nil && na != nb:
			return na < nb
		case (ea != nil || eb != nil) && pa[i] != pb[i]:
			return pa[i] < pb[i]
		}
	}
	return len(pa) < len(pb)
}

// wrapper is the script that runs program of lang: the version the current
// repository selected, else def. The folder names come from checked
// names (agentapi.ValidDir, versionPattern), so the script holds no shell
// metacharacters from a request.
func wrapper(rt Runtimes, lang, program, def string) string {
	run := `exec "` + rt.Root + `/` + lang + `/$v/` + program + `" "$@"`
	if lang == "dotnet" {
		run = `DOTNET_ROOT="` + rt.Root + `/dotnet/$v"; export DOTNET_ROOT; exec "$DOTNET_ROOT/dotnet" "$@"`
	}
	if lang == "rust" { // cargo builds a dependency in its folder, which selects nothing, with the rustc on PATH
		run = `PATH="` + rt.Root + `/rust/$v/bin:$PATH"; export PATH; ` + run
	}
	return `#!/bin/sh
# Written by the Iglu agent (spec §12.22): runs the ` + lang + ` version this repository
# uses, else the igloo's default.
v=` + def + `
case "$PWD/" in
` + rt.WorkDir + `/*/*)
	d=${PWD#` + rt.WorkDir + `/}; d=${d%%/*}
	if [ -r "` + rt.Pins + `/$d/` + lang + `" ]; then
		{ read -r picked; read -r pinned; } <"` + rt.Pins + `/$d/` + lang + `"
		if [ -n "$picked" ] && [ -d "` + rt.Root + `/` + lang + `/$picked" ]; then v=$picked; fi
		if [ -n "$pinned" ]; then echo "Iglu: $d pins ` + lang + ` $pinned, which your firm's policy does not allow; $v is used." >&2; fi
	fi
	;;
esac
` + run + `
`
}

// pinWarning is the part of the profile that warns, once per repository in
// each interactive bash, when Iglu points a repository at an allowed version
// in place of the one it pins: it reads the comments of the .mise.local.toml
// Git.overrides wrote (spec §12.22, "a warning in the terminal").
const pinWarning = `if [ -n "${BASH_VERSION:-}" ] && [ -n "${PS1:-}" ]; then
  __iglu_pins() {
    local d=$PWD first
    while [ -n "$d" ] && [ "$d" != / ]; do
      if [ -f "$d/.mise.local.toml" ] && [ ! -L "$d/.mise.local.toml" ]; then
        case " ${__IGLU_PINS_TOLD:-} " in *" $d "*) return ;; esac
        if IFS= read -r first <"$d/.mise.local.toml" && [ "${first#\# Written by Iglu}" != "$first" ]; then
          __IGLU_PINS_TOLD="${__IGLU_PINS_TOLD:-} $d"
          sed -n 's/^# \(.* is pinned; .* is used\.\)$/Iglu: \1/p' "$d/.mise.local.toml" >&2
          printf '%s\n' "Iglu: your firm's policy does not allow the pinned version. To ask for it, request access to Language versions in the igloo's Edit settings." >&2
        fi
        return
      fi
      d=${d%/*}
    done
  }
  case ";${PROMPT_COMMAND:-};" in *";__iglu_pins;"*) ;; *) PROMPT_COMMAND="__iglu_pins${PROMPT_COMMAND:+;$PROMPT_COMMAND}" ;; esac
fi
`

// rProfile is where the firm's package profiles name R's CRAN mirror
// (internal/packages); the store's R builds read it through R_PROFILE.
const rProfile = "/usr/lib/R/etc/Rprofile.site"

// kernels registers a Jupyter kernel for each Python and R version (spec
// §12.22), adding ipykernel or IRkernel to the version first if it lacks
// it, through the firm's registries and the egress proxy. A version whose
// package cannot be added gets no kernel and is reported, not failed: the
// language itself works.
func (rt Runtimes) kernels(ctx context.Context, versions []agentapi.Runtime) (made, missing []string) {
	made, missing = []string{}, []string{}
	env := append(readEnv(rt.ProxyEnv), "R_PROFILE="+rt.RProfile, "PIP_DISABLE_PIP_VERSION_CHECK=1")
	for _, v := range versions {
		var check, add, argv []string
		var spec map[string]any
		switch v.Lang {
		case "python":
			py := rt.at(v.Lang, v.Version, "bin/python3")
			if rt.Program != "" {
				py = rt.at(v.Lang, v.Version, "python")
			}
			check, add = []string{py, "-c", "import ipykernel"}, []string{py, "-m", "pip", "install", "--quiet", "ipykernel"}
			argv = []string{py, "-m", "ipykernel_launcher", "-f", "{connection_file}"}
			spec = map[string]any{"display_name": "Python " + v.Version, "language": "python"}
		case "r":
			r := rt.at(v.Lang, v.Version, "bin/R")
			check = []string{r, "--no-echo", "-e", `quit(status = !requireNamespace("IRkernel", quietly = TRUE))`}
			// R only warns when a package cannot be had, and does not look for what an installed one lacks.
			add = []string{r, "--no-echo", "-e", `need = c("IRkernel", unlist(tools::package_dependencies("IRkernel", recursive = TRUE))); for (try in 1:2) install.packages(setdiff(need, rownames(installed.packages())), lib = .Library); ` + check[3]}
			argv = []string{r, "--no-echo", "-e", "IRkernel::main()", "--args", "{connection_file}"}
			spec = map[string]any{"display_name": "R " + v.Version, "language": "R", "env": map[string]string{"R_PROFILE": rt.RProfile}}
		default:
			continue
		}
		name := v.Lang + "@" + v.Version
		if _, err := rt.Run(ctx, "/", check, env...); err != nil {
			if out, err := rt.Run(ctx, "/", add, env...); err != nil {
				slog.WarnContext(ctx, "a kernel package could not be added", "event", "agent.kernel_missing", "runtime", name, "error", err.Error(), "output", tail(out))
				missing = append(missing, name)
				continue
			}
		}
		spec["argv"] = argv
		raw, _ := json.MarshalIndent(spec, "", "  ") // strings and a map of them always marshal
		kernel := filepath.Join(rt.Kernels, v.Lang+"-"+v.Version)
		if err := os.MkdirAll(kernel, 0o755); err != nil { //nolint:gosec // read by every user's Jupyter
			missing = append(missing, name)
			continue
		}
		if err := writeReplace(filepath.Join(kernel, "kernel.json"), string(raw)+"\n"); err != nil {
			missing = append(missing, name)
			continue
		}
		made = append(made, name)
	}
	return made, missing
}

// addin installs the RStudio addin into each R version that lacks it, or into all
// after a new one came, with its two CRAN dependencies through the firm's registries. RStudio picks
// whichever R the repository selects, so every version needs it. A failure
// is logged, not reported: R and RStudio work without the addin.
func (rt Runtimes) addin(ctx context.Context, versions []agentapi.Runtime, again bool) {
	if _, err := os.Stat(rt.RAddin); err != nil {
		return
	}
	env := append(readEnv(rt.ProxyEnv), "R_PROFILE="+rt.RProfile)
	install := fmt.Sprintf(`install.packages(setdiff(c("jsonlite", "rstudioapi"), rownames(installed.packages())), lib = .Library); install.packages(%s, repos = NULL, type = "source", lib = .Library)`, strconv.Quote(rt.RAddin))
	for _, v := range versions {
		if v.Lang != "r" {
			continue
		}
		r := filepath.Join(rt.Root, v.Lang, v.Version, "bin", "R")
		if _, err := rt.Run(ctx, "/", []string{r, "--no-echo", "-e", `quit(status = !requireNamespace("igluaddin", quietly = TRUE))`}, env...); err == nil && !again {
			continue
		}
		if out, err := rt.Run(ctx, "/", []string{r, "--no-echo", "-e", install}, env...); err != nil {
			slog.WarnContext(ctx, "the RStudio addin could not be added", "event", "agent.addin_missing", "runtime", "r@"+v.Version, "error", err.Error(), "output", tail(out))
		}
	}
}

// readEnv reads KEY=value lines; a missing file is no variables.
func readEnv(file string) []string {
	raw, err := os.ReadFile(file) //nolint:gosec // the agent's own proxy file
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		if k, _, ok := strings.Cut(line, "="); ok && k != "" && !strings.HasPrefix(k, "#") {
			out = append(out, line)
		}
	}
	return out
}

// writeReplace replaces file with text, readable by everyone, atomically.
func writeReplace(file, text string) error {
	tmp, err := os.CreateTemp(filepath.Dir(file), ".iglu-")
	if err != nil {
		return err
	}
	_, err = tmp.WriteString(text)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644) //nolint:gosec // read by every user's shell
	}
	if err == nil {
		err = os.Rename(tmp.Name(), file)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
