package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// SSH runs OpenSSH for Iglu's gateway (spec §26.3), in a unit of its own that
// exists only while the igloo's sync.local_ide is on. It takes a key and
// nothing else, and for dev only; the keys it takes are the ones Iglu sends
// for one session each, never dev's own authorized_keys, and each works only
// from the address of the server that sent it. In Windows the agent is the server
// too (SSHServer).
type SSH struct {
	// Root prefixes the system paths; "/" in an igloo.
	Root string
	// State is where the igloo's host key is kept, with the agent's secrets. In
	// Windows it is a folder that the user may read, who runs the server.
	State string
	Now   func() time.Time
	// Machine is Windows itself, or nil.
	Machine Machine
	// Systemctl runs systemctl on iglu-sshd.service only.
	Systemctl func(ctx context.Context, args ...string) ([]byte, error)

	mu   sync.Mutex
	keys []sessionKey
}

type sessionKey struct {
	line    string
	expires time.Time
}

// DefaultSSH is the SSH server of an Iglu template.
func DefaultSSH(state string) *SSH {
	return &SSH{Root: "/", State: state, Now: time.Now,
		Systemctl: func(ctx context.Context, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, "systemctl", args...).CombinedOutput() //nolint:gosec // fixed verbs and one unit
		}}
}

const (
	sshUnit     = "iglu-sshd.service"
	sshdConfig  = "/etc/iglu/sshd_config"
	sshdBinary  = "/usr/sbin/sshd"
	sshKeysFile = "/run/iglu-ssh/authorized_keys"
	sshHostKey  = "ssh_host_ed25519_key"
	sshKeysName = "authorized_keys" // beside the host key, in Windows
	sshWinUnit  = "ssh"
)

func (s *SSH) keysFile() string {
	if s.Machine != nil {
		return filepath.Join(s.State, sshKeysName)
	}
	return filepath.Join(s.Root, sshKeysFile)
}

// sshdUnit runs beside Debian's own ssh.service, which the template turns
// off. sshd needs /run/sshd, which that service would have made.
const sshdUnit = `# Written by iglu-agent while a local editor may connect to this igloo.
[Unit]
Description=SSH server for Iglu's gateway
After=network-online.target

[Service]
RuntimeDirectory=sshd
RuntimeDirectoryMode=0755
RuntimeDirectoryPreserve=yes
ExecStart=/usr/sbin/sshd -D -f /etc/iglu/sshd_config
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
`

// config is sshd's whole configuration: nothing in /etc/ssh is read. PAM
// checks no password here; it opens the login session, and without it sshd
// refuses dev, whose password is locked. Forwarding is off because Iglu's
// gateway carries the ports itself, through the agent and hosting.ports. The
// proxy is set here because an editor starts its server without a login shell.
func (s *SSH) config(cfg agentapi.Config) string {
	out := fmt.Sprintf(`# Written by iglu-agent while a local editor may connect to this igloo.
Port %d
HostKey %s
AuthenticationMethods publickey
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin no
AllowUsers dev
AuthorizedKeysFile %s
PermitUserRC no
DisableForwarding yes
UsePAM yes
PrintMotd no
AcceptEnv LANG LC_*
Subsystem sftp internal-sftp
LoginGraceTime 20
`, agentapi.SSHPort, filepath.Join(s.State, sshHostKey), sshKeysFile)
	if cfg.Proxy != "" { // Files.apply has checked both values
		out += fmt.Sprintf("SetEnv http_proxy=%[1]s https_proxy=%[1]s HTTP_PROXY=%[1]s HTTPS_PROXY=%[1]s no_proxy=%[2]s NO_PROXY=%[2]s\n", cfg.Proxy, cfg.NoProxy)
	}
	return out
}

// errNoSSHD is a template built before the gateway existed.
var errNoSSHD = errors.New("this igloo's template has no SSH server")

// apply starts the server, or stops it and removes its files and keys.
func (s *SSH) apply(ctx context.Context, cfg agentapi.Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Machine != nil {
		return s.inWindows(cfg.SSH)
	}
	unit, config := filepath.Join(s.Root, unitDir, sshUnit), filepath.Join(s.Root, sshdConfig)
	if !cfg.SSH {
		s.keys = nil
		if _, err := os.Stat(unit); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if out, err := s.Systemctl(ctx, "disable", "--now", sshUnit); err != nil {
			return fmt.Errorf("systemctl disable %s: %w: %s", sshUnit, err, out)
		}
		return errors.Join(removeIfThere(filepath.Join(s.Root, sshKeysFile)), removeIfThere(config), removeIfThere(unit), s.reload(ctx))
	}
	if _, err := os.Stat(filepath.Join(s.Root, sshdBinary)); err != nil {
		// The igloo works without it, so this does not stop its start.
		slog.Warn("a local editor cannot connect", "event", "agent.no_sshd", "error", errNoSSHD.Error())
		return nil
	}
	if _, err := s.hostKey(); err != nil {
		return err
	}
	configChanged, err := replace(config, []byte(s.config(cfg)), 0o644)
	if err != nil {
		return err
	}
	unitChanged, err := replace(unit, []byte(sshdUnit), 0o644)
	if err != nil {
		return err
	}
	if unitChanged {
		if err := s.reload(ctx); err != nil {
			return err
		}
	}
	steps := [][]string{{"enable", "--now", sshUnit}}
	if configChanged {
		steps = [][]string{{"enable", sshUnit}, {"restart", sshUnit}}
	}
	for _, args := range steps {
		if out, err := s.Systemctl(ctx, args...); err != nil {
			return fmt.Errorf("systemctl %s: %w: %s", args[0], err, out)
		}
	}
	return nil
}

