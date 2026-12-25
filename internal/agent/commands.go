package agent

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// commandHook is the shell hook that sends each command typed in a terminal
// to the agent (spec §12.13). It is a deterrent: a shell that does not read
// it is not recorded.
//
//go:embed command-audit.sh
var commandHook string

// powershellHook is the same for PowerShell in Windows igloos (spec §12.18).
//
//go:embed windows/command-audit.ps1
var powershellHook string

const (
	hookFile = "/etc/iglu/command-audit.sh"
	// hookLine leaves out sh, which reads /etc/profile too but not the hook.
	hookLine = `[ -z "${BASH_VERSION-}${ZSH_VERSION-}" ] || [ ! -r ` + hookFile + " ] || . " + hookFile + "\n"
	// maxCommands bounds what waits while Iglu does not answer.
	maxCommands = 5000
	// maxReport bounds a report's JSON; Iglu's internal listener takes 1 MB.
	maxReport = 512 << 10
)

// shells says where a hook goes, below the root of the disk.
type shells struct {
	hook, at string
	// line has a shell read the hook. The shells' own files get it, and the one
	// named alone has nothing else.
	line  string
	files []string
	alone string
	// makes is set where a shell that is installed may lack its file.
	makes bool
}

var linuxShells = shells{hook: commandHook, at: hookFile, line: hookLine, files: []string{"/etc/bash.bashrc", "/etc/zsh/zshrc"}, alone: "/etc/profile.d/iglu-command-audit.sh"}

// windowsShells are both PowerShells: Windows' own, and the newer one that the
// firm may install.
// Source: https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.core/about/about_profiles
var windowsShells = shells{hook: strings.ReplaceAll(powershellHook, "\n", "\r\n"), at: "ProgramData/Iglu/public/command-audit.ps1", line: "& '" + agentapi.WindowsPublic + "\\command-audit.ps1'\r\n",
	files: []string{"Windows/System32/WindowsPowerShell/v1.0/profile.ps1", "Program Files/PowerShell/7/profile.ps1"}, makes: true}

// Commands records the commands typed in the igloo's terminals while command
// audit is on: it keeps the shell hook in place, takes what the hook sends,
// masks it, and reports it to Iglu. A nil *Commands records nothing.
type Commands struct {
	// Root prefixes the shells' files; State keeps the setting over a restart.
	Root, State string
	// Socket is where the hook sends, writable by Group.
	Socket string
	Group  int
	Every  time.Duration
	// Secrets are what a command must not show.
	Secrets func() []string
	shells  shells
	// Report sends commands to Iglu and returns its answer.
	Report func(ctx context.Context, b agentapi.CommandEvents) (status int, err error)

	reporting sync.Mutex // one report at a time
	files     sync.Mutex // the hook and State; taken before mu
	mu        sync.Mutex
	on        bool
	rules     agentapi.Redactor
	kept      []agentapi.CommandEvent
	lost      int
	full      chan struct{}
}

// DefaultCommands reports to POST /internal/command-events at iglu with the
// token from the agent's state folder.
func DefaultCommands(iglu, state string, hc *http.Client) *Commands {
	c := commandsTo(iglu, state, hc)
	c.Root, c.Socket, c.shells = "/", agentapi.CommandSocket, linuxShells
	c.Secrets = func() []string { return secretValues("/") }
	if g, err := user.LookupGroup("dev"); err == nil {
		c.Group, _ = strconv.Atoi(g.Gid)
	}
	c.load()
	return c
}

