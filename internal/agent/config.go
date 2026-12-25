package agent

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Files says where apply-config writes and how it restarts a service.
type Files struct {
	// CodeServerConfig is the file code-server's unit names in
	// CODE_SERVER_CONFIG.
	CodeServerConfig string
	// CodeServerUnit is that unit, restarted when its file changes.
	CodeServerUnit string
	// Sudoers is the dev user's sudoers drop-in, present only with sudo on.
	Sudoers string
	// ProxyEnv holds the proxy variables, for code-server's unit
	// (EnvironmentFile) and login shells; AptProxy is apt's, which sudo's
	// cleaned environment would otherwise lose.
	ProxyEnv, AptProxy string
	// Root prefixes the package files' paths (agentapi.PackagePaths) and
	// Debian's apt sources; "/" in an igloo, a scratch directory in tests.
	Root string
	// Restart restarts a systemd unit.
	Restart func(unit string) error
	// UpdateCAs rebuilds the system trust store after agentapi.CADir changed.
	UpdateCAs func() error
	// Home is the dev user's home folder, where locked package settings put
	// their empty user-level files.
	Home string
	// Immutable sets or clears a file's immutable flag; nil, or failing
	// where the file system or the container does not allow it, is fine.
	Immutable func(f *os.File, on bool) error
	// Tmpfs refuses a folder that is not in memory; the secrets file is
	// written only where it passes.
	Tmpfs func(dir string) error
	// Windows is set in a Windows igloo, whose package managers read other
	// files of the user's.
	Windows bool
}

// DefaultFiles are the paths in an Iglu template (docs/admin/proxmox.md).
func DefaultFiles(restart func(string) error) Files {
	return Files{
		CodeServerConfig: "/etc/iglu/code-server.yaml", CodeServerUnit: "code-server.service",
		Sudoers: "/etc/sudoers.d/iglu-dev", Restart: restart,
		ProxyEnv: "/etc/iglu/proxy.env", AptProxy: "/etc/apt/apt.conf.d/80iglu-proxy",
		Root: "/", Home: "/home/dev", Immutable: immutable, Tmpfs: onTmpfs,
		UpdateCAs: func() error {
			out, err := exec.Command("update-ca-certificates", "--fresh").CombinedOutput()
			if err != nil {
				return fmt.Errorf("update-ca-certificates: %w: %s", err, out)
			}
			return nil
		},
	}
}

// WindowsFiles are for a Windows igloo, where Windows.applyConfig writes the
// settings and only the lock is the same.
func WindowsFiles() Files {
	return Files{Home: agentapi.WindowsHome, Immutable: immutable, Windows: true}
}

// sudoersEntry gives the dev user root through sudo (features.sudo).
const sudoersEntry = "# Written by iglu-agent because sudo is on for this igloo.\ndev ALL=(ALL:ALL) NOPASSWD: ALL\n"

// codeServerConfig is code-server's config file for cfg. code-server turns
// each `key: true` into the flag `--key`, so a control that is off is left
// out. It listens on 8080 without its own sign-in: only Iglu's host can
// reach the port (the baseline firewall), and Iglu's proxy signs people in.
func codeServerConfig(cfg agentapi.Config) []byte {
	var b strings.Builder
	b.WriteString("# Written by iglu-agent from the igloo's settings; changes here are replaced.\n")
	b.WriteString("bind-addr: 0.0.0.0:8080\nauth: none\ndisable-telemetry: true\ndisable-update-check: true\n")
	if !cfg.FileDownloads {
		b.WriteString("disable-file-downloads: true\n")
	}
	if !cfg.FileUploads {
		b.WriteString("disable-file-uploads: true\n")
	}
	return []byte(b.String())
}

func (s *Server) applyConfig(w http.ResponseWriter, r *http.Request) {
	var cfg agentapi.Config
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)) // CA bundles are up to 64 KB each
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		http.Error(w, "the configuration cannot be read", http.StatusBadRequest)
		return
	}
	applied, err := s.Files.apply(cfg)
	if err == nil {
		err = s.setLock(cfg.PackagesLocked)
	}
	if err == nil {
		err = s.Commands.set(cfg.CommandAudit, cfg.CommandRedaction)
	}
	if err == nil && s.SSH != nil {
		err = s.SSH.apply(r.Context(), cfg)
	}
	if err != nil {
		slog.Error("the configuration was not applied", "error", err.Error())
		http.Error(w, "the configuration was not applied", http.StatusInternalServerError)
		return
	}
	slog.Info("configuration applied", "restarted", applied.Restarted)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(applied)
}

