// Command iglu-agent runs inside every igloo (spec §12.3, §12.4). On first
// boot it enrols with Iglu's internal listener; from then on it serves a
// fixed set of actions over HTTPS on :8081 to Iglu's address alone.
//
// The template's systemd unit starts it as root, for example:
//
//	iglu-agent -iglu https://10.77.0.1:8788 -build-id base-2026.12.1-b7
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agent"
	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/release"
)

// version is this program's, as an update compares it (spec §15.4).
var version = release.Version()

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(os.Args) == 3 && os.Args[1] == "git-credential" {
		// git-credential-iglu (spec §10), run by git as the igloo's user.
		if err := agent.GitCredential(ctx, os.Args[2], os.Stdin, os.Stdout, os.Stderr, agent.GitSocket); err != nil {
			fmt.Fprintln(os.Stderr, "iglu:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "bake-runtimes" {
		// Run by deploy/template/provision.sh (spec §12.7).
		if err := agent.DefaultRuntimes("", "", nil).Bake(ctx, os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, "iglu:", err)
			os.Exit(1)
		}
		return
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil))) // journald keeps stdout
	if asked, err := release.RestoreIfAsked(ctx, os.Args); asked {
		if err != nil {
			slog.Error("the agent from before the update could not be put back", "error", err.Error())
			os.Exit(1)
		}
		return
	}
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		slog.Error("the agent stopped", "error", err.Error())
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("iglu-agent", flag.ContinueOnError)
	fs.SetOutput(stderr)
	iglu := fs.String("iglu", "", "the internal listener's URL, https://<Iglu's address on the igloo subnet>:8788")
	buildID := fs.String("build-id", "", "the template build this igloo was cloned from")
	keyFile := fs.String("enrol-key-file", "/etc/iglu/enrol.key", "the template-build enrolment key")
	iface := fs.String("iface", "eth0", "the network interface whose MAC address identifies the igloo")
	state := fs.String("state", "/var/lib/iglu", "where the agent keeps its certificate and tokens")
	printVersion := fs.Bool("version", false, "print the agent's version and stop (build-template.sh records it)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *printVersion {
		_, err := fmt.Fprintln(stdout, version)
		return err
	}
	u, err := url.Parse(*iglu)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return errors.New("-iglu must be the internal listener's https URL")
	}
	igluIP, err := netip.ParseAddr(u.Hostname())
	if err != nil {
		return errors.New("-iglu must name Iglu by its IP address, whose servers alone may call the agent")
	}

	nic, err := net.InterfaceByName(*iface)
	if err != nil {
		return err
	}
	if err := agent.Claim(*state, nic.HardwareAddr.String()); err != nil {
		return err
	}
	cert, err := agent.Certificate(*state)
	if err != nil {
		return err
	}
	control, enrolled, err := agent.Enrolled(*state)
	if err != nil {
		return err
	}
	key, err := os.ReadFile(*keyFile)
	if err != nil {
		return fmt.Errorf("the enrolment key cannot be read: %w", err)
	}
	build, err := ownBuildID(*buildID, filepath.Dir(*keyFile))
	if err != nil {
		return err
	}
	// The internal CA is in the template's system trust store (spec §12.3).
	hc := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}}
	ask := func(ctx context.Context, again bool) ([]byte, error) {
		return agent.Enrol(ctx, hc, *iglu, agentapi.EnrolRequest{
			MAC: nic.HardwareAddr.String(), EnrolKey: strings.TrimSpace(string(key)),
			TemplateBuildID: build, CertSHA256: agentapi.Fingerprint(cert.Certificate[0]), Again: again,
		}, *state)
	}
	if !enrolled {
		if control, err = enrol(ctx, ask); err != nil {
			return err
		}
	}

	ctx, leave := context.WithCancel(ctx) // also ends when the agent has replaced itself
	defer leave()
	program, err := os.Executable()
	if err != nil {
		return err
	}
	callers := &agent.Callers{Iglu: igluIP, Ask: agent.AskServers(*iglu, &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}})}
	srv := &agent.Server{
		Iglu: callers, ControlHash: control, Dir: *state, Version: version, Started: time.Now(),
		Root: "/", Now: time.Now, Sync: syscall.Sync, Git: agent.DefaultGit(), Journal: agent.DefaultJournal, Patch: agent.DefaultPatcher(), Work: agent.DefaultWork(),
		Apps:        agent.DefaultApps(),
		CodeQuality: agentapi.CodeQualityDir,
		HooksSpool:  agentapi.HooksSpool,
		Sites:       agent.DefaultSites(callers),
		SSH:         agent.DefaultSSH(*state),
		Dev:         agent.AsDev,
		StopDev:     agent.StopDev,
		Jobs:        agent.DefaultJobs(*iglu, *state, &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}}),
		Commands:    agent.DefaultCommands(*iglu, *state, &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}}),
		// The internal CA is in the template's system trust store (spec §12.3).
		Broker:    agent.DefaultBroker(*iglu, *state, &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}}),
		Tutorials: agent.DefaultTutorials(*iglu, *state, &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}}),
		Starter:   agent.DefaultStarter(*iglu, *state, &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}}),
		Runtimes:  agent.DefaultRuntimes(*iglu, *state, &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}}),
		Update: agent.Updater{
			Program: release.Program{Name: release.Agent, Version: version, Path: program, Key: release.Key, Units: release.SystemdUnits, Run: release.Exec},
			Fetch:   agent.Fetch(*iglu+"/internal/releases/", *state, &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}}),
			Leave:   leave,
		},
		Again: func(ctx context.Context) ([]byte, error) { return ask(ctx, true) },
		Files: agent.DefaultFiles(func(unit string) error {
			return exec.CommandContext(ctx, "systemctl", "restart", unit).Run() //nolint:gosec // units come from agent.Files, never from Iglu
		}),
	}
	hs := &http.Server{
		Addr: fmt.Sprintf(":%d", agentapi.Port), Handler: srv.Handler(),
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}},
		ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
	}
	gitLn, err := listenGitSocket(agent.GitSocket)
	if err != nil {
		return err
	}
	gs := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: &agent.GitRelay{
		Iglu: *iglu, TokenFile: filepath.Join(*state, "token"),
		// The internal CA is in the template's system trust store (spec §12.3).
		Client: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}}},
	}}
	go func() { _ = gs.Serve(gitLn) }()
	go func() { // locked package settings are rechecked every five minutes (spec §9.3), and Iglu's servers with them
		for t := time.NewTicker(5 * time.Minute); ; {
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
				srv.RecheckLocks()
				callers.Refresh()
			}
		}
	}()
	if enrolled {
		go srv.AskAgain(ctx)
	}
	srv.Sites.Restore(ctx)
	srv.Jobs.Restore(ctx)
	if err := srv.Commands.Listen(ctx); err != nil {
		slog.Error("typed commands cannot be recorded", "error", err.Error())
	}
	sock := serveSocket(srv)
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		srv.Commands.Close(shut)
		_ = hs.Shutdown(shut)
		_ = gs.Shutdown(shut)
		if sock != nil {
			_ = sock.Shutdown(shut)
		}
	}()
	slog.Info("the agent is serving", "addr", hs.Addr, "version", version)
	if err := hs.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// serveSocket serves the local socket for the editor extensions, group dev
