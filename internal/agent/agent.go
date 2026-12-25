// Package agent is the agent that runs inside every igloo (spec §12.3,
// §12.4): it enrols on first boot, then serves a fixed set of actions over
// HTTPS to Iglu alone. It never runs a command Iglu names.
package agent

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Server answers Iglu's calls.
type Server struct {
	// patching counts the upgrades running now, for the editors' status bar.
	patching atomic.Int32
	// Iglu holds the only addresses calls are accepted from.
	Iglu *Callers
	// ControlHash is the hash of the control token Iglu was given at
	// enrolment, until POST /rotate replaces it.
	ControlHash []byte
	// Dir is the agent's state directory, where /rotate keeps the new
	// token and control hash.
	Dir     string
	Version string
	Started time.Time
	// Root is the file system whose usage /status reports.
	Root string
	Now  func() time.Time
	// Sync flushes the disks (syscall.Sync outside tests).
	Sync func()
	// Files is where apply-config writes.
	Files Files
	// Git is how clone runs.
	Git Git
	// cloning holds each running clone's *gitPercent, by folder.
	cloning sync.Map
	// Journal reads the journal for GET /logs/stream.
	Journal Journal
	// Patch is how the security upgrade runs.
	Patch Patcher
	// Work is the folder "Move to new template" carries across.
	Work Work
	// Runtimes installs language versions from the runtime store.
	Runtimes Runtimes
	// Apps runs the workspace apps.
	Apps Apps
	// Broker relays a data credential request to Iglu with the agent's
	// token, returning Iglu's status and body (spec §8.6).
	Broker func(ctx context.Context, r agentapi.DataCredentialRequest) (status int, body []byte, err error)
	// Drives mounts the network drives of a Linux virtual machine (spec §12.18).
	Drives *Drives
	// Tutorials relays an in-workspace tutorial step to Iglu with the
	// agent's token, returning Iglu's status and body (spec §29.3).
	Tutorials func(ctx context.Context, e agentapi.TutorialEvent) (status int, body []byte, err error)
	// Starter downloads the igloo's starter from Iglu with the agent's token,
	// as a gzipped tar (spec §10.1).
	Starter func(ctx context.Context) ([]byte, error)
	// Sites serves hosted sites (spec §24).
	Sites *Sites
	// Dev runs a program as the dev user in dir (AsDev outside tests), for
	// the person's editor settings and dotfiles (spec §26.1, §26.2).
	Dev func(ctx context.Context, dir string, argv []string) ([]byte, error)
	// StopDev ends the dev user's programs (StopDev outside tests), before
	// sanitise removes what they write.
	StopDev func(ctx context.Context) error
	// Guests runs what guests and support staff have of their own (spec §12.19).
	Guests *Guests
	// SSH is the igloo's SSH server for Iglu's gateway (spec §26.3).
	SSH *SSH
	// Jobs runs jobs (spec §23).
	Jobs *Jobs
	// Assisted runs the commands of assistants that work as the igloo's owner
	// (extension spec §53).
	Assisted *Jobs
	// Commands records the commands typed in terminals (spec §12.13).
	Commands *Commands
	// Update replaces the agent with a newer one (spec §15.4).
	Update Updater
	// CodeQuality is where the firm's code-quality checks are written
	// (agentapi.CodeQualityDir outside tests).
	CodeQuality string
	// HooksSpool is where the dispatcher notes blocked commits
	// (agentapi.HooksSpool outside tests).
	HooksSpool string
	// ProcRoot and CgroupRoot are where /proc and the container's cgroup
	// are mounted ("/proc" and "/sys/fs/cgroup" when empty; tests set them).
	ProcRoot, CgroupRoot string
	// StatsEvery and PsWindow override agentapi.StatsEvery and the second
	// GET /ps measures over (tests).
	StatsEvery, PsWindow time.Duration
	// SMI answers `nvidia-smi -q -x` (smi when nil; tests set it).
	SMI  func(ctx context.Context) ([]byte, error)
	gpus gpuState

	// Windows is set in a Windows igloo (spec §12.18), and nil in a Linux one.
	Windows *Windows

	// changing is held for reading by the calls that a restart would cut
	// short, and for writing while the agent replaces itself.
	changing sync.RWMutex

	locks  lockState
	editor editorState
	// control guards ControlHash and prevHash, which /rotate replaces while
	// calls run.
	control sync.RWMutex
	// prevHash is the control hash before the last rotation, accepted until
	// the new one is used: Iglu may never have had the answer to /rotate.
	prevHash []byte

	// Again enrols once more and returns the new control hash (AskAgain).
	Again func(ctx context.Context) ([]byte, error)
	// asking is held while the agent asks, which it last did at asked.
	asking sync.Mutex
	asked  time.Time
	// askPause overrides againPause (tests).
	askPause time.Duration
}