// apply writes what changed and restarts only the services whose files
// changed (spec §12.4).
func (f Files) apply(cfg agentapi.Config) (agentapi.Applied, error) {
	applied := agentapi.Applied{Restarted: []string{}}
	if !proxyURL.MatchString(cfg.Proxy) || !noProxyList.MatchString(cfg.NoProxy) {
		return applied, errors.New("the proxy settings are not a plain http URL and host list")
	}
	for _, p := range cfg.Packages {
		if p.Link != "" {
			if agentapi.PackageLinks[p.Path] != p.Link {
				return applied, fmt.Errorf("%s may not link to %s", p.Path, p.Link)
			}
		} else if agentapi.CAPath.MatchString(p.Path) {
			if !onlyCertificates(p.Content) {
				return applied, fmt.Errorf("%s is not a certificate", p.Path)
			}
		} else if agentapi.AptKeyPath.MatchString(p.Path) {
			if !agentapi.AptKey(p.Content) {
				return applied, fmt.Errorf("%s is not an apt signing key", p.Path)
			}
		} else if !slices.Contains(agentapi.PackagePaths, p.Path) {
			return applied, fmt.Errorf("%q is not a package manager's file", p.Path)
		}
	}
	if err := agentapi.CheckEnv(cfg.Env); err != nil {
		return applied, err
	}
	if err := f.repoEnv(cfg.Env); err != nil {
		return applied, err
	}
	var err error
	if cfg.Sudo {
		_, err = replace(f.Sudoers, []byte(sudoersEntry), 0o440)
	} else if err = os.Remove(f.Sudoers); errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return applied, err
	}
	// Restarted also when a later step failed: the next apply finds what was
	// written unchanged, and would leave code-server running with the old.
	changed, err := f.codeServer(cfg)
	if changed {
		if failed := f.Restart(f.CodeServerUnit); failed != nil {
			return applied, errors.Join(err, fmt.Errorf("%s did not restart: %w", f.CodeServerUnit, failed))
		}
		applied.Restarted = append(applied.Restarted, f.CodeServerUnit)
	}
	return applied, err
}

// codeServer writes what code-server and its terminals run with, and reports
// whether anything changed that code-server reads when it starts, also beside
// an error.
func (f Files) codeServer(cfg agentapi.Config) (bool, error) {
	changed, err := replace(f.CodeServerConfig, codeServerConfig(cfg), 0o644)
	if err != nil {
		return changed, err
	}
	envChanged, err := f.proxy(cfg)
	changed = changed || envChanged
	if err != nil {
		return changed, err
	}
	envChanged, err = f.packages(cfg)
	changed = changed || envChanged
	if err != nil {
		return changed, err
	}
	// code-server watches the file, so nothing restarts for it. The file is
	// in dev's own folders and the allowlist is advisory (spec §5.2), so what
	// dev made of them never stops the igloo.
	if err := f.machine(cfg); err != nil {
		slog.Warn("the editor's machine settings were not written", "error", err.Error())
	}
	return changed, nil
}

// repoProfile gives dev's new shells, and so their jobs, the variables of the
// igloo's repository (spec §11.1). Its name comes before Iglu's other files, so
// what those set wins.
const repoProfile = "/etc/profile.d/iglu-00-repo.sh"

func (f Files) repoEnv(env map[string]string) error {
	path := filepath.Join(f.Root, repoProfile)
	if len(env) == 0 {
		_, err := remove(path)
		return err
	}
	var b strings.Builder
	b.WriteString("# Written by iglu-agent from the repository's file; changes here are replaced.\n")
	b.WriteString("if [ \"$(id -un)\" = dev ]; then\n") // never root's shell: a variable can change what a program loads
	for _, k := range slices.Sorted(maps.Keys(env)) {
		fmt.Fprintf(&b, "  export %s='%s'\n", k, strings.ReplaceAll(env[k], "'", `'\''`))
	}
	b.WriteString("fi\n")
	_, err := replace(path, []byte(b.String()), 0o644)
	return err
}

// packageEnv is the package files' variables, which code-server's unit
// reads (docs/admin/proxmox.md).
const packageEnv = "/etc/iglu/packages.env"

// aptDefaults are Debian's own apt sources, and where they wait while off.
var aptDefaults = []string{"/etc/apt/sources.list", "/etc/apt/sources.list.d/debian.sources"}

const aptDefaultsOff = "/etc/iglu/apt-defaults-off"

