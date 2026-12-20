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

func TestGradleAndCargoReadTheirCredentialsFromTheirOwnFiles(t *testing.T) {
	regs := []Registry{
		authed(reg("grd", "gradle", "https://nexus.firm.example/repository/gradle/"), "basic", "nexus-gradle"),
		authed(reg("crates", "cargo", "https://crates.firm.example/index/"), "bearer", "crates-token"),
		authed(reg("crates-basic", "cargo", "https://crates2.firm.example/index/"), "basic", "crates-basic"),
	}
	p := Profile{Name: "Build", Version: 1, Entries: map[string][]string{"gradle": {"grd"}, "cargo": {"crates"}}}
	files := filesByPath(Generate([]Profile{p}, regs, nil))
	init := files[agentapi.GradleInit]
	if !strings.Contains(init, "new File('"+agentapi.CredsDir+"/gradle')") || !strings.Contains(init, "credentials {") {
		t.Errorf("init script does not read the credentials:\n%s", init)
	}
	if want := "[source.crates-io]\nreplace-with = \"iglu\"\n\n[registries.iglu]\nindex = \"sparse+https://crates.firm.example/index/\"\n" +
		"credential-provider = \"cargo:token-from-stdout cat " + agentapi.CredsDir + "/cargo\"\n"; !strings.HasSuffix(files["/.cargo/config.toml"], want) {
		t.Errorf("cargo config =\n%s\nwant suffix\n%s", files["/.cargo/config.toml"], want)
	}

	creds, problems := Credentials([]Profile{p}, regs, map[string]string{"grd": `svc:p\w=rd`, "crates": "tok-123"})
	got := credsByName(creds)
	if want := "# Managed by Iglu, profile Build v1. Edits will be overwritten.\nusername=svc\npassword=p\\\\w=rd\n"; got["gradle"] != want || len(problems) != 0 {
		t.Errorf("gradle = %q, problems %v", got["gradle"], problems)
	}
	if got := propEscape("pä😀"); got != `p\u00e4\ud83d\ude00` {
		t.Errorf("propEscape = %s", got)
	}
	// cargo sends the file as the Authorization header, so it holds the token alone.
	if got["cargo"] != "tok-123" {
		t.Errorf("cargo = %q", got["cargo"])
	}
	p.Entries["cargo"] = []string{"crates-basic"}
	creds, _ = Credentials([]Profile{p}, regs, map[string]string{"grd": "svc:pw", "crates-basic": "ann:secret"})
	if got := credsByName(creds); got["cargo"] != "Basic YW5uOnNlY3JldA==" {
		t.Errorf("basic cargo = %q", got["cargo"])
	}
	// Gradle takes user and password only.
	regs[0] = authed(regs[0], "bearer", "nexus-gradle")
	if _, problems = Credentials([]Profile{p}, regs, map[string]string{"grd": "tok"}); problems["grd"] == nil {
		t.Errorf("a bearer gradle registry was accepted")
	}
	if strings.Contains(filesByPath(Generate([]Profile{{Name: "Open", Version: 1, Entries: map[string][]string{"cargo": {"x"}, "gradle": {"y"}}}},
		[]Registry{reg("x", "cargo", "https://x.example/"), reg("y", "gradle", "https://y.example/")}, nil))["/.cargo/config.toml"], "credential-provider") {
		t.Errorf("an open cargo registry got a credential provider")
	}
}

