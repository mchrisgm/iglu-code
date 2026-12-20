package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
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
	// Restart restarts a systemd unit.
	Restart func(unit string) error
}

// DefaultFiles are the paths in an Iglu template (docs/admin/proxmox.md).
func DefaultFiles(restart func(string) error) Files {
	return Files{
		CodeServerConfig: "/etc/iglu/code-server.yaml", CodeServerUnit: "code-server.service",
		Sudoers: "/etc/sudoers.d/iglu-dev", Restart: restart,
		ProxyEnv: "/etc/iglu/proxy.env", AptProxy: "/etc/apt/apt.conf.d/80iglu-proxy",
	}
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
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		http.Error(w, "the configuration cannot be read", http.StatusBadRequest)
		return
	}
	applied, err := s.Files.apply(cfg)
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
	changed, err := replace(f.CodeServerConfig, codeServerConfig(cfg), 0o644)
	if err != nil {
		return applied, err
	}
	envChanged, err := f.proxy(cfg)
	if err != nil {
		return applied, err
	}
	if changed || envChanged {
		if err := f.Restart(f.CodeServerUnit); err != nil {
			return applied, fmt.Errorf("%s did not restart: %w", f.CodeServerUnit, err)
		}
		applied.Restarted = append(applied.Restarted, f.CodeServerUnit)
	}
	if cfg.Sudo {
		_, err = replace(f.Sudoers, []byte(sudoersEntry), 0o440)
	} else if err = os.Remove(f.Sudoers); errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return applied, err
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
	for _, k := range []string{"http_proxy", "https_proxy", "HTTP_PROXY", "HTTPS_PROXY"} {
		fmt.Fprintf(&env, "%s=%s\n", k, cfg.Proxy)
	}
	for _, k := range []string{"no_proxy", "NO_PROXY"} {
		fmt.Fprintf(&env, "%s=%s\n", k, cfg.NoProxy)
	}
	changed, err := replace(f.ProxyEnv, []byte(env.String()), 0o644)
	if err != nil {
		return false, err
	}
	apt := fmt.Sprintf("// Written by iglu-agent: Iglu's egress proxy.\nAcquire::http::Proxy %q;\nAcquire::https::Proxy %q;\n", cfg.Proxy, cfg.Proxy)
	_, err = replace(f.AptProxy, []byte(apt), 0o644)
	return changed, err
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
func remove(name string) (bool, error) {
	err := os.Remove(name)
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
