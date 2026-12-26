package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"

	"github.com/mchrisgm/iglu-code/internal/agent"
	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/release"
)

// What the agent does its own way in a Windows igloo (spec §12.18); service_unix.go has
// the same for Linux igloos.
const (
	// In the agent's own folder, which prepare closes to everybody else.
	defaultKeyFile   = agentapi.WindowsState + `\enrol.key`
	defaultInterface = ""
	defaultState     = agentapi.WindowsState
)

const sshFolder = agentapi.WindowsPublic + `\ssh`

// ownElsewhere is what is one igloo's own outside the agent's folder: the user, who runs
// the SSH server, reads its host key.
var ownElsewhere = []string{sshFolder}

// logTo is a file, for what a service prints is lost.
// shortcut: it is cut only when the agent starts; use Windows' event log if an agent ever logs much.
func logTo() io.Writer {
	if isService, err := svc.IsWindowsService(); err != nil || !isService {
		return os.Stdout
	}
	name := filepath.Join(agentapi.WindowsState, agent.LogFile)
	if agent.Private(agentapi.WindowsState, false) != nil {
		return io.Discard
	}
	if info, err := os.Stat(name); err == nil && info.Size() > 10<<20 {
		_ = os.Rename(name, name+".1")
	}
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // G304: a fixed name
	if err != nil {
		return io.Discard
	}
	return f
}

// signedIn wakes the agent when somebody signs in to the desktop, or comes back
// to it, or signs out, when Windows forgets the variables of all their sessions.
var signedIn = make(chan struct{}, 1)

// serve runs the agent as the service that the template registers, or in a
// console for a try.
func serve(ctx context.Context, run func(ctx context.Context) error) error {
	isService, err := svc.IsWindowsService()
	if err != nil {
		return err
	}
	if !isService {
		return run(ctx)
	}
	return svc.Run(release.Agent, service{run})
}

type service struct {
	run func(ctx context.Context) error
}

// Execute is the service's life as the service manager sees it.
// Source: https://learn.microsoft.com/en-us/windows/win32/services/service-control-handler-function
func (s service) Execute(_ []string, asked <-chan svc.ChangeRequest, tell chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() { ended <- s.run(ctx) }()
	now := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown | svc.AcceptSessionChange}
	tell <- now
	for {
		select {
		case err := <-ended:
			// The agent ends by itself when it replaced itself or cannot go on. To
			// go away without a word is what has the service manager start it again.
			slog.Info("the agent ends", "error", err)
			os.Exit(1)
		case r := <-asked:
			switch r.Cmd {
			case svc.Interrogate:
				tell <- now
			case svc.SessionChange:
				if slices.Contains([]uint32{windows.WTS_SESSION_LOGON, windows.WTS_REMOTE_CONNECT, windows.WTS_SESSION_UNLOCK, windows.WTS_SESSION_LOGOFF}, r.EventType) {
					select {
					case signedIn <- struct{}{}:
					default:
					}
				}
			case svc.Stop, svc.Shutdown:
				tell <- svc.Status{State: svc.StopPending, WaitHint: 10_000}
				cancel()
				if err := <-ended; err != nil {
					slog.Warn("the agent did not end well", "error", err.Error())
				}
				return false, 0
			}
		}
	}
}

// subcommand is what the agent does when it is started for one thing only.
func subcommand(ctx context.Context, args []string) (bool, error) {
	agent.Wrapped(args)
	if len(args) == 2 && args[0] == "bake-runtimes" {
		// Run by deploy/packer/windows/setup.ps1 (spec §12.7).
		return true, errors.Join(prepare(agentapi.WindowsState), agent.WindowsRuntimes("", "", nil, &agent.Windows{}).Bake(ctx, args[1]))
	}
	if len(args) != 1 {
		return false, nil
	}
	switch args[0] {
	case "announce":
		agent.Announce()
		return true, nil
	case "unit":
		return true, agent.RunUnit(os.Stdin)
	case "shell":
		return true, agent.Shell()
	case "ssh":
		return true, agent.ServeSSH()
	}
	return false, nil
}