// WindowsCommands is DefaultCommands for a Windows igloo.
func WindowsCommands(iglu, state string, hc *http.Client, w *Windows) *Commands {
	c := commandsTo(iglu, state, hc)
	c.Root, c.Socket, c.shells, c.Secrets = `C:\`, `\\.\pipe\iglu-commands`, windowsShells, w.secretValues
	c.load()
	return c
}

func commandsTo(iglu, state string, hc *http.Client) *Commands {
	return &Commands{
		State: filepath.Join(state, "command-audit.json"), Every: agentapi.CommandEvery,
		Report: func(ctx context.Context, b agentapi.CommandEvents) (int, error) {
			code, _, err := relay(ctx, iglu+"/internal/command-events", state, hc, b)
			return code, err
		},
	}
}

type commandState struct {
	On        bool     `json:"on"`
	Redaction []string `json:"redaction"`
	// Lost counts the commands that Close could not report.
	Lost int `json:"lost,omitempty"`
}

func (c *Commands) load() {
	var st commandState
	raw, err := os.ReadFile(c.State)
	if err == nil {
		err = json.Unmarshal(raw, &st)
	}
	var rules agentapi.Redactor
	if err == nil {
		rules, err = agentapi.NewRedactor(st.Redaction)
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Error("the command audit setting cannot be read", "error", err.Error())
		}
		return
	}
	c.on, c.rules, c.lost = st.On, rules, st.Lost
	if st.Lost > 0 {
		st.Lost = 0 // reported once
		if err := c.save(st); err != nil {
			slog.Error("the command audit setting cannot be kept", "error", err.Error())
		}
	}
}

func (c *Commands) save(st commandState) error {
	raw, err := json.Marshal(st)
	if err == nil {
		_, err = replace(c.State, raw, 0o600)
	}
	return err
}

// set turns command audit on or off for terminals opened from now on. nil
// rules are agentapi.DefaultRedaction.
func (c *Commands) set(on bool, rules []string) error {
	if c == nil {
		return nil
	}
	if rules == nil {
		rules = agentapi.DefaultRedaction
	}
	r, err := agentapi.NewRedactor(rules)
	if err != nil {
		return err
	}
	c.files.Lock()
	defer c.files.Unlock()
	if err := c.save(commandState{On: on, Redaction: rules}); err != nil {
		return err
	}
	c.mu.Lock()
	c.on, c.rules = on, r
	if !on {
		c.kept, c.lost = nil, 0
	}
	c.mu.Unlock()
	return c.hook(on)
}

// restore puts the hook back where it is gone and adds it to a shell
// installed since.
func (c *Commands) restore() {
	c.files.Lock()
	defer c.files.Unlock()
	c.mu.Lock()
	on := c.on
	c.mu.Unlock()
	if !on {
		return
	}
	if err := c.hook(true); err != nil {
		slog.Error("the command audit hook is not in place", "error", err.Error())
	}
}

// hook puts the shell hook where the shells read it, or takes it away. The
// caller holds files.
func (c *Commands) hook(on bool) error {
	var err error
	if on {
		_, err = replace(filepath.Join(c.Root, c.shells.at), []byte(c.shells.hook), 0o644)
		if err == nil && c.shells.alone != "" {
			_, err = replace(filepath.Join(c.Root, c.shells.alone), []byte(c.shells.line), 0o644)
		}
	}
	for _, rc := range c.shells.files {
		name := filepath.Join(c.Root, rc)
		text, rerr := os.ReadFile(name) //nolint:gosec // a fixed path under Root
		if errors.Is(rerr, fs.ErrNotExist) {
			if _, there := os.Stat(filepath.Dir(name)); !c.shells.makes || there != nil {
				continue // that shell is not installed
			}
			rerr = nil
		}
		want := strings.ReplaceAll(string(text), c.shells.line, "")
		if on {
			want += c.shells.line
		}
		if err = errors.Join(err, rerr); rerr == nil {
			var werr error
			if want == "" && c.shells.makes {
				_, werr = remove(name)
			} else {
				_, werr = replace(name, []byte(want), 0o644)
			}
			err = errors.Join(err, werr)
		}
	}
	if !on {
		var e1 error
		if c.shells.alone != "" {
			_, e1 = remove(filepath.Join(c.Root, c.shells.alone))
		}
		_, e2 := remove(filepath.Join(c.Root, c.shells.at))
		err = errors.Join(err, e1, e2)
	}
	return err
}

// mask hides the igloo's own secrets, well-known token formats and what the
// redaction rules find.
func (c *Commands) mask(secrets []string) func(string) string {
	rules := defaultRules
	if c != nil {
		c.mu.Lock()
		if c.rules != nil {
			rules = c.rules
		}
		c.mu.Unlock()
	}
	known := masker(secrets)
	return func(s string) string { return rules.Redact(known(s)) }
}

var defaultRules = func() agentapi.Redactor {
	r, err := agentapi.NewRedactor(agentapi.DefaultRedaction)
	if err != nil {
		panic(err) // a test keeps them valid
	}
	return r
}()

// Listen takes commands from the shell hook and reports them, until ctx ends.
func (c *Commands) Listen(ctx context.Context) error {
	ln, err := listenCommands(c.Socket, c.Group)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.full = make(chan struct{}, 1)
	c.mu.Unlock()
	go func() {
		buf := make([]byte, 128<<10)
		for {
			n, err := ln.Read(buf)
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err == nil {
				c.take(buf[:n])
			}
		}
	}()
	go func() {
		defer func() { _ = ln.Close() }()
		t := time.NewTicker(c.Every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				c.restore()
			case <-c.full:
			}
			c.Flush(ctx)
			select { // never more than five reports in Every: git credentials share the igloo's rate limit
			case <-ctx.Done():
				return
			case <-time.After(c.Every / 5):
			}
		}
	}()
	return nil
}

var unescape = strings.NewReplacer(`\\`, `\`, `\t`, "\t", `\n`, "\n")

// take keeps one message of the hook's. dev can write to the socket, so
// anything else that arrives there is dropped.
func (c *Commands) take(msg []byte) {
	c.mu.Lock()
	on := c.on
	c.mu.Unlock()
	_, text, ok := strings.Cut(string(msg), " iglu-command: ")
	f := strings.SplitN(text, "\t", 5)
	if !on || !ok || len(f) != 5 || f[4] == "" {
		return
	}
	at, err1 := strconv.ParseInt(f[0], 10, 64)
	code, err2 := strconv.Atoi(f[1])
	if err1 != nil || err2 != nil || code < 0 || code > 255 {
		return
	}
	typed := time.Now()
	if at > 0 && at < typed.Unix() { // any other time was made up, and JSON may not hold it
		typed = time.Unix(at, 0)
	}
	c.add(agentapi.CommandEvent{At: typed, ExitCode: code, TTY: f[2], SessionUser: typedBy("/proc", f[2]), Dir: unescape.Replace(f[3]), Command: unescape.Replace(f[4])})
}

// ran keeps a command that an assistant ran.
func (c *Commands) ran(at time.Time, dir, command string, code int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	on := c.on
	c.mu.Unlock()
	if on {
		c.add(agentapi.CommandEvent{At: at, ExitCode: code, TTY: "assistant", Dir: dir, Command: command})
	}
}

// add masks a command and keeps it for the next report.
func (c *Commands) add(e agentapi.CommandEvent) {
	mask := c.mask(c.Secrets())
	e.ID, e.At, e.TTY = uuid.NewString(), e.At.UTC(), storable(e.TTY)
	e.Dir, e.Command = storable(mask(e.Dir)), storable(mask(e.Command))
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keep([]agentapi.CommandEvent{e}, nil)
	if len(c.kept) >= agentapi.CommandFlushAt {
		select {
		case c.full <- struct{}{}:
		default:
		}
	}
}

// keep adds events before or after those waiting, dropping the oldest over
// maxCommands. The caller holds mu.
func (c *Commands) keep(after, before []agentapi.CommandEvent) {
	c.kept = append(append(before, c.kept...), after...)
	if over := len(c.kept) - maxCommands; over > 0 {
		c.kept = c.kept[over:]
		c.lost += over
	}
}

// storable is text Iglu can store: valid, without control characters but tabs
// and line breaks, and cut to agentapi.MaxCommandLine.
func storable(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return unicode.ReplacementChar
		}
		return r
	}, s)
	if r := []rune(s); len(r) > agentapi.MaxCommandLine {
		s = string(r[:agentapi.MaxCommandLine-1]) + "…"
	}
	return s
}

// Drain reports all commands waiting, until Iglu does not take a report.
func (c *Commands) Drain(ctx context.Context) {
	for c != nil && c.Flush(ctx) {
	}
}

// Close drains before the agent stops, and keeps the number of commands that
// Iglu did not take for the next agent to report as lost.
func (c *Commands) Close(ctx context.Context) {
	if c == nil {
		return
	}
	c.Drain(ctx)
	c.files.Lock()
	defer c.files.Unlock()
	c.mu.Lock()
	lost := c.lost + len(c.kept)
	c.mu.Unlock()
	if lost == 0 {
		return
	}
	var st commandState
	raw, err := os.ReadFile(c.State)
	if err == nil {
		err = json.Unmarshal(raw, &st)
	}
	if err == nil {
		st.Lost = lost
		err = c.save(st)
	}
	if err != nil {
		slog.Error("recorded commands are lost", "commands", lost, "error", err.Error())
	}
}

// Flush reports the oldest commands waiting, up to one report's worth, and
// says whether Iglu answered and more wait.
func (c *Commands) Flush(ctx context.Context) (more bool) {
	c.reporting.Lock()
	defer c.reporting.Unlock()
	c.mu.Lock()
	n, size := 0, 0
	for n < min(len(c.kept), agentapi.MaxCommandEvents) && size < maxReport {
		raw, _ := json.Marshal(c.kept[n]) // text and numbers: it cannot fail
		size += len(raw)
		n++
	}
	b := agentapi.CommandEvents{Events: c.kept[:n:n], Lost: c.lost}
	c.kept, c.lost = c.kept[n:], 0
	more = len(c.kept) > 0
	c.mu.Unlock()
	if n == 0 && b.Lost == 0 {
		return false
	}
	status, err := c.Report(ctx, b)
	switch {
	case err == nil && status == http.StatusNoContent:
	case err == nil && (status == http.StatusConflict || status == http.StatusBadRequest): // it will never be taken
		slog.Warn("Iglu refused recorded commands", "status", status, "commands", n)
	default:
		slog.Warn("recorded commands wait: Iglu did not take them", "status", status, "error", err)
		c.mu.Lock()
		if c.on {
			c.lost += b.Lost
			c.keep(nil, b.Events)
		}
		c.mu.Unlock()
		return false
	}
	return more
}