// authorize is agentapi.Authorize against the control hash, or the one before
// it. The first call with the new token ends the old one.
func (s *Server) authorize(r *http.Request) string {
	s.control.RLock()
	hash, prev := s.ControlHash, s.prevHash
	s.control.RUnlock()
	reason := agentapi.Authorize(r, s.Iglu.Has, hash, s.Now())
	switch {
	case prev == nil:
	case reason != "":
		if agentapi.Authorize(r, s.Iglu.Has, prev, s.Now()) == "" {
			return ""
		}
	default:
		s.control.Lock()
		defer s.control.Unlock()
		if bytes.Equal(s.ControlHash, hash) { // no rotation since
			s.prevHash = nil
			if err := os.Remove(filepath.Join(s.Dir, prevControlFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
				slog.Error("the old control hash was not removed", "err", err)
			}
		}
	}
	return reason
}

// Handler returns the agent's routes behind the address, token and
// timestamp checks.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", s.status)
	mux.HandleFunc("POST /heartbeat", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /data/test", s.testData)
	mux.HandleFunc("POST /clone", s.clone)
	mux.HandleFunc("GET /clone", s.cloneProgress)
	mux.HandleFunc("POST /pr", s.updatePR)
	mux.HandleFunc("POST /init-repo", s.initRepo)
	mux.HandleFunc("GET /pins", s.pins)
	mux.HandleFunc("GET /disk-usage", s.diskUsage)
	mux.HandleFunc("GET /work-archive", s.archive)
	mux.HandleFunc("POST /work-archive", s.restore)
	mux.HandleFunc("GET /stats/stream", s.statsStream)
	mux.HandleFunc("GET /ps", s.ps)
	mux.HandleFunc("POST /rotate", s.rotate)
	mux.HandleFunc("GET /files", s.files)
	mux.HandleFunc("GET /file", s.file)
	mux.HandleFunc("GET /shared/files", s.sharedFiles)
	mux.HandleFunc("GET /shared/file", s.sharedFile)
	mux.HandleFunc("POST /downloads/stage", s.stage)
	mux.HandleFunc("POST /agent/update", s.update)
	mux.HandleFunc("POST /editor", s.setEditor)
	mux.HandleFunc("GET /ports", s.listeningPorts)
	mux.HandleFunc("POST /tunnel", s.tunnel)
	mux.HandleFunc("POST /sites/apply", s.applySites)
	mux.HandleFunc("POST /sites/snapshot", s.snapshot)
	mux.HandleFunc("POST /jobs/start", s.startJob)
	mux.HandleFunc("POST /jobs/{id}/cancel", s.cancelJob)
	mux.HandleFunc("POST /jobs/freeze", s.freezeJobs)
	mux.HandleFunc("GET /jobs/{id}/log", s.jobLog)
	mux.HandleFunc("POST /ssh/session", s.sshSession)
	mux.HandleFunc("POST /settings-sync/export", s.exportSettings)
	mux.HandleFunc("POST /settings-sync/import", s.importSettings)
	mux.HandleFunc("POST /settings-sync/extension", s.installExtension)
	mux.HandleFunc("POST /dotfiles", s.dotfiles)
	if s.Windows != nil {
		s.Windows.routes(s, mux)
	} else {
		s.linuxRoutes(mux)
	}
	if s.Dir != "" {
		if raw, err := os.ReadFile(filepath.Join(s.Dir, prevControlFile)); err == nil && len(raw) == 32 {
			s.prevHash = raw
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reason := s.authorize(r); reason != "" {
			slog.Warn("a call to the agent was refused", "from", r.RemoteAddr, "path", r.URL.Path, "reason", reason)
			if reason == agentapi.WrongToken { // from Iglu: its address was right
				go s.AskAgain(context.WithoutCancel(r.Context()))
			}
			http.Error(w, "refused", http.StatusUnauthorized)
			return
		}
		if cutShort(r) {
			s.changing.RLock()
			defer s.changing.RUnlock()
		}
		mux.ServeHTTP(w, r)
	})
}

// linuxRoutes are the routes of a Linux igloo that need its systemd, its shells or
// its package manager; Windows.routes has a Windows igloo's.
func (s *Server) linuxRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /sync", func(w http.ResponseWriter, r *http.Request) {
		s.Commands.Drain(r.Context()) // the igloo may stop next
		s.Sync()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /apply-config", s.applyConfig)
	mux.HandleFunc("POST /apply-secrets", s.applySecrets)
	mux.HandleFunc("POST /apply-data", s.applyData)
	mux.HandleFunc("POST /run-setup", s.runSetup)
	mux.HandleFunc("GET /logs/stream", s.logStream)
	mux.HandleFunc("POST /patch", s.patch)
	mux.HandleFunc("POST /runtimes/apply", s.applyRuntimes)
	mux.HandleFunc("POST /apps/apply", s.applyApps)
	mux.HandleFunc("POST /hooks/apply", s.applyHooks)
	mux.HandleFunc("POST /collab", s.setCollab)
	mux.HandleFunc("POST /collab/connect", s.collabConnect)
	mux.HandleFunc("GET /gpu", s.gpu)
	mux.HandleFunc("POST /sanitise", s.sanitise)
	mux.HandleFunc("GET /shared/log", s.sharedLog)
	mux.HandleFunc("POST /commands/start", s.startCommand)
	mux.HandleFunc("GET /commands/{id}", s.commandState)
	mux.HandleFunc("POST /commands/{id}/cancel", s.stopCommand)
	mux.HandleFunc("POST /file", s.changeFile)
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	st := agentapi.Status{Version: s.Version, Protocol: agentapi.Protocol, UptimeSeconds: int64(s.Now().Sub(s.Started).Seconds()), Repos: []agentapi.RepoStatus{}, PackageDrift: s.takeDrift()}
	if s.Git.Run != nil {
		st.Repos, st.ReposUnread = s.Git.status(r.Context())
	}
	if s.Windows != nil {
		st.Desktop, st.Apps = s.Windows.state(), s.Windows.apps(r.Context())
	} else {
		st.Apps = s.Apps.lastStates(r.Context())
	}
	st.KeptWorkingAt, st.EditorHash, st.HooksHash, st.HookBlocks = s.keptWorking(), s.editorHash(), s.hooksHash(), s.hookBlocks()
	st.SecretEvents, st.CollabHash = s.secretEvents(), s.Guests.Hash()
	if s.Jobs != nil {
		st.Jobs = s.Jobs.going()
	}
	if s.Drives != nil {
		st.Drives = s.Drives.Problems()
	}
	st.DiskTotal, st.DiskUsed = diskSpace(s.Root)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st)
}

// Certificate loads the agent's self-signed certificate from dir, making one
// on first boot. Its fingerprint is what Iglu pins.
func Certificate(dir string) (tls.Certificate, error) {
	certFile, keyFile := filepath.Join(dir, "agent.crt"), filepath.Join(dir, "agent.key")
	if c, err := tls.LoadX509KeyPair(certFile, keyFile); err == nil {
		return c, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return tls.Certificate{}, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "iglu-agent"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(20, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "iglu-agent"}}, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return tls.Certificate{}, err
	}
	if err := writeFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})); err != nil {
		return tls.Certificate{}, err
	}
	if err := writeFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})); err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// writeFile writes a file only root can read, replacing it whole.
func writeFile(name string, data []byte) error { return writeMode(name, data, 0o600) }

// writeMode replaces a file whole with the given mode, so a reader never
// sees half of it.
func writeMode(name string, data []byte, mode os.FileMode) error {
	tmp := name + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil { //nolint:gosec // G703: names are fixed paths, or a fixed folder and a slug agentapi checked
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil { // WriteFile's mode passes through the umask
		return err
	}
	if err := os.Rename(tmp, name); err != nil {
		return fmt.Errorf("%s cannot be saved: %w", name, err)
	}
	return nil
}
