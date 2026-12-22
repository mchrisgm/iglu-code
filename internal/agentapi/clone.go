package agentapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// CloneTimeout is how long one clone may take, end to end.
// shortcut: a clone longer than this fails; the dialog's shallow toggle is
// the way round it.
const CloneTimeout = 10 * time.Minute

// CloneRequest is POST /clone (spec §10): which repository, into which
// folder under the dev user's work folder, at which branch. The agent
// builds git's command line itself; nothing here is run as a command.
type CloneRequest struct {
	// URL is the repository's https address, without credentials.
	URL string `json:"url"`
	// Dir is one folder name under the work folder (/home/dev/work).
	Dir     string `json:"dir"`
	Branch  string `json:"branch,omitempty"`
	Shallow bool   `json:"shallow,omitempty"`
	// Ref is checked out after the clone: a commit, tag or ref such as
	// refs/pull/12/head.
	Ref string `json:"ref,omitempty"`
	// Authorization is the HTTP Authorization header git sends to the
	// repository's host for this clone only. It is never written to disk.
	Authorization string `json:"authorization,omitempty"`
}

// Cloned is the answer to POST /clone.
type Cloned struct {
	Dir string `json:"dir"`
	// Pins are the language versions the repository pins in its top
	// folder (.mise.toml, .tool-versions, .python-version, .nvmrc, go.mod's
	// toolchain, global.json), lang to version (spec §12.22).
	Pins map[string]string `json:"pins,omitempty"`
}

var (
	dirName    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)
	branchName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]{0,249}$`)
)

// ValidDir says whether dir is one plain folder name under the work folder.
func ValidDir(dir string) bool { return dirName.MatchString(dir) && dir != "." && dir != ".." }

// validRef refuses what git could read as an option or a refspec, or would
// refuse as a name.
func validRef(name string) bool {
	return branchName.MatchString(name) && !strings.Contains(name, "..") && !strings.Contains(name, "//") &&
		!strings.HasSuffix(name, "/") && !strings.HasSuffix(name, ".lock")
}

// Check refuses a request the agent must not run: anything but a plain
// https address, a folder that is not one plain name, a branch git could
// read as an option or that git would refuse, or a header that could
// smuggle another.
func (c CloneRequest) Check() error {
	u, err := url.Parse(c.URL)
	switch {
	case err != nil || u.Scheme != "https" || u.Host == "" || u.Opaque != "":
		return errors.New("the repository address must be https")
	case u.User != nil || u.RawQuery != "" || u.Fragment != "":
		return errors.New("the repository address must not carry credentials, a query or a fragment")
	case !dirName.MatchString(c.Dir):
		return errors.New("the folder must be one name of letters, digits, dots, dashes or underscores")
	case c.Branch != "" && !validRef(c.Branch):
		return errors.New("the branch name is not one git accepts")
	case c.Ref != "" && !validRef(c.Ref):
		return errors.New("the ref is not one git accepts")
	case strings.ContainsAny(c.Authorization, "\r\n"):
		return errors.New("the authorization header must be one line")
	}
	return nil
}

// DirFor turns a repository name into a folder name Check accepts.
func DirFor(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 128 && (r == '.' || r == '_' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'):
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	dir := strings.TrimLeft(b.String(), ".-")
	if len(dir) > 100 {
		dir = dir[:100]
	}
	if dir == "" {
		return "repo"
	}
	return dir
}

// Refused is an agent's 4xx answer, with the reason it gave.
type Refused struct {
	Status  int
	Message string
}

func (r *Refused) Error() string { return r.Message }

// Clone implements POST /clone. It may take up to CloneTimeout.
func (c *Client) Clone(ctx context.Context, req CloneRequest) (Cloned, error) {
	var out Cloned
	long := *c.hc
	long.Timeout = CloneTimeout
	return out, c.call(ctx, &long, http.MethodPost, "/clone", req, &out)
}

// RepoStatus is one repository under the work folder, as GET /status
// reports it (spec §12.4): what saving, resetting or deleting would lose.
type RepoStatus struct {
	Dir    string `json:"dir"`
	Branch string `json:"branch"`
	// Changed counts files changed, staged or untracked.
	Changed int `json:"changed"`
	// Upstream says the branch tracks a remote branch; Unpushed counts its
	// commits ahead of it, or without one, its commits on no remote.
	Upstream bool `json:"upstream"`
	Unpushed int  `json:"unpushed"`
	// Files names the first of the changed files, as git status gives them.
	Files []string `json:"files,omitempty"`
}

// Dirty says the repository holds work that is on no remote.
func (r RepoStatus) Dirty() bool { return r.Changed > 0 || r.Unpushed > 0 }

// Pins is the answer to GET /pins: the language versions each repository
// in the work folder pins now, by folder, read again at each start so a pin
// changed since the clone is honoured (spec §12.22).
type Pins struct {
	Repos map[string]map[string]string `json:"repos"`
}

// Pins reads the pins of every repository in the work folder.
func (c *Client) Pins(ctx context.Context) (Pins, error) {
	var p Pins
	err := c.do(ctx, http.MethodGet, "/pins", nil, &p)
	return p, err
}

// CloneProgress is the answer to GET /clone?dir=: how much of a running
// clone git has received.
type CloneProgress struct {
	Percent int `json:"percent"`
}

// CloneProgress asks how far the clone into dir has got. An agent without
// the call, or with no such clone running, answers with an error.
func (c *Client) CloneProgress(ctx context.Context, dir string) (int, error) {
	var p CloneProgress
	err := c.do(ctx, http.MethodGet, "/clone?dir="+url.QueryEscape(dir), nil, &p)
	return min(max(p.Percent, 0), 100), err
}
