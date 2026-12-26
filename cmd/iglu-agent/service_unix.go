//go:build !windows

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agent"
	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// What the agent does its own way in a Linux igloo; service_windows.go has the same for
// Windows igloos.
const (
	defaultKeyFile   = "/etc/iglu/enrol.key"
	defaultInterface = "eth0"
	defaultState     = "/var/lib/iglu"
)

var ownElsewhere []string // the agent's folder has it all

// logTo is where the agent logs: journald keeps stdout.
func logTo() io.Writer { return os.Stdout }

func serve(ctx context.Context, run func(ctx context.Context) error) error { return run(ctx) }

// subcommand is what the agent does when it is started for one thing only.
func subcommand(ctx context.Context, args []string) (bool, error) {
	if len(args) == 2 && args[0] == "bake-runtimes" {
		// Run by deploy/template/provision.sh (spec §12.7).
		return true, agent.DefaultRuntimes("", "", nil).Bake(ctx, args[1])
	}
	if len(args) > 0 && args[0] == "guest-editor" { // a unit that internal/agent/guests.go starts
		return true, agent.GuestEditor(args[1:])
	}
	return false, nil
}

func network(_ context.Context, name string, _ netip.Addr) (*net.Interface, error) {
	return net.InterfaceByName(name)
}

func prepare(string) error { return nil }

// equip gives the agent what a Linux igloo has.
func equip(ctx context.Context, srv *agent.Server, iglu string, callers *agent.Callers) {
	state := srv.Dir
	srv.Root, srv.Sync = "/", syscall.Sync
	srv.Git, srv.Work = agent.DefaultGit(), agent.DefaultWork()
	srv.Journal, srv.Patch = agent.DefaultJournal, agent.DefaultPatcher()
	srv.Apps = agent.DefaultApps()
	srv.CodeQuality, srv.HooksSpool = agentapi.CodeQualityDir, agentapi.HooksSpool
	srv.Sites = agent.DefaultSites(callers)
	srv.Drives = agent.DefaultDrives(state, srv.Broker)
	srv.SSH = agent.DefaultSSH(state)
	srv.Guests = agent.DefaultGuests()
	srv.Guests.Kernel = agent.EditorKernel
	srv.Dev, srv.StopDev = agent.AsDev, agent.StopDev
	srv.Jobs = agent.DefaultJobs(iglu, state, client(30*time.Second))
	srv.Commands = agent.DefaultCommands(iglu, state, client(30*time.Second))
	srv.Assisted = agent.DefaultAssisted(state, srv.Commands, nil)
	srv.Runtimes = agent.DefaultRuntimes(iglu, state, client(0))
	srv.Files = agent.DefaultFiles(func(unit string) error {
		return exec.CommandContext(ctx, "systemctl", "restart", unit).Run() //nolint:gosec // units come from agent.Files, never from Iglu
	})
}

// resume goes on with what ran before the agent last stopped.
func resume(ctx context.Context, srv *agent.Server) {
	srv.Sites.Restore(ctx)
	srv.Jobs.Restore(ctx)
	srv.Assisted.Restore(ctx)
	if err := srv.Commands.Listen(ctx); err != nil {
		slog.Error("typed commands cannot be recorded", "error", err.Error())
	}
}

// recheck looks at the locked package settings (spec §9.3), and at network drives
// that could not be mounted.
func recheck(ctx context.Context, srv *agent.Server) {
	srv.RecheckLocks()
	go srv.Drives.Bring(ctx) // it waits for file servers
}

func stop(ctx context.Context, srv *agent.Server) { srv.Commands.Close(ctx) }

// listenEditorSockets is for the igloo's own user, through the group dev.
func listenEditorSockets() ([]net.Listener, error) {
	g, err := user.LookupGroup("dev")
	if err != nil {
		return nil, err
	}
	gid, _ := strconv.Atoi(g.Gid)
	l, err := agent.ListenSocket(agentapi.SocketPath, gid)
	if err != nil {
		return nil, err
	}
	return []net.Listener{l}, nil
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
