package packages

import (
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
	files := filesByPath(Generate([]Profile{p}, regs))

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
		"/etc/cargo/config.toml":       header + "[source.crates-io]\nreplace-with = \"iglu\"\n\n[source.iglu]\nregistry = \"sparse+https://crates.firm.example/index/\"\n",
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
		"/etc/maven/settings.xml":        {"<!-- Managed by Iglu", "<mirrorOf>*</mirrorOf>", "<url>https://nexus.firm.example/repository/maven/</url>"},
		"/etc/gradle/init.d/iglu.gradle": {"// Managed by Iglu", "'https://nexus.firm.example/repository/gradle/'"},
		"/etc/nuget/NuGet.Config":        {"<!-- Managed by Iglu", "<clear />", `<add key="nuget" value="https://nexus.firm.example/repository/nuget/index.json" />`},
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
	}, regs))
	pip := files["/etc/pip.conf"]
	if !strings.HasPrefix(pip, "# Managed by Iglu, profiles One v1, Two v2.") || !strings.Contains(pip, "index-url = https://a.example/simple/\nextra-index-url =\n    https://b.example/simple/\n") || !strings.Contains(pip, "timeout = 5\n") {
		t.Errorf("merged pip.conf =\n%s", pip)
	}
	if !strings.Contains(files["/etc/maven/settings.xml"], "<url>https://m.example/&lt;x&gt;&amp;y/</url>") {
		t.Errorf("maven settings are not escaped:\n%s", files["/etc/maven/settings.xml"])
	}
	if got := Generate(nil, regs); len(got) != 0 {
		t.Errorf("no profile wrote %d files", len(got))
	}
}
