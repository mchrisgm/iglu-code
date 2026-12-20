package packages

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func reg(id, eco, url string) Registry {
	return Registry{ID: id, Name: id, Ecosystem: eco, URL: url, Enabled: true}
}

func filesByPath(fs []File) map[string]string {
	out := map[string]string{}
	for _, f := range fs {
		out[f.Path] = f.Content
	}
	return out
}

func TestGenerateWritesEachPackageManagersFile(t *testing.T) {
	regs := []Registry{
		reg("pypi-main", "pip", "https://nexus.firm.example/repository/pypi/simple/"),
		reg("pypi-ml", "pip", "http://ml.firm.example:8081/simple/"),
		reg("npm-main", "npm", "https://nexus.firm.example/repository/npm/"),
		reg("npm-firm", "npm", "https://npm.firm.example/"),
		reg("deb", "apt", "https://apt.firm.example/debian"),
		reg("conda", "conda", "https://conda.firm.example/main"),
		reg("mvn", "maven", "https://nexus.firm.example/repository/maven/"),
		reg("grd", "gradle", "https://nexus.firm.example/repository/gradle/"),
		reg("nuget", "nuget", "https://nexus.firm.example/repository/nuget/index.json"),
		reg("goproxy", "go", "https://goproxy.firm.example/"),
		reg("crates", "cargo", "https://crates.firm.example/index/"),
		reg("cran", "cran", "https://cran.firm.example/"),
		reg("vsx", "openvsx", "https://openvsx.firm.example/"),
		{ID: "off", Ecosystem: "pip", URL: "https://off.example/simple/", Enabled: false},
	}
	regs[1].TrustedHost = true
	p := Profile{Name: "Data\nscience", Version: 3, Entries: map[string][]string{
		"pip": {"pypi-main", "off", "pypi-ml"}, "npm": {"npm-main"}, "apt": {"deb"}, "conda": {"conda"},
		"maven": {"mvn"}, "gradle": {"grd"}, "nuget": {"nuget"}, "go": {"goproxy"}, "cargo": {"crates"},
		"cran": {"cran"}, "openvsx": {"vsx"},
	}, Options: map[string]map[string]any{
		"pip":   {"timeout": 30.0, "require_hashes": true},
		"npm":   {"fund": false, "ignore_scripts": true, "scopes": map[string]any{"@firm": "npm-firm"}},
		"conda": {"channel_alias": "https://conda.firm.example", "custom_channels": map[string]any{"bio": "https://conda.firm.example/bio"}},
		"go":    {"goprivate": "dev.azure.com/firm/*"},
	}}
	files := filesByPath(Generate([]Profile{p}, regs, nil))

	header := "# Managed by Iglu, profile Data science v3. Edits will be overwritten.\n"
	want := map[string]string{
		"/etc/pip.conf": header + "[global]\nindex-url = https://nexus.firm.example/repository/pypi/simple/\n" +
			"extra-index-url =\n    http://ml.firm.example:8081/simple/\ntrusted-host =\n    ml.firm.example:8081\n" +
			"timeout = 30\n\n[install]\nrequire-hashes = true\n",
		"/etc/uv/uv.toml": header + "allow-insecure-host = [\"ml.firm.example:8081\"]\n\n" +
			"[[index]]\nname = \"pypi-ml\"\nurl = \"http://ml.firm.example:8081/simple/\"\n\n" +
			"[[index]]\nname = \"pypi-main\"\nurl = \"https://nexus.firm.example/repository/pypi/simple/\"\ndefault = true\n",
		"/etc/npmrc": header + "registry=https://nexus.firm.example/repository/npm/\n@firm:registry=https://npm.firm.example/\n" +
			"fund=false\nignore-scripts=true\n",
		"/etc/apt/sources.list.d/iglu.sources": header + "Types: deb\nURIs: https://apt.firm.example/debian\nSuites: bookworm\nComponents: main\n",
		"/etc/conda/.condarc": header + "channels:\n  - \"https://conda.firm.example/main\"\nchannel_alias: \"https://conda.firm.example\"\n" +
			"custom_channels:\n  \"bio\": \"https://conda.firm.example/bio\"\n",
		"/etc/profile.d/iglu-go.sh":    header + "export GOPROXY='https://goproxy.firm.example/'\nexport GOPRIVATE='dev.azure.com/firm/*'\n",
		"/.cargo/config.toml":          header + "[source.crates-io]\nreplace-with = \"iglu\"\n\n[source.iglu]\nregistry = \"sparse+https://crates.firm.example/index/\"\n",
		"/usr/lib/R/etc/Rprofile.site": header + "local(options(repos = c(CRAN = \"https://cran.firm.example/\")))\n",
		"/etc/iglu/packages.env": header + "NPM_CONFIG_GLOBALCONFIG='/etc/npmrc'\nGOPROXY='https://goproxy.firm.example/'\nGOPRIVATE='dev.azure.com/firm/*'\n" +
			"EXTENSIONS_GALLERY='{\"serviceUrl\":\"https://openvsx.firm.example/vscode/gallery\",\"itemUrl\":\"https://openvsx.firm.example/vscode/item\",\"latestUrlTemplate\":\"https://openvsx.firm.example/vscode/gallery/{publisher}/{name}/latest\"}'\n",
	}
	for path, content := range want {
		if files[path] != content {
			t.Errorf("%s =\n%s\nwant\n%s", path, files[path], content)
		}
	}
	for path, has := range map[string][]string{
		"/etc/maven/settings.xml":            {"<!-- Managed by Iglu", "<mirrorOf>*</mirrorOf>", "<url>https://nexus.firm.example/repository/maven/</url>"},
		agentapi.GradleInit:                  {"// Managed by Iglu", "'https://nexus.firm.example/repository/gradle/'"},
		"/etc/opt/NuGet/Config/NuGet.Config": {"<!-- Managed by Iglu", "<clear />", `<add key="nuget" value="https://nexus.firm.example/repository/nuget/index.json" />`},
	} {
		for _, s := range has {
			if !strings.Contains(files[path], s) {
				t.Errorf("%s lacks %q:\n%s", path, s, files[path])
			}
		}
	}
	for path := range files {
		if !slices.Contains(agentapi.PackagePaths, path) {
			t.Errorf("the agent would refuse %s", path)
		}
	}
	if len(files) != len(want)+3 {
		t.Errorf("%d files, want %d", len(files), len(want)+3)
	}
	if strings.Contains(files["/etc/pip.conf"], "off.example") {
		t.Error("a disabled registry was written")
	}
}

