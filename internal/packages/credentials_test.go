package packages

import (
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func authed(r Registry, auth, secret string) Registry {
	r.Auth, r.SecretName = auth, secret
	return r
}

func credsByName(cs []agentapi.Cred) map[string]string {
	out := map[string]string{}
	for _, c := range cs {
		out[c.Name] = c.Content
	}
	return out
}

func TestCredentialsWriteNetrcAndNpmrcForTheRegistriesThatNeedThem(t *testing.T) {
	regs := []Registry{
		authed(reg("pypi", "pip", "https://nexus.firm.example:8443/repository/pypi/simple/"), "basic", "nexus-pypi"),
		reg("pypi-open", "pip", "https://mirror.firm.example/simple/"),
		authed(reg("goproxy", "go", "https://goproxy.firm.example/"), "netrc", "goproxy-netrc"),
		authed(reg("npm", "npm", "https://nexus.firm.example/repository/npm"), "bearer", "nexus-npm"),
		authed(reg("npm-firm", "npm", "https://npm.firm.example/"), "basic", "npm-firm"),
		authed(reg("conda", "conda", "https://conda.firm.example/main"), "bearer", "conda-token"),
		authed(reg("missing", "pip", "https://missing.firm.example/simple/"), "basic", "missing"),
	}
	p := Profile{Name: "Data", Version: 2, Entries: map[string][]string{
		"pip": {"pypi", "pypi-open", "missing"}, "go": {"goproxy"}, "npm": {"npm"}, "conda": {"conda"},
	}, Options: map[string]map[string]any{"npm": {"scopes": map[string]any{"@firm": "npm-firm"}}}}

	need := CredentialNeeds([]Profile{p}, regs)
	var ids []string
	for _, r := range need {
		ids = append(ids, r.ID)
	}
	if strings.Join(ids, ",") != "pypi,missing,conda,goproxy,npm,npm-firm" {
		t.Fatalf("needs %v", ids)
	}

	values := map[string]string{
		"pypi":     "svc-iglu:p@ss:word",
		"goproxy":  "machine goproxy.firm.example login svc password tok\n",
		"npm":      "npm-token",
		"npm-firm": "ann:secret",
		"conda":    "conda-token",
	}
	creds, problems := Credentials([]Profile{p}, regs, values)
	got := credsByName(creds)
	header := "# Managed by Iglu, profile Data v2. Edits will be overwritten.\n"
	if want := header + "machine nexus.firm.example login svc-iglu password p@ss:word\n" +
		"machine goproxy.firm.example login svc password tok\n"; got["netrc"] != want {
		t.Errorf("netrc =\n%s\nwant\n%s", got["netrc"], want)
	}
	if want := header + "//nexus.firm.example/repository/npm/:_authToken=npm-token\n" +
		"//npm.firm.example/:_auth=YW5uOnNlY3JldA==\n"; got["npmrc"] != want {
		t.Errorf("npmrc =\n%s\nwant\n%s", got["npmrc"], want)
	}
	// A bearer token has no netrc form, and a value never read gives nothing.
	if len(problems) != 2 || problems["conda"] == nil || problems["missing"] == nil {
		t.Errorf("problems %v", problems)
	}
	for _, e := range problems {
		if strings.Contains(e.Error(), "conda-token") {
			t.Errorf("a problem shows the value: %v", e)
		}
	}
}

func TestCredentialsRefuseValuesThatWouldBreakTheFile(t *testing.T) {
	regs := []Registry{
		authed(reg("a", "pip", "https://a.example/simple/"), "basic", "a"),
		authed(reg("b", "pip", "https://b.example/simple/"), "basic", "b"),
		authed(reg("c", "pip", "https://c.example/simple/"), "netrc", "c"),
		authed(reg("d", "npm", "https://d.example/"), "bearer", "d"),
	}
	p := Profile{Name: "P", Version: 1, Entries: map[string][]string{"pip": {"a", "b", "c"}, "npm": {"d"}}}
	creds, problems := Credentials([]Profile{p}, regs, map[string]string{
		"a": "no-colon", "b": "user:pass word", "c": "machine x\x00", "d": "tok\nregistry=https://evil.example/",
	})
	if len(problems) != 4 {
		t.Errorf("problems %v", problems)
	}
	got := credsByName(creds)
	// The files still go, empty but for the header, so the variables naming them point somewhere.
	if strings.Count(got["netrc"], "\n") != 1 || strings.Count(got["npmrc"], "\n") != 1 {
		t.Errorf("creds %q", got)
	}
}

func TestGeneratePointsTheToolsAtTheCredentialFilesOnlyWhenAuthIsUsed(t *testing.T) {
	open := Profile{Name: "Open", Version: 1, Entries: map[string][]string{"pip": {"p"}}}
	regs := []Registry{reg("p", "pip", "https://p.example/simple/"), authed(reg("n", "npm", "https://n.example/"), "bearer", "n")}
	env := filesByPath(Generate([]Profile{open}, regs, nil))["/etc/iglu/packages.env"]
	if strings.Contains(env, "NETRC") || strings.Contains(env, "USERCONFIG") {
		t.Errorf("open registries got credential variables: %q", env)
	}
	if creds, _ := Credentials([]Profile{open}, regs, nil); len(creds) != 0 {
		t.Errorf("open registries got credential files %v", creds)
	}
	closed := Profile{Name: "Closed", Version: 1, Entries: map[string][]string{"pip": {"p"}, "npm": {"n"}}}
	regs[0] = authed(regs[0], "basic", "p")
	env = filesByPath(Generate([]Profile{closed}, regs, nil))["/etc/iglu/packages.env"]
	for _, v := range []string{"NETRC='" + agentapi.CredsDir + "/netrc'", "NPM_CONFIG_USERCONFIG='" + agentapi.CredsDir + "/npmrc'"} {
		if !strings.Contains(env, v) {
			t.Errorf("packages.env lacks %s:\n%s", v, env)
		}
	}
}

func TestMaskedCredentialsShowTheFilesWithoutAnySecret(t *testing.T) {
	regs := []Registry{
		authed(reg("pypi", "pip", "https://nexus.firm.example/simple/"), "basic", "nexus-pypi"),
		authed(reg("goproxy", "go", "https://goproxy.firm.example/"), "netrc", "goproxy-netrc"),
		authed(reg("conda", "conda", "https://conda.firm.example/main"), "bearer", "conda-token"),
		authed(reg("npm", "npm", "https://nexus.firm.example/repository/npm"), "bearer", "nexus-npm"),
		authed(reg("npm-firm", "npm", "https://npm.firm.example/"), "basic", "npm-firm"),
	}
	p := Profile{Name: "Data", Version: 2, Entries: map[string][]string{"pip": {"pypi"}, "go": {"goproxy"}, "conda": {"conda"}, "npm": {"npm", "npm-firm"}}}
	got := credsByName(MaskedCredentials([]Profile{p}, regs))
	header := "# Managed by Iglu, profile Data v2. Edits will be overwritten.\n"
	if want := header + "machine nexus.firm.example login ******** password ********\n" +
		"# goproxy: the netrc lines from its secret goproxy-netrc\n" +
		"# conda: bearer gives no netrc entry; use basic or netrc for conda\n"; got["netrc"] != want {
		t.Errorf("netrc =\n%s\nwant\n%s", got["netrc"], want)
	}
	if want := header + "//nexus.firm.example/repository/npm/:_authToken=********\n" +
		"//npm.firm.example/:_auth=********\n"; got["npmrc"] != want {
		t.Errorf("npmrc =\n%s\nwant\n%s", got["npmrc"], want)
	}
}