// inWindows is apply in a Windows igloo. The server runs once the user is signed in
// (Windows.ssh), if there is a host key.
func (s *SSH) inWindows(on bool) error {
	if on {
		_, err := s.hostKey()
		return err
	}
	s.keys = nil
	return errors.Join(s.Machine.StopUnit(sshWinUnit), removeIfThere(s.keysFile()), removeIfThere(filepath.Join(s.State, sshHostKey)))
}

func (s *SSH) reload(ctx context.Context) error {
	if out, err := s.Systemctl(ctx, "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w: %s", err, out)
	}
	return nil
}

func removeIfThere(name string) error {
	_, err := remove(name)
	return err
}

// hostKey is this igloo's host key, made on first use.
func (s *SSH) hostKey() (ssh.PublicKey, error) {
	name := filepath.Join(s.State, sshHostKey)
	raw, err := os.ReadFile(name) //nolint:gosec // the agent's own state directory
	if errors.Is(err, os.ErrNotExist) {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		block, err := ssh.MarshalPrivateKey(key, "")
		if err != nil {
			return nil, err
		}
		raw = pem.EncodeToMemory(block)
		if _, err := replace(name, raw, 0o600); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read: %w", name, err)
	}
	return signer.PublicKey(), nil
}

// session lets one key sign in for SSHKeyLife, from the address of the server
// that sent it, and answers with the host key.
// sshd itself holds the key to its time, so a line left behind by an agent
// that stopped is worth nothing.
func (s *SSH) session(ctx context.Context, public string, from netip.Addr) (agentapi.SSHReady, error) {
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(public))
	if err != nil || key.Type() != ssh.KeyAlgoED25519 || len(options) > 0 || len(bytes.TrimSpace(rest)) > 0 {
		return agentapi.SSHReady{}, errBadKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.up(ctx); err != nil {
		return agentapi.SSHReady{}, err
	}
	host, err := s.hostKey()
	if err != nil {
		return agentapi.SSHReady{}, err
	}
	expires := s.Now().Add(agentapi.SSHKeyLife)
	s.keys = append(s.keys, sessionKey{expires: expires, line: fmt.Sprintf(`restrict,pty,from="%s",expiry-time="%s" %s`,
		from.Unmap(), expires.UTC().Format("20060102150405Z"), ssh.MarshalAuthorizedKey(key))})
	if err := s.writeKeys(); err != nil {
		return agentapi.SSHReady{}, err
	}
	time.AfterFunc(agentapi.SSHKeyLife, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := s.writeKeys(); err != nil {
			slog.Error("a used session key was not removed", "error", err.Error())
		}
	})
	return agentapi.SSHReady{HostKey: string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(host)))}, nil
}

// up says why nobody can connect, if so.
func (s *SSH) up(ctx context.Context) error {
	if s.Machine != nil {
		if running, _ := s.Machine.UnitState(sshWinUnit); !running {
			return errSSHDown
		}
		return nil
	}
	if _, err := os.Stat(filepath.Join(s.Root, sshdBinary)); err != nil {
		return errNoSSHD
	}
	if out, err := s.Systemctl(ctx, "is-active", sshUnit); err != nil {
		return fmt.Errorf("%w: systemd reports it %s", errSSHDown, bytes.TrimSpace(out))
	}
	return nil
}

// writeKeys writes the keys that may still be used. sshd reads the file as
// dev, so it is readable; it and its folder belong to root.
func (s *SSH) writeKeys() error {
	var b bytes.Buffer
	kept := s.keys[:0]
	for _, k := range s.keys {
		if k.expires.After(s.Now()) {
			kept = append(kept, k)
			b.WriteString(k.line)
		}
	}
	s.keys = kept
	if len(kept) == 0 {
		return removeIfThere(s.keysFile())
	}
	_, err := replace(s.keysFile(), b.Bytes(), 0o644)
	return err
}

var (
	errBadKey  = errors.New("the session key is not a plain ed25519 public key")
	errSSHDown = errors.New("the igloo's SSH server is not running")
)

// sshSession is POST /ssh/session (spec §26.3).
func (s *Server) sshSession(w http.ResponseWriter, r *http.Request) {
	var req agentapi.SSHSession
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || s.SSH == nil {
		http.Error(w, "the session cannot be read", http.StatusBadRequest)
		return
	}
	src, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		http.Error(w, "the session cannot be read", http.StatusBadRequest)
		return
	}
	ready, err := s.SSH.session(r.Context(), req.PublicKey, src.Addr())
	switch {
	case errors.Is(err, errBadKey):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, errNoSSHD):
		http.Error(w, err.Error(), http.StatusNotImplemented)
	case errors.Is(err, errSSHDown):
		http.Error(w, errSSHDown.Error(), http.StatusConflict)
		slog.Warn("a local editor could not connect", "error", err.Error())
	case err != nil:
		http.Error(w, "the session was not set up", http.StatusInternalServerError)
		slog.Error("an SSH session was not set up", "error", err.Error())
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ready)
	}
}
