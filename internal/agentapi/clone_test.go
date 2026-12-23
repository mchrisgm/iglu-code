package agentapi

import "testing"

func TestCloneRequestsAreChecked(t *testing.T) {
	ok := CloneRequest{URL: "https://dev.azure.com/firm/Quant%20Research/_git/risk%20models", Dir: "risk-models", Branch: "feature/x", Authorization: "bearer abc"}
	if err := ok.Check(); err != nil {
		t.Fatalf("a good request was refused: %v", err)
	}
	for name, change := range map[string]func(*CloneRequest){
		"plain http":         func(c *CloneRequest) { c.URL = "http://github.com/firm/app.git" },
		"a local path":       func(c *CloneRequest) { c.URL = "/etc" },
		"another scheme":     func(c *CloneRequest) { c.URL = "ext::sh -c touch% /tmp/x" },
		"credentials in URL": func(c *CloneRequest) { c.URL = "https://x:y@github.com/firm/app.git" },
		"a query":            func(c *CloneRequest) { c.URL = "https://github.com/firm/app.git?x=1" },
		"a parent folder":    func(c *CloneRequest) { c.Dir = ".." },
		"a hidden folder":    func(c *CloneRequest) { c.Dir = ".ssh" },
		"a nested folder":    func(c *CloneRequest) { c.Dir = "a/b" },
		"no folder":          func(c *CloneRequest) { c.Dir = "" },
		"an option branch":   func(c *CloneRequest) { c.Branch = "-upload-pack=x" },
		"a branch with ..":   func(c *CloneRequest) { c.Branch = "a/../b" },
		"a branch ending /":  func(c *CloneRequest) { c.Branch = "a/" },
		"a lock branch":      func(c *CloneRequest) { c.Branch = "a.lock" },
		"an option ref":      func(c *CloneRequest) { c.Ref = "--upload-pack=x" },
		"a refspec":          func(c *CloneRequest) { c.Ref = "main:refs/heads/x" },
		"a header newline":   func(c *CloneRequest) { c.Authorization = "bearer a\r\nX-Evil: 1" },
	} {
		c := ok
		change(&c)
		if err := c.Check(); err == nil {
			t.Errorf("%s was accepted: %+v", name, c)
		}
	}
}

func TestPullRequestClonesAreChecked(t *testing.T) {
	ok := func() CloneRequest {
		return CloneRequest{URL: "https://github.com/firm/app.git", Dir: "app", PR: &PullRequest{Number: 12, Ref: "refs/pull/12/head", PushTo: "deps/@types/node+#4"}}
	}
	if err := ok().Check(); err != nil {
		t.Fatalf("a good request was refused: %v", err)
	}
	for name, change := range map[string]func(*CloneRequest){
		"a branch beside it":  func(c *CloneRequest) { c.Branch = "main" },
		"a shallow clone":     func(c *CloneRequest) { c.Shallow = true },
		"no number":           func(c *CloneRequest) { c.PR.Number = 0 },
		"a short ref":         func(c *CloneRequest) { c.PR.Ref = "main" },
		"an option":           func(c *CloneRequest) { c.PR.Ref = "--upload-pack=x" },
		"a refspec":           func(c *CloneRequest) { c.PR.Ref = "refs/heads/a:refs/heads/b" },
		"a wildcard":          func(c *CloneRequest) { c.PR.Ref = "refs/heads/*" },
		"a parent folder":     func(c *CloneRequest) { c.PR.Ref = "refs/../../x" },
		"a hidden part":       func(c *CloneRequest) { c.PR.Ref = "refs/heads/.x" },
		"a lock":              func(c *CloneRequest) { c.PR.Ref = "refs/heads/x.lock/y" },
		"a reflog entry":      func(c *CloneRequest) { c.PR.PushTo = "main@{1}" },
		"a space":             func(c *CloneRequest) { c.PR.PushTo = "a b" },
		"a line break":        func(c *CloneRequest) { c.PR.PushTo = "a\nb" },
		"an empty part":       func(c *CloneRequest) { c.PR.PushTo = "a//b" },
		"a slash at the end":  func(c *CloneRequest) { c.PR.PushTo = "a/" },
		"a slash at the head": func(c *CloneRequest) { c.PR.PushTo = "/a" },
	} {
		c := ok()
		change(&c)
		if err := c.Check(); err == nil {
			t.Errorf("%s was accepted: %+v", name, *c.PR)
		}
	}
}

func TestDirForMakesAFolderName(t *testing.T) {
	for in, want := range map[string]string{
		"risk models": "risk-models", "app": "app", ".hidden": "hidden", "..": "repo", "Ünïcode": "n-code", "a/b": "a-b", "": "repo",
	} {
		if got := DirFor(in); got != want {
			t.Errorf("DirFor(%q) = %q, want %q", in, got, want)
		}
		if got := DirFor(in); (CloneRequest{URL: "https://h/x", Dir: got}).Check() != nil {
			t.Errorf("DirFor(%q) = %q, which Check refuses", in, got)
		}
	}
}
