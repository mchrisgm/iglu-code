package agentapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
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
	// PR, instead of Branch and Ref, checks out a pull request (spec §11.2).
	PR *PullRequest `json:"pr,omitempty"`
	// Authorization is the HTTP Authorization header git sends to the
	// repository's host for this clone only. It is never written to disk.
	Authorization string `json:"authorization,omitempty"`
}

// PullRequest is one to check out, on a branch of its own: Branch.
type PullRequest struct {
	Number int `json:"number"`
	// Ref is where the repository has its newest commit, such as
	// refs/pull/12/head or refs/heads/fix-totals.
	Ref string `json:"ref"`
	// PushTo is the branch of the repository that the pull request is from,
	// which pushes go to; empty for one from a fork.
	PushTo string `json:"push_to,omitempty"`
}

// Branch is the local branch the pull request is checked out on.
func (p PullRequest) Branch() string { return "pr-" + strconv.Itoa(p.Number) }

// Cloned is the answer to POST /clone and POST /pr.
type Cloned struct {
	Dir string `json:"dir"`
	// Head is the commit of the pull request that was checked out.
	Head string `json:"head,omitempty"`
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

// fullRef says whether git takes ref, a full name under refs/, as a name
// (git-check-ref-format(1)). A pull request's branch may be called anything
// git allows, and the start keeps it from reading as an option.
func fullRef(ref string) bool {
	if !strings.HasPrefix(ref, "refs/") || len(ref) > 250 || strings.HasSuffix(ref, ".") || strings.Contains(ref, "..") || strings.Contains(ref, "@{") ||
		strings.ContainsFunc(ref, func(r rune) bool { return r <= ' ' || r == 0x7f || strings.ContainsRune(`~^:?*[\`, r) }) {
		return false
	}
	for part := range strings.SplitSeq(ref, "/") {
		if part == "" || part[0] == '.' || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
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
	case c.PR != nil && (c.Branch != "" || c.Ref != "" || c.Shallow):
		return errors.New("a pull request is cloned whole, at no other branch or ref")
	case c.PR != nil && (c.PR.Number < 1 || !fullRef(c.PR.Ref) || c.PR.PushTo != "" && !fullRef("refs/heads/"+c.PR.PushTo)):
		return errors.New("the pull request's branch is not one git accepts")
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

// PRUpdate is POST /pr (spec §11.2): fetch a pull request again and reset
// its branch in the clone to the newest commit.
type PRUpdate struct {
	CloneRequest
	// Discard resets it although changed files or commits on the branch would
	// be lost; refused with 409 otherwise.
	Discard bool `json:"discard,omitempty"`
}

// UpdatePR implements POST /pr. Refused with 404 when the clone is gone.
func (c *Client) UpdatePR(ctx context.Context, req PRUpdate) (Cloned, error) {
	var out Cloned
	long := *c.hc
	long.Timeout = CloneTimeout
	return out, c.call(ctx, &long, http.MethodPost, "/pr", req, &out)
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
	// Elsewhere counts the commits on no remote that Unpushed leaves out:
	// those on other branches, and stashed changes.
	Elsewhere int `json:"elsewhere,omitempty"`
	// Files names the first of the changed files, as git status gives them.
	Files []string `json:"files,omitempty"`
}

// Dirty says the repository holds work that is on no remote.
func (r RepoStatus) Dirty() bool { return r.Changed > 0 || r.Unpushed > 0 || r.Elsewhere > 0 }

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
