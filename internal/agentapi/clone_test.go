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
