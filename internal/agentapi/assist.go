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
		return errors.New("the path must be one of a file in /home/dev")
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