func TestGenerateMergesProfilesAndEscapes(t *testing.T) {
	regs := []Registry{reg("a", "pip", "https://a.example/simple/"), reg("b", "pip", "https://b.example/simple/"),
		reg("m", "maven", "https://m.example/<x>&y/")}
	files := filesByPath(Generate([]Profile{
		{Name: "One", Version: 1, Entries: map[string][]string{"pip": {"a"}, "maven": {"m"}}, Options: map[string]map[string]any{"pip": {"timeout": 5.0}}},
		{Name: "Two", Version: 2, Entries: map[string][]string{"pip": {"b", "a"}}, Options: map[string]map[string]any{"pip": {"timeout": 9.0}}},
	}, regs, nil))
	pip := files["/etc/pip.conf"]
	if !strings.HasPrefix(pip, "# Managed by Iglu, profiles One v1, Two v2.") || !strings.Contains(pip, "index-url = https://a.example/simple/\nextra-index-url =\n    https://b.example/simple/\n") || !strings.Contains(pip, "timeout = 5\n") {
		t.Errorf("merged pip.conf =\n%s", pip)
	}
	if !strings.Contains(files["/etc/maven/settings.xml"], "<url>https://m.example/&lt;x&gt;&amp;y/</url>") {
		t.Errorf("maven settings are not escaped:\n%s", files["/etc/maven/settings.xml"])
	}
	if got := Generate(nil, regs, nil); len(got) != 0 {
		t.Errorf("no profile wrote %d files", len(got))
	}
}

