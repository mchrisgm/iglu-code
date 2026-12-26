package agentapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

// What an assistant that works as the igloo's owner asks of the agent
// (extension spec §53): commands, and changes to files in dev's home.

// MaxCommandOutput is how much of a command's output one answer has.
const MaxCommandOutput = 48 << 10

// MaxChangedFile is the largest file that ChangeFile writes or edits.
const MaxChangedFile = 512 << 10

// What goes before and after a command line in PowerShell, for it to do as bash does.
// Its output is UTF-8. It ends with the code of its last program, for which PowerShell
// itself has 1. A program that wrote to an output that 2>&1 took has not failed.
// shortcut: a line cannot begin with "using namespace" or "param", which PowerShell takes as the first words only; run a script file for those.
// Source: https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.core/about/about_automatic_variables?view=powershell-5.1
const (
	powerShellStart = `$OutputEncoding = [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false);`
	powerShellEnd   = "\n" + `$ok = $?; Set-StrictMode -Off
if (-not $ok) { if ($LASTEXITCODE) { exit $LASTEXITCODE }; if ($LASTEXITCODE -ne 0 -or $Error[0].FullyQualifiedErrorId -notlike 'NativeCommandError*') { exit 1 } }
exit 0`
)

// ShellCommand is the argv that runs a command line in bash, or in a Windows igloo in
// the PowerShell that every Windows has.
func ShellCommand(windows bool, line string) []string {
	if windows { // it joins what follows -Command with spaces
		return []string{"powershell", "-NoProfile", "-NonInteractive", "-Command", powerShellStart, line, powerShellEnd}
	}
	return []string{"bash", "-c", line}
}

// CommandLine is the line that ShellCommand was given.
func CommandLine(argv []string) string {
	if n := len(argv); n > 1 && argv[n-1] == powerShellEnd {
		return argv[n-2]
	}
	return argv[len(argv)-1]
}

// CommandState is GET /commands/{id}.
type CommandState struct {
	Running bool `json:"running"`
	// Result, ExitCode and Reason are as in JobEvent, once it has ended.
	Result   string `json:"result,omitempty"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// Output is what the command wrote after the offset asked from, with
	// secrets masked: whole lines while it runs. Next is where to go on, and
	// LeftOut how many bytes before Output did not fit.
	Output  string `json:"output"`
	LeftOut int64  `json:"left_out,omitempty"`
	Next    int64  `json:"next"`
}

// FileChange is POST /file: Old, which must be in the file once unless All is
// set, becomes New. Without Old, New is the whole of the file, which is made,
// with its folders, when it is missing.
type FileChange struct {
	// Path is relative to dev's home.
	Path string `json:"path"`
	Old  string `json:"old,omitempty"`
	New  string `json:"new"`
	All  bool   `json:"all,omitempty"`
}

// Check refuses a change that the agent must not make.
func (c FileChange) Check() error {
	switch {
	case c.Path == "" || path.IsAbs(c.Path) || path.Clean(c.Path) != c.Path || c.Path == "." || c.Path == ".." || strings.HasPrefix(c.Path, "../") || strings.ContainsRune(c.Path, 0):
		return errors.New("the path must be one of a file in the home folder")
	case len(c.New) > MaxChangedFile:
		return errors.New("at most 512 KB can be written at once")
	case !utf8.ValidString(c.New) || !utf8.ValidString(c.Old):
		return errors.New("only text can be written")
	case c.Old != "" && c.Old == c.New:
		return errors.New("the old and the new text are the same")
	}
	return nil
}

// FileChanged is the file after a FileChange. Replaced is how often Old was
// found.
type FileChanged struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Replaced int    `json:"replaced,omitempty"`
}

// StartCommand implements POST /commands/start: a command runs as a job does,
// but nobody hears of its end; CommandState has it for a day.
func (c *Client) StartCommand(ctx context.Context, j JobStart) error {
	return c.do(ctx, http.MethodPost, "/commands/start", j, nil)
}

// CommandState implements GET /commands/{id}, for the output after from.
func (c *Client) CommandState(ctx context.Context, id string, from int64) (CommandState, error) {
	var out CommandState
	err := c.do(ctx, http.MethodGet, "/commands/"+url.PathEscape(id)+"?from="+strconv.FormatInt(from, 10), nil, &out)
	return out, err
}

// StopCommand implements POST /commands/{id}/cancel.
func (c *Client) StopCommand(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/commands/"+url.PathEscape(id)+"/cancel", nil, nil)
}

// ChangeFile implements POST /file.
func (c *Client) ChangeFile(ctx context.Context, f FileChange) (FileChanged, error) {
	var out FileChanged
	err := c.do(ctx, http.MethodPost, "/file", f, &out)
	return out, err
}
