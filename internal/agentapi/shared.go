package agentapi

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// The view of an igloo's work folder that its owner shares, and that support
// staff open (spec §12.14, §20). These are endpoints of their own, so that an
// agent from before them refuses, where a new parameter of GET /files would
// have shown the whole home. Which names are hidden is the server's to say.

// MaxSharedBytes is the most of one file that is shown.
const MaxSharedBytes = 2 << 20

// MaxCommits is how many commits GET /shared/log lists.
const MaxCommits = 20

// Commit is one commit of a repository, with its message's first line.
type Commit struct {
	Hash    string    `json:"hash"`
	Author  string    `json:"author"`
	At      time.Time `json:"at"`
	Subject string    `json:"subject"`
}

// Log is GET /shared/log, newest first.
type Log struct {
	Commits []Commit `json:"commits"`
}

// NoLinks refuses a path with a symbolic link anywhere in it. os.Root keeps
// links inside the root; this keeps a hidden name from having another.
func NoLinks(root *os.Root, rel string) error {
	for i := range len(rel) + 1 {
		if i < len(rel) && rel[i] != '/' {
			continue
		}
		info, err := root.Lstat(rel[:i])
		if err != nil {
			return refusedFile(err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return &Refused{Status: http.StatusBadRequest, Message: linkRefused}
		}
	}
	return nil
}

const linkRefused = "links are not followed"

// IsLink says whether the agent refused a path because of a link in it.
func IsLink(err error) bool {
	r, ok := errors.AsType[*Refused](err)
	return ok && r.Message == linkRefused
}

// SharedFiles implements GET /shared/files: a folder, by its path in the work
// folder.
func (c *Client) SharedFiles(ctx context.Context, path string) (Listing, error) {
	var l Listing
	return l, c.do(ctx, http.MethodGet, "/shared/files?path="+url.QueryEscape(path), nil, &l)
}

// SharedFile implements GET /shared/file: the start of one file of the work
// folder.
func (c *Client) SharedFile(ctx context.Context, path string) (FileContent, error) {
	var f FileContent
	// JSON writes a byte as 6 at most.
	return f, c.callUpTo(ctx, c.hc, 6*MaxSharedBytes+4096+int64(6*len(path)), http.MethodGet, "/shared/file?path="+url.QueryEscape(path), nil, &f)
}

// SharedLog implements GET /shared/log: the last commits of the repository in
// a folder directly under the work folder.
func (c *Client) SharedLog(ctx context.Context, dir string) (Log, error) {
	var l Log
	return l, c.do(ctx, http.MethodGet, "/shared/log?dir="+url.QueryEscape(dir), nil, &l)
}

// ParseLog reads what git log printed with LogFormat.
func ParseLog(out []byte) []Commit {
	commits := []Commit{}
	for line := range strings.SplitSeq(string(out), "\n") {
		f := strings.SplitN(line, "\x00", 4)
		if len(f) != 4 {
			continue
		}
		at, _ := time.Parse(time.RFC3339, f[1])
		commits = append(commits, Commit{Hash: f[0], At: at, Author: short(f[2]), Subject: short(f[3])})
	}
	return commits
}

// LogFormat is the format ParseLog reads: a commit a line.
const LogFormat = "%H%x00%aI%x00%an%x00%s"

// short keeps a commit's words to what a list shows, and the answer small.
func short(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}