// gradleInit writes the init script in dev's Gradle home, making the
// folders it needs as dev's, since Gradle keeps its caches there too, or
// removes it when none is sent. dev controls those folders, so both go
// through an os.Root on the home (#320).
func (f Files) gradleInit(content string, sent bool) (bool, error) {
	rel, _ := inHome(agentapi.GradleInit)
	if sent {
		if err := devDirs(f.Root, ".gradle", ".gradle/init.d"); err != nil {
			return false, err
		}
	}
	home, err := openHome(f.Root)
	if err != nil {
		return false, err
	}
	defer func() { _ = home.Close() }()
	if !sent {
		return removeIn(home, rel)
	}
	return replaceIn(home, rel, []byte(content), 0o644)
}

// packages writes the package files sent, removes those not sent, and
// turns Debian's apt sources off or back on (spec §9.3). It reports
// whether the variables code-server reads changed, also beside an error.
func (f Files) packages(cfg agentapi.Config) (bool, error) {
	envChanged := false
	for _, path := range agentapi.PackagePaths {
		i := slices.IndexFunc(cfg.Packages, func(p agentapi.PackageFile) bool { return p.Path == path })
		var changed bool
		var err error
		if path == agentapi.GradleInit {
			content := ""
			if i >= 0 {
				content = cfg.Packages[i].Content
			}
			// In dev's own folders, as the editor's machine settings are.
			if _, err := f.gradleInit(content, i >= 0); err != nil {
				slog.Warn("Gradle's init script was not written", "error", err.Error())
			}
		} else if i < 0 {
			changed, err = remove(filepath.Join(f.Root, path))
		} else if cfg.Packages[i].Link != "" {
			changed, err = link(filepath.Join(f.Root, path), cfg.Packages[i].Link)
		} else {
			changed, err = unlinked(filepath.Join(f.Root, path))
			if err == nil {
				var wrote bool
				wrote, err = replace(filepath.Join(f.Root, path), []byte(cfg.Packages[i].Content), 0o644)
				changed = changed || wrote
			}
		}
		if err != nil {
			return envChanged, err
		}
		envChanged = envChanged || (changed && path == packageEnv)
	}
	caChanged, err := f.certificates(cfg)
	if err != nil {
		return envChanged, err
	}
	envChanged = envChanged || caChanged
	if err := f.aptKeys(cfg); err != nil {
		return envChanged, err
	}
	for _, path := range aptDefaults {
		on, off := filepath.Join(f.Root, path), filepath.Join(f.Root, aptDefaultsOff, filepath.Base(path))
		from, to := off, on
		if cfg.AptDefaultsOff {
			from, to = on, off
		}
		if _, err := os.Stat(from); err != nil {
			continue // already where it should be, or never there
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil { //nolint:gosec // like /etc
			return envChanged, err
		}
		if err := os.Rename(from, to); err != nil {
			return envChanged, err
		}
	}
	return envChanged, nil
}

// certificates writes the CA certificates sent into agentapi.CADir, removes
// everything else there, and rebuilds the trust store if that changed
// anything. Tools read the store when they start, so a change counts as a
// change of code-server's environment.
func (f Files) certificates(cfg agentapi.Config) (bool, error) {
	dir := filepath.Join(f.Root, agentapi.CADir)
	sent := map[string]bool{}
	changed := false
	for _, p := range cfg.Packages {
		if !agentapi.CAPath.MatchString(p.Path) {
			continue
		}
		sent[filepath.Base(p.Path)] = true
		wrote, err := replace(filepath.Join(dir, filepath.Base(p.Path)), []byte(p.Content), 0o644)
		if err != nil {
			return false, err
		}
		changed = changed || wrote
	}
	there, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	for _, e := range there {
		if !sent[e.Name()] {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return false, err
			}
			changed = true
		}
	}
	if changed {
		if err := f.UpdateCAs(); err != nil {
			// A file nobody sent, so the next apply finds a change and tries again.
			return false, errors.Join(err, os.WriteFile(filepath.Join(dir, "retry"), nil, 0o600))
		}
	}
	return changed, nil
}

// aptKeys writes the apt signing keys sent and removes Iglu's other keys,
// leaving keys that packages installed alone. apt reads them when it runs,
// so nothing restarts.
func (f Files) aptKeys(cfg agentapi.Config) error {
	dir := filepath.Join(f.Root, agentapi.AptKeyDir)
	sent := map[string]bool{}
	for _, p := range cfg.Packages {
		if agentapi.AptKeyPath.MatchString(p.Path) {
			sent[filepath.Base(p.Path)] = true
			if _, err := replace(filepath.Join(dir, filepath.Base(p.Path)), []byte(p.Content), 0o644); err != nil {
				return err
			}
		}
	}
	there, err := filepath.Glob(filepath.Join(dir, "iglu-*.asc"))
	for _, path := range there {
		if !sent[filepath.Base(path)] {
			if _, err := remove(path); err != nil {
				return err
			}
		}
	}
	return err
}