func TestGenerateInstallsTheCABundlesOfTheRegistriesUsed(t *testing.T) {
	root, _ := testCA(t, "Firm Root CA")
	issuing, _ := testCA(t, "Firm Issuing CA")
	other, _ := testCA(t, "Other CA")
	bundles := []CABundle{{ID: "firm", PEM: root + issuing}, {ID: "other", PEM: other}}
	pypi := reg("pypi", "pip", "https://nexus.firm.example/simple/")
	pypi.CABundle = "firm"
	npm := reg("npm-firm", "npm", "https://npm.firm.example/")
	npm.CABundle = "firm" // a second registry on the same bundle installs it once
	off := reg("off", "pip", "https://off.firm.example/simple/")
	off.CABundle, off.Enabled = "other", false
	p := Profile{Name: "Firm", Version: 1, Entries: map[string][]string{"pip": {"pypi", "off"}, "npm": {"npm-firm"}}}

	files := filesByPath(Generate([]Profile{p}, []Registry{pypi, npm, off}, bundles))
	if files["/usr/local/share/ca-certificates/iglu/firm-1.crt"] != root || files["/usr/local/share/ca-certificates/iglu/firm-2.crt"] != issuing {
		t.Errorf("the bundle's certificates, one per file: %v", slices.Sorted(maps.Keys(files)))
	}
	for path := range files {
		if strings.Contains(path, "other") {
			t.Errorf("a disabled registry's bundle was installed: %s", path)
		}
		if strings.HasPrefix(path, "/usr/local/share/ca-certificates/") && !agentapi.CAPath.MatchString(path) {
			t.Errorf("the agent would refuse %s", path)
		}
	}
	env := files["/etc/iglu/packages.env"]
	for _, v := range []string{"SSL_CERT_FILE=", "REQUESTS_CA_BUNDLE=", "PIP_CERT=", "NODE_EXTRA_CA_CERTS=", "CARGO_HTTP_CAINFO=", "CURL_CA_BUNDLE="} {
		if !strings.Contains(env, v+"'/etc/ssl/certs/ca-certificates.crt'\n") {
			t.Errorf("packages.env lacks %s:\n%s", v, env)
		}
	}

	// Without a bundle, no tool is pointed anywhere new.
	pypi.CABundle, npm.CABundle = "", ""
	if env := filesByPath(Generate([]Profile{p}, []Registry{pypi, npm}, bundles))["/etc/iglu/packages.env"]; strings.Contains(env, "SSL_CERT_FILE") {
		t.Errorf("no bundle, yet %s", env)
	}
}

// aptKey is a throwaway ed25519 public key made with gpg for these tests.
const aptKey = `-----BEGIN PGP PUBLIC KEY BLOCK-----

mDMEayfE0xYJKwYBBAHaRw8BAQdAFwgS7SySod6ppUk8UMOO2VNCDNyujO0ttMKG
ZwNwQuq0G0Zpcm0gYXB0IDxhcHRAZmlybS5leGFtcGxlPoiTBBMWCgA7FiEEpmKo
GH1PJgQfHX/dZl8uMpYgf/UFAmsnxNMCGwMFCwkIBwICIgIGFQoJCAsCBBYCAwEC
HgcCF4AACgkQZl8uMpYgf/VqsQEAvmofmehvCrsa62RsapA8WD0+ebzbXrObtqGZ
z7QwyMgBAP9bDCt2Y93U9Y8HP8w3gmHq63Rs+XeG7hKxSOzKQuYJ
=qbvD
-----END PGP PUBLIC KEY BLOCK-----
`

func TestGenerateWritesEachProfilesAptKey(t *testing.T) {
	regs := []Registry{reg("deb", "apt", "https://apt.firm.example/debian"), reg("deb-ml", "apt", "https://ml.firm.example/debian")}
	files := filesByPath(Generate([]Profile{
		{ID: "firm", Name: "Firm", Version: 1, Entries: map[string][]string{"apt": {"deb"}}, Options: map[string]map[string]any{"apt": {"signing_key": aptKey}}},
		{ID: "ml", Name: "ML", Version: 1, Entries: map[string][]string{"apt": {"deb-ml"}}, Options: map[string]map[string]any{"apt": {"signing_key": aptKey}}},
	}, regs, nil))
	for _, path := range []string{"/etc/apt/keyrings/iglu-firm.asc", "/etc/apt/keyrings/iglu-ml.asc"} {
		if files[path] != aptKey || !agentapi.AptKeyPath.MatchString(path) {
			t.Errorf("%s =\n%s", path, files[path])
		}
	}
	sources := files["/etc/apt/sources.list.d/iglu.sources"]
	if strings.Count(sources, "Signed-By: /etc/apt/keyrings/iglu-firm.asc /etc/apt/keyrings/iglu-ml.asc\n") != 2 {
		t.Errorf("each stanza should name both keys:\n%s", sources)
	}

	// A key without an apt registry to use it is not written.
	files = filesByPath(Generate([]Profile{{ID: "firm", Name: "Firm", Version: 1, Entries: map[string][]string{"pip": {"p"}},
		Options: map[string]map[string]any{"apt": {"signing_key": aptKey}}}}, []Registry{reg("p", "pip", "https://p.example/simple/")}, nil))
	for path := range files {
		if strings.HasPrefix(path, "/etc/apt/") {
			t.Errorf("wrote %s", path)
		}
	}

	if !fits(kindKey, aptKey, nil) || fits(kindKey, strings.ReplaceAll(aptKey, "PUBLIC", "PRIVATE"), nil) || fits(kindKey, 1.0, nil) {
		t.Error("the signing key option takes only an armored public key")
	}
}