func TestMavenAndNuGetSettingsWithCredentialsMoveToTmpfs(t *testing.T) {
	regs := []Registry{
		authed(reg("mvn", "maven", "https://nexus.firm.example/repository/maven/"), "basic", "nexus-maven"),
		authed(reg("1nuget", "nuget", "https://nexus.firm.example/repository/nuget/index.json"), "basic", "nexus-nuget"),
		reg("nuget-open", "nuget", "https://api.nuget.org/v3/index.json"),
	}
	p := Profile{Name: "Dotnet", Version: 1, Entries: map[string][]string{"maven": {"mvn"}, "nuget": {"1nuget", "nuget-open"}}}
	byPath := map[string]File{}
	for _, f := range Generate([]Profile{p}, regs, nil) {
		byPath[f.Path] = f
	}
	// Both files would hold the secret, so the system path links to the copy on tmpfs.
	if f := byPath["/etc/maven/settings.xml"]; f.Link != agentapi.CredsDir+"/maven" || f.Content != "" {
		t.Errorf("maven settings = %+v", f)
	}
	if f := byPath["/etc/opt/NuGet/Config/NuGet.Config"]; f.Link != agentapi.CredsDir+"/nuget" || f.Content != "" {
		t.Errorf("nuget config = %+v", f)
	}

	creds, problems := Credentials([]Profile{p}, regs, map[string]string{"mvn": "svc:p<&>w", "1nuget": "ann:tok"})
	got := credsByName(creds)
	if len(problems) != 0 {
		t.Errorf("problems %v", problems)
	}
	for _, want := range []string{"<!-- Managed by Iglu, profile Dotnet v1.", "<mirrorOf>*</mirrorOf>", "<servers>\n    <server>\n      <id>iglu-mvn</id>\n      <username>svc</username>\n      <password>p&lt;&amp;&gt;w</password>"} {
		if !strings.Contains(got["maven"], want) {
			t.Errorf("maven lacks %q:\n%s", want, got["maven"])
		}
	}
	// An element name may not start with a digit; NuGet decodes _x0031_ back to 1.
	for _, want := range []string{`<add key="nuget-open" value="https://api.nuget.org/v3/index.json" />`,
		"<packageSourceCredentials>\n    <_x0031_nuget>\n      <add key=\"Username\" value=\"ann\" />\n      <add key=\"ClearTextPassword\" value=\"tok\" />\n    </_x0031_nuget>"} {
		if !strings.Contains(got["nuget"], want) {
			t.Errorf("nuget lacks %q:\n%s", want, got["nuget"])
		}
	}
	// Without a value the files still hold the mirror and sources, just no credentials.
	creds, problems = Credentials([]Profile{p}, regs, nil)
	got = credsByName(creds)
	if !strings.Contains(got["maven"], "<mirrorOf>") || strings.Contains(got["maven"], "<servers>") || !strings.Contains(got["nuget"], "nuget-open") || problems["mvn"] == nil {
		t.Errorf("no values: %q, %v", got, problems)
	}
	if masked := credsByName(MaskedCredentials([]Profile{p}, regs)); !strings.Contains(masked["maven"], "<password>********</password>") {
		t.Errorf("masked maven:\n%s", masked["maven"])
	}
}

func TestAptCredentialsGoToAuthConfDOnTmpfsWithoutAComment(t *testing.T) {
	regs := []Registry{
		authed(reg("deb", "apt", "https://nexus.firm.example/repository/debian/"), "basic", "nexus-deb"),
		authed(reg("deb-int", "apt", "http://apt.internal.example:8081/debian"), "netrc", "apt-netrc"),
		authed(reg("deb-tok", "apt", "https://tok.firm.example/debian"), "bearer", "apt-tok"),
		reg("deb-open", "apt", "https://deb.debian.org/debian"),
	}
	p := Profile{Name: "Debian", Version: 2, Entries: map[string][]string{"apt": {"deb", "deb-int", "deb-tok", "deb-open"}}}
	var link File
	for _, f := range Generate([]Profile{p}, regs, nil) {
		if f.Path == "/etc/apt/auth.conf.d/iglu.conf" {
			link = f
		}
	}
	if link.Link != agentapi.CredsDir+"/apt" || link.Content != "" {
		t.Fatalf("auth.conf.d file = %+v", link)
	}
	if ids := len(CredentialNeeds([]Profile{p}, regs)); ids != 3 {
		t.Errorf("needs %d registries, want the 3 with auth", ids)
	}

	creds, problems := Credentials([]Profile{p}, regs, map[string]string{
		"deb": "svc:pw", "deb-int": "machine http://apt.internal.example:8081/debian login ann password tok\n", "deb-tok": "t0k",
	})
	got := credsByName(creds)["apt"]
	// apt reads every word as a token, comments included, so the file has
	// no header; the scheme lets an http registry match, and the path
	// keeps the entry to that repository.
	want := "machine https://nexus.firm.example/repository/debian login svc password pw\nmachine http://apt.internal.example:8081/debian login ann password tok\n"
	if got != want {
		t.Errorf("apt creds:\n%q\nwant\n%q", got, want)
	}
	if problems["deb-tok"] == nil || len(problems) != 1 {
		t.Errorf("problems %v: apt takes no bearer token", problems)
	}
	if masked := credsByName(MaskedCredentials([]Profile{p}, regs))["apt"]; !strings.Contains(masked, "login ******** password ********") {
		t.Errorf("masked apt:\n%s", masked)
	}

	// Without credentials there is nothing to link.
	for _, f := range Generate([]Profile{p}, []Registry{regs[3]}, nil) {
		if f.Path == "/etc/apt/auth.conf.d/iglu.conf" {
			t.Errorf("auth file without credentials: %+v", f)
		}
	}
}