// (spec §12.20). Without it the agent still serves Iglu.
func serveSocket(srv *agent.Server) *http.Server {
	g, err := user.LookupGroup("dev")
	if err != nil {
		slog.Error("the editor socket is not served: there is no dev group", "error", err.Error())
		return nil
	}
	gid, _ := strconv.Atoi(g.Gid)
	l, err := agent.ListenSocket(agentapi.SocketPath, gid)
	if err != nil {
		slog.Error("the editor socket is not served", "error", err.Error())
		return nil
	}
	hs := &http.Server{Handler: srv.Socket(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := hs.Serve(l); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("the editor socket stopped", "error", err.Error())
		}
	}()
	return hs
}

// enrol keeps trying until Iglu answers: the network may come up after the
// agent does. An igloo may enrol only in its first ten minutes, so a refusal
// that lasts that long is final.
func enrol(ctx context.Context, ask func(ctx context.Context, again bool) ([]byte, error)) ([]byte, error) {
	deadline := time.Now().Add(11 * time.Minute)
	for {
		control, err := ask(ctx, false)
		if err == nil {
			slog.Info("the igloo enrolled")
			return control, nil
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		slog.Warn("enrolment failed; trying again in 10 seconds", "error", err.Error())
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Second):
		}
	}
}

// ownBuildID is the id a team template has in the key's folder (spec §12.16),
// or that of the unit file, which stays the one it was made from.
func ownBuildID(unit, dir string) (string, error) {
	own, err := os.ReadFile(filepath.Join(dir, filepath.Base(agentapi.BuildIDFile))) //nolint:gosec // beside the enrolment key
	if errors.Is(err, os.ErrNotExist) {
		return unit, nil
	}
	if err != nil {
		return "", fmt.Errorf("the template's build id cannot be read: %w", err)
	}
	return strings.TrimSpace(string(own)), nil
}

// listenGitSocket makes the socket git-credential-iglu asks on, readable and
// writable by root and the dev group alone.
func listenGitSocket(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // /run/iglu holds other files dev reads
		return nil, err
	}
	_ = os.Remove(path) // left by the last run
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	dev, err := user.LookupGroup("dev")
	if err == nil {
		var gid int
		if gid, err = strconv.Atoi(dev.Gid); err == nil {
			err = os.Chown(path, 0, gid)
		}
	}
	if err == nil {
		err = os.Chmod(path, 0o660) //nolint:gosec // G302: the dev group must reach the socket; nobody else can
	}
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("the git credential socket cannot be given to dev: %w", err)
	}
	return ln, nil
}
