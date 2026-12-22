package agentapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// What Iglu keeps of a person's editor settings (spec §26.1).
const (
	MaxEditorSettings = 1 << 20
	MaxSnippets       = 50
	MaxExtensions     = 500
)

// ExtensionID is an editor extension's name, publisher.name.
var ExtensionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*\.[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// EditorSettings are a person's own editor settings: settings.json,
// keybindings.json and snippets/NAME under code-server's User folder, by
// path, and the extensions they installed, in lower case.
type EditorSettings struct {
	Files      map[string]string `json:"files"`
	Extensions []string          `json:"extensions"`
}

// EditorFile says whether p names a file that settings sync carries.
func EditorFile(p string) bool {
	if p == "settings.json" || p == "keybindings.json" {
		return true
	}
	name, ok := strings.CutPrefix(p, "snippets/")
	return ok && len(name) <= 200 && name[:min(1, len(name))] != "." && utf8.ValidString(name) &&
		!strings.ContainsFunc(name, func(r rune) bool { return r == '/' || r == '\\' || unicode.IsControl(r) }) &&
		(path.Ext(name) == ".json" || path.Ext(name) == ".code-snippets")
}

// Check refuses settings that are not what an export makes. Both sides use
// it: the files come from an igloo, and go to another as its owner's.
func (s EditorSettings) Check() error {
	total, snippets := 0, 0
	for p, text := range s.Files {
		if !EditorFile(p) {
			return fmt.Errorf("%q is not an editor settings file", p)
		}
		if strings.HasPrefix(p, "snippets/") {
			snippets++
		}
		if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
			return fmt.Errorf("%s is not a text file", p)
		}
		total += len(p) + len(text)
	}
	for _, id := range s.Extensions {
		if !ExtensionID.MatchString(id) {
			return fmt.Errorf("%q is not an extension's name", id)
		}
		total += len(id)
	}
	switch {
	case snippets > MaxSnippets:
		return fmt.Errorf("there are more than %d snippet files", MaxSnippets)
	case len(s.Extensions) > MaxExtensions:
		return fmt.Errorf("there are more than %d extensions", MaxExtensions)
	case total > MaxEditorSettings:
		return errors.New("the editor settings are larger than 1 MB together")
	}
	return nil
}

// ExportSettings implements POST /settings-sync/export.
func (c *Client) ExportSettings(ctx context.Context) (EditorSettings, error) {
	var out EditorSettings
	resp, err := c.send(ctx, c.hc, http.MethodPost, "/settings-sync/export", "", nil)
	if err != nil {
		return out, err
	}
	defer func() { _ = resp.Body.Close() }()
	// JSON escapes can make a character up to six bytes long.
	if err := json.NewDecoder(io.LimitReader(resp.Body, 7*MaxEditorSettings)).Decode(&out); err != nil {
		return EditorSettings{}, err
	}
	return out, out.Check()
}

// ImportSettings implements POST /settings-sync/import: it writes the files
// and leaves the extensions to InstallExtension.
func (c *Client) ImportSettings(ctx context.Context, files map[string]string) error {
	return c.do(ctx, http.MethodPost, "/settings-sync/import", EditorSettings{Files: files}, nil)
}

// ExtensionTimeout is how long one extension may take to install.
const ExtensionTimeout = 2 * time.Minute

// ExtensionRequest is the body of POST /settings-sync/extension.
type ExtensionRequest struct {
	ID string `json:"id"`
}

// ExtensionInstalled is the answer to POST /settings-sync/extension.
type ExtensionInstalled struct {
	// Shipped says the template brings the extension, so an export from this
	// igloo does not list it.
	Shipped bool `json:"shipped"`
}

// InstallExtension implements POST /settings-sync/extension: it installs one
// extension from the gallery the igloo uses. An extension that cannot be
// installed is a Refused with the reason.
func (c *Client) InstallExtension(ctx context.Context, id string) (ExtensionInstalled, error) {
	var out ExtensionInstalled
	long := *c.hc
	long.Timeout = ExtensionTimeout + 10*time.Second
	return out, c.call(ctx, &long, http.MethodPost, "/settings-sync/extension", ExtensionRequest{ID: id}, &out)
}

// DotfilesTimeout is how long a dotfiles script may run (spec §26.2).
const DotfilesTimeout = 5 * time.Minute

// DotfilesRequest is the body of POST /dotfiles: the person's dotfiles
// repository, cloned to ~/.dotfiles, and the script in it to run.
type DotfilesRequest struct {
	URL           string `json:"url"`
	Authorization string `json:"authorization,omitempty"`
	Script        string `json:"script"`
}

// ValidScript says whether p is a path inside a repository that can be
// given to a shell as a program's name.
func ValidScript(p string) bool {
	return p != "" && len(p) <= 200 && p == path.Clean(p) && p != "." && p != ".." && !strings.HasPrefix(p, "../") && p[0] != '/' &&
		utf8.ValidString(p) && !strings.ContainsFunc(p, unicode.IsControl)
}

// Check refuses a request the agent must not run.
func (d DotfilesRequest) Check() error {
	if err := (CloneRequest{URL: d.URL, Dir: "dotfiles", Authorization: d.Authorization}).Check(); err != nil {
		return err
	}
	if !ValidScript(d.Script) {
		return errors.New("the script must be a path inside the repository")
	}
	return nil
}

// DotfilesResult is what POST /dotfiles did. Problem is empty when it
// worked; Script is the script that ran, or Linked the files linked into the
// home folder because the repository has no such script.
type DotfilesResult struct {
	Script string   `json:"script,omitempty"`
	Linked []string `json:"linked,omitempty"`
	// Output is the last of what the script printed, with secrets masked.
	Output  string `json:"output,omitempty"`
	Problem string `json:"problem,omitempty"`
}

// ApplyDotfiles implements POST /dotfiles.
func (c *Client) ApplyDotfiles(ctx context.Context, req DotfilesRequest) (DotfilesResult, error) {
	var out DotfilesResult
	long := *c.hc
	long.Timeout = CloneTimeout + DotfilesTimeout + 10*time.Second
	return out, c.call(ctx, &long, http.MethodPost, "/dotfiles", req, &out)
}