// network waits for the network card that leads to Iglu, and for the end of the igloo's
// first start: Windows starts services before both. It gives cards names in its own
// language.
func network(ctx context.Context, name string, iglu netip.Addr) (*net.Interface, error) {
	if name != "" {
		return net.InterfaceByName(name)
	}
	for began := time.Now(); ; {
		if nic, err := towards(iglu); err == nil && (agent.Welcomed() || time.Since(began) > 10*time.Minute) {
			return nic, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// towards is the network card that packets to addr leave through. Nothing is
// sent.
func towards(addr netip.Addr) (*net.Interface, error) {
	c, err := net.Dial("udp", netip.AddrPortFrom(addr, 9).String())
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	mine := c.LocalAddr().(*net.UDPAddr).IP
	all, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for i := range all {
		addrs, err := all[i].Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(mine) && len(all[i].HardwareAddr) == 6 {
				return &all[i], nil
			}
		}
	}
	return nil, errors.New("no network card leads to Iglu")
}

func prepare(state string) error {
	return errors.Join(agent.Private(state, false), agent.Private(agentapi.WindowsRun, true), agent.Readable(agentapi.WindowsPublic), agent.Spool(agentapi.WindowsSpool), agent.PrepareLanguages())
}

// equip gives the agent what a Windows igloo has.
func equip(_ context.Context, srv *agent.Server, iglu string, callers *agent.Callers) {
	m := &agent.System{Program: srv.Update.Path, Units: filepath.Join(srv.Dir, "units")}
	w := &agent.Windows{
		Machine: m, Broker: srv.Broker,
		Public: agentapi.WindowsPublic, Run: agentapi.WindowsRun, Home: agentapi.WindowsHome, State: srv.Dir,
		Desktop: net.JoinHostPort("127.0.0.1", "3389"), Publishes: agent.CanPublish(),
	}
	srv.Runtimes = agent.WindowsRuntimes(iglu, srv.Dir, client(0), w)
	w.Languages = srv.Runtimes.Root
	if _, err := os.Stat(agentapi.WindowsPrograms + `\hooks\pre-commit`); err == nil { // an older template has none
		srv.CodeQuality, srv.HooksSpool = agentapi.WindowsPublic+`\code-quality`, agentapi.WindowsSpool
	}
	srv.Windows, srv.Root, srv.Sync, srv.Files = w, `C:\`, agent.Flush, agent.WindowsFiles()
	srv.Jobs, srv.Sites = agent.WindowsJobs(iglu, srv.Dir, client(30*time.Second), m), agent.WindowsSites(callers, srv.Dir, m)
	srv.Dev, srv.SSH = w.As, &agent.SSH{State: sshFolder, Now: time.Now, Machine: m}
	srv.Commands = agent.WindowsCommands(iglu, srv.Dir, client(30*time.Second), w)
	srv.Assisted = agent.DefaultAssisted(srv.Dir, srv.Commands, m)
	srv.Git, srv.Work = agent.WindowsGit(w), agent.Work{Dir: filepath.Join(agentapi.WindowsHome, "work"), Owner: func() (int, int, error) { return 0, 0, nil }}
}

func resume(ctx context.Context, srv *agent.Server) {
	go agent.GrowDisk(ctx)
	srv.Runtimes.Sweep(ctx)
	srv.Sites.Restore(ctx)
	srv.Jobs.Restore(ctx)
	srv.Assisted.Restore(ctx)
	if err := srv.Commands.Listen(ctx); err != nil {
		slog.Error("typed commands cannot be recorded", "error", err.Error())
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-signedIn:
				recheck(ctx, srv)
			}
		}
	}()
}

// recheck looks at the locked package settings (spec §9.3), and tries again what an
// open session did not get, such as a drive of a file server that was away.
func recheck(ctx context.Context, srv *agent.Server) {
	srv.RecheckLocks()
	srv.Windows.Bring(ctx)
}

func stop(ctx context.Context, srv *agent.Server) { srv.Commands.Close(ctx) }

// The sockets are in a folder that only the igloo's user may use (agent.Private).
func listenGitSocket(path string) (net.Listener, error) { return listen(path) }

func listenEditorSockets() (ls []net.Listener, err error) {
	l, err := listen(agentapi.SocketPath)
	if err == nil {
		ls = append(ls, l)
	}
	// For those who may use the folder of the sockets. go-winio refuses other computers.
	pipe, pipeErr := winio.ListenPipe(agentapi.EditorPipe, &winio.PipeConfig{SecurityDescriptor: agent.PipeAccess})
	if pipeErr == nil {
		ls = append(ls, pipe)
	}
	return ls, errors.Join(err, pipeErr)
}

func listen(path string) (net.Listener, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) { // left by the last run
		return nil, err
	}
	return net.Listen("unix", path)
}
