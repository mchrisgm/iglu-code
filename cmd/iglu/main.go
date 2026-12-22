// Command iglu is the user's own tool (spec §24.7): it signs a computer in,
// lists and starts igloos, and opens their ports and hosted sites on
// 127.0.0.1 here. It talks only to the Iglu server it signed in to.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/mchrisgm/iglu-code/internal/cliapi"
)

// version is set at build time (-ldflags "-X main.version=…").
var version = ""

const usage = `Usage: iglu <command>

Sign in:
  login [ADDRESS]                 Sign this computer in to Iglu. Give the address you open in the browser
                                  the first time, such as https://iglu.example.com
  logout                          Sign this computer out

Your igloos:
  ls                              List your igloos
  status IGLOO                    Show one igloo, its ports and its sites
  start IGLOO                     Start an igloo and wait until it runs
  sites                           List your hosted sites
  open SITE                       Open a site's address in your browser

On this computer:
  forward IGLOO PORT[:LOCALPORT]  Open a port of an igloo at 127.0.0.1
  up [--port N]                   Open all your sites at http://NAME.localhost:7700
  hosts                           Print hosts-file lines for tools that do not know .localhost names

For AI assistants on this computer:
  login --mcp                     Sign in so that your assistant may use Iglu, and show how to add it
  mcp                             Serve Iglu's tools to an assistant, which runs this itself

  version                         Print this command's version

forward and up run until you press Ctrl+C.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	config, err := os.UserConfigDir()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "iglu:", err)
		os.Exit(1)
	}
	a := &app{in: os.Stdin, out: os.Stdout, err: os.Stderr, dir: filepath.Join(config, "iglu"), browse: browse, version: buildVersion()}
	code := a.run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

// app is the tool with what it touches on the computer.
type app struct {
	in       io.ReadCloser // only iglu mcp reads it
	out, err io.Writer
	dir      string // holds the sign-in
	version  string
	// browse opens an address in the person's browser.
	browse func(address string) error
}

// errUsage is a call that cannot be understood; its text says how to call.
type errUsage string

func (e errUsage) Error() string { return string(e) }

// run is the whole tool. Exit codes: 0 done, 1 it failed, 2 it was called
// wrongly.
func (a *app) run(ctx context.Context, args []string) int {
	commands := map[string]func(context.Context, []string) error{
		"login": a.login, "logout": a.logout, "ls": a.list, "status": a.status, "start": a.start, "sites": a.sites, "open": a.open,
		"forward": a.forward, "up": a.up, "hosts": a.hosts, "mcp": a.assistant,
		"version": func(context.Context, []string) error { return a.say("iglu %s", a.version) },
		"help":    func(context.Context, []string) error { return a.say("%s", strings.TrimSuffix(usage, "\n")) },
	}
	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	switch name {
	case "--version", "-v":
		name = "version"
	case "--help", "-h":
		name = "help"
	}
	command, ok := commands[name]
	if !ok {
		_, _ = fmt.Fprint(a.err, usage)
		return 2
	}
	if name != "login" { // which says so itself, of the server it signs in to
		a.oldVersion()
	}
	err := command(ctx, args[1:])
	var wrong errUsage
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, &wrong):
		_, _ = fmt.Fprintf(a.err, "Usage: iglu %s\n", wrong)
		return 2
	case ctx.Err() != nil:
		_, _ = fmt.Fprintln(a.err)
		return 1
	}
	_, _ = fmt.Fprintf(a.err, "iglu: %v\n", err)
	return 1
}

func (a *app) say(format string, args ...any) error {
	_, err := fmt.Fprintf(a.out, format+"\n", args...)
	return err
}

// oldVersion says when the server this computer signed in to is newer than
// this command by a minor version or more (spec §15.4). A server refuses one
// that is too old itself.
func (a *app) oldVersion() {
	s, _ := a.load()
	if _, minors := cliapi.Behind(a.version, s.ServerVersion); minors > 0 {
		_, _ = fmt.Fprintf(a.err, "iglu %s is older than your Iglu server (%s). Get the new one from %s\n", a.version, s.ServerVersion, cliapi.DownloadURL)
	}
}

// buildVersion is the release's version, or what Go recorded when the command
// was built from a checkout.
func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && strings.HasPrefix(info.Main.Version, "v") {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "dev"
}

// browse opens an address in the default browser. The address is Iglu's own
// or a site's, and is an argument, never a shell's.
func browse(address string) error {
	name, args := "xdg-open", []string{address}
	switch runtime.GOOS {
	case "windows":
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler", address}
	case "darwin":
		name = "open"
	}
	c := exec.Command(name, args...) //nolint:gosec,noctx // G204: a fixed program; the browser outlives this command
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}
