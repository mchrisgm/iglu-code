package agentapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

// InitRepoRequest is POST /init-repo (spec §10.1): put a starter's files
// into the empty repository cloned in Dir, commit them as the person and
// push through the credential broker. The agent downloads the starter from
// Iglu's internal endpoint itself, so no file content travels here.
type InitRepoRequest struct {
	// Dir is the repository's folder under the work folder.
	Dir string `json:"dir"`
	// Branch is the repository's default branch, which the commit starts.
	Branch string `json:"branch"`
	// Values fill the starter's {{name}} placeholders, in file contents and
	// file names.
	Values      map[string]string `json:"values"`
	AuthorName  string            `json:"author_name"`
	AuthorEmail string            `json:"author_email"`
	Message     string            `json:"message"`
}

// StarterMaxBytes caps a starter, packed and unpacked (spec §10.1: uploads
// are at most 20 MB).
const StarterMaxBytes = 20 << 20

// StarterMaxFiles caps how many files a starter may hold.
const StarterMaxFiles = 5000

var placeholderName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// Check refuses a request the agent must not run.
func (r InitRepoRequest) Check() error {
	switch {
	case !ValidDir(r.Dir):
		return errors.New("the folder must be one name of letters, digits, dots, dashes or underscores")
	case !branchName.MatchString(r.Branch) || strings.Contains(r.Branch, "..") || strings.HasSuffix(r.Branch, ".lock"):
		return errors.New("the branch name is not one git accepts")
	case r.AuthorName == "" || r.AuthorEmail == "" || strings.ContainsAny(r.AuthorName+r.AuthorEmail, "<>\r\n\x00"):
		return errors.New("the author needs a name and an email on one line each")
	case r.Message == "" || len(r.Message) > 500 || strings.ContainsRune(r.Message, 0):
		return errors.New("the commit message must be 1 to 500 characters")
	case len(r.Values) > 50:
		return errors.New("at most 50 placeholder values")
	}
	for k, v := range r.Values {
		if !placeholderName.MatchString(k) || len(v) > 200 || strings.ContainsAny(v, "/\\\x00\r\n") {
			return errors.New("placeholder " + k + " has a name or value that cannot be used")
		}
	}
	return nil
}

// Render fills {{name}} placeholders with values; an unknown one is kept.
func Render(s string, values map[string]string) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	return placeholder.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := values[m[2:len(m)-2]]; ok {
			return v
		}
		return m
	})
}

var placeholder = regexp.MustCompile(`\{\{[a-z][a-z0-9_]{0,39}\}\}`)

// InitRepo implements POST /init-repo. It may take up to CloneTimeout.
func (c *Client) InitRepo(ctx context.Context, req InitRepoRequest) error {
	long := *c.hc
	long.Timeout = CloneTimeout
	return c.call(ctx, &long, http.MethodPost, "/init-repo", req, nil)
}