// onlyCertificates says whether s is one or more PEM certificates and
// nothing else, so nothing but a certificate reaches the trust store.
func onlyCertificates(s string) bool {
	rest := []byte(s)
	n := 0
	for {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			return n > 0 && len(bytes.TrimSpace(rest)) == 0
		}
		if block.Type != "CERTIFICATE" {
			return false
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return false
		}
		n++
	}
}

// proxyURL and noProxyList keep the values to characters that cannot end a
// line or a quoted string in the files they are written to.
var (
	proxyURL    = regexp.MustCompile(`^(http://[A-Za-z0-9.\[\]:-]+)?$`)
	noProxyList = regexp.MustCompile(`^[A-Za-z0-9.\[\]:/*,-]*$`)
)

// proxy writes or, with no proxy, removes the proxy files, and reports
// whether the environment file changed.
func (f Files) proxy(cfg agentapi.Config) (bool, error) {
	if cfg.Proxy == "" {
		gone, err := remove(f.ProxyEnv)
		if err != nil {
			return false, err
		}
		_, err = remove(f.AptProxy)
		return gone, err
	}
	var env strings.Builder
	env.WriteString("# Written by iglu-agent: Iglu's egress proxy (spec §7.5). Changes here are replaced.\n")
	vars := proxyVars(cfg)
	for _, k := range proxyNames {
		fmt.Fprintf(&env, "%s=%s\n", k, vars[k])
	}
	changed, err := replace(f.ProxyEnv, []byte(env.String()), 0o644)
	if err != nil {
		return false, err
	}
	apt := fmt.Sprintf("// Written by iglu-agent: Iglu's egress proxy.\nAcquire::http::Proxy %q;\nAcquire::https::Proxy %q;\n", cfg.Proxy, cfg.Proxy)
	_, err = replace(f.AptProxy, []byte(apt), 0o644)
	return changed, err
}

// proxyNames are the variables that tools read the proxy from.
var proxyNames = []string{"http_proxy", "https_proxy", "HTTP_PROXY", "HTTPS_PROXY", "no_proxy", "NO_PROXY"}

// proxyVars are their values for cfg, none without a proxy.
func proxyVars(cfg agentapi.Config) map[string]string {
	out := map[string]string{}
	for _, k := range proxyNames {
		if cfg.Proxy != "" {
			out[k] = cfg.Proxy
			if strings.EqualFold(k, "no_proxy") {
				out[k] = cfg.NoProxy
			}
		}
	}
	return out
}

// proxyEnv is the proxy's variables for commands the agent runs itself.
func (s *Server) proxyEnv() []string {
	if s.Windows != nil {
		return s.Windows.proxyVars()
	}
	return s.Files.proxyEnv()
}

// proxyEnv is the variables the last apply-config wrote, for commands the
// agent runs itself: none when there is no proxy file.
func (f Files) proxyEnv() []string {
	b, err := os.ReadFile(f.ProxyEnv)
	if err != nil {
		return nil
	}
	var env []string
	for _, line := range strings.Split(string(b), "\n") {
		if strings.Contains(line, "=") && !strings.HasPrefix(line, "#") {
			env = append(env, line)
		}
	}
	return env
}

// remove deletes name and reports whether it was there.
// link makes name a symbolic link to target unless it already is one.
func link(name, target string) (bool, error) {
	if have, err := os.Readlink(name); err == nil && have == target {
		return false, nil
	}
	if _, err := remove(name); err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil { //nolint:gosec // a system config folder, readable like /etc
		return false, err
	}
	return true, os.Symlink(target, name)
}

// unlinked removes name if it is a symbolic link, so a file is written in
// its place rather than through it.
func unlinked(name string) (bool, error) {
	if info, err := os.Lstat(name); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return remove(name)
	}
	return false, nil
}

func remove(name string) (bool, error) {
	err := os.Remove(name) //nolint:gosec // the names are the agent's own
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// replace writes data to name unless it already holds exactly that, and
// reports whether it wrote.
func replace(name string, data []byte, mode os.FileMode) (bool, error) {
	have, err := os.ReadFile(name) //nolint:gosec // a fixed path from Files
	if err == nil && bytes.Equal(have, data) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil { //nolint:gosec // /etc/iglu is readable, like /etc
		return false, err
	}
	return true, writeMode(name, data, mode)
}
