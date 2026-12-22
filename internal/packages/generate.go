package packages

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// File is one configuration file the agent writes into an igloo (§9.3):
// root-owned, mode 0644, replacing what was there.
type File struct {
	Path, Content string
	// Link, when set, makes Path a symbolic link to a credential file on
	// tmpfs (Credentials) instead of a file: for settings that hold their
	// credentials inline, which a world-readable file must not.
	Link string
}

// plan is what a set of profiles asks of one igloo: per package manager,
// the enabled registries in order (primary first) and the options, the
// first profile to set an option winning.
type plan struct {
	header  string
	aptKeys []File // a profile's apt signing key each
	entries map[string][]Registry
	options map[string]map[string]any
	byID    map[string]Registry
}

// Generate renders the system-wide file for each package manager the
// profiles give an enabled registry, plus /etc/iglu/packages.env with the
// variables some tools need (code-server's unit and login shells read it).
// It is pure, so the admin preview shows exactly what the agent writes.
// The CA bundles of the registries used go into the system trust store,
// one certificate per file, and the tools that keep their own trust are
// pointed at it (§9.1). The credential files themselves are Credentials'.
func Generate(profiles []Profile, registries []Registry, bundles []CABundle) []File {
	p := newPlan(profiles, registries)
	if p.header == "" {
		return nil
	}
	var files []File
	var env []string
	add := func(path, comment, body string) {
		files = append(files, File{Path: path, Content: comment + body})
	}
	hash := "# " + p.header + "\n"
	if rs := p.entries["pip"]; len(rs) > 0 {
		add("/etc/pip.conf", hash, p.pipConf(rs))
		add("/etc/uv/uv.toml", hash, uvToml(rs))
	}
	if rs := p.entries["npm"]; len(rs) > 0 {
		add("/etc/npmrc", hash, p.npmrc(rs))
		env = append(env, "NPM_CONFIG_GLOBALCONFIG='/etc/npmrc'")
	}
	if rs := p.entries["apt"]; len(rs) > 0 {
		add("/etc/apt/sources.list.d/iglu.sources", hash, p.aptSources(rs))
		files = append(files, p.aptKeys...)
		if len(p.authed("apt")) > 0 {
			files = append(files, File{Path: agentapi.AptAuth, Link: agentapi.CredsDir + "/apt"})
		}
	}
	if rs := p.entries["conda"]; len(rs) > 0 {
		add("/etc/conda/.condarc", hash, p.condarc(rs))
	}
	if rs := p.entries["maven"]; len(rs) > 0 {
		if len(p.primaryNeeds("maven")) > 0 {
			files = append(files, File{Path: "/etc/maven/settings.xml", Link: agentapi.CredsDir + "/maven"})
		} else {
			add("/etc/maven/settings.xml", "<!-- "+p.header+" -->\n", mavenSettings(rs[0], p.text("maven", "mirror_of", "*"), ""))
		}
	}
	if rs := p.entries["gradle"]; len(rs) > 0 {
		add(agentapi.GradleInit, "// "+p.header+"\n", gradleInit(rs[0], p.text("gradle", "mirror_of", "*")))
	}
	if rs := p.entries["nuget"]; len(rs) > 0 {
		if len(p.authed("nuget")) > 0 {
			files = append(files, File{Path: "/etc/opt/NuGet/Config/NuGet.Config", Link: agentapi.CredsDir + "/nuget"})
		} else {
			add("/etc/opt/NuGet/Config/NuGet.Config", "<!-- "+p.header+" -->\n", nugetConfig(rs, ""))
		}
	}
	if rs := p.entries["go"]; len(rs) > 0 {
		vars := p.goVars(rs)
		var sh strings.Builder
		for _, v := range vars {
			sh.WriteString("export " + v + "\n")
		}
		add("/etc/profile.d/iglu-go.sh", hash, sh.String())
		env = append(env, vars...)
	}
	if rs := p.entries["cargo"]; len(rs) > 0 {
		// shortcut: the primary registry replaces crates.io; a second one is
		// not written, because cargo takes one replacement per source.
		add("/.cargo/config.toml", hash, cargoConfig(rs[0]))
	}
	if rs := p.entries["cran"]; len(rs) > 0 {
		add("/usr/lib/R/etc/Rprofile.site", hash, cranProfile(rs))
	}
	if rs := p.entries["openvsx"]; len(rs) > 0 {
		base := strings.TrimRight(rs[0].URL, "/")
		gallery, _ := json.Marshal(struct {
			ServiceURL string `json:"serviceUrl"`
			ItemURL    string `json:"itemUrl"`
			Latest     string `json:"latestUrlTemplate"`
		}{base + "/vscode/gallery", base + "/vscode/item", base + "/vscode/gallery/{publisher}/{name}/latest"})
		env = append(env, "EXTENSIONS_GALLERY="+single(string(gallery)))
	}
	// The credential files (Credentials) sit on tmpfs, outside the tools' usual places.
	if len(p.netrcNeeds()) > 0 {
		env = append(env, "NETRC='"+agentapi.CredsDir+"/netrc'")
	}
	if len(p.npmNeeds()) > 0 {
		env = append(env, "NPM_CONFIG_USERCONFIG='"+agentapi.CredsDir+"/npmrc'")
	}
	if certs := p.certificates(bundles); len(certs) > 0 {
		files = append(files, certs...)
		// update-ca-certificates rebuilds this file; the variables reach tools
		// that would otherwise trust only their own list (Python, Node, cargo).
		for _, v := range []string{"SSL_CERT_FILE", "REQUESTS_CA_BUNDLE", "PIP_CERT", "CURL_CA_BUNDLE", "NODE_EXTRA_CA_CERTS", "CARGO_HTTP_CAINFO"} {
			env = append(env, v+"='"+systemTrust+"'")
		}
	}
	if len(env) > 0 {
		add("/etc/iglu/packages.env", hash, strings.Join(env, "\n")+"\n")
	}
	return files
}

// newPlan gathers what the profiles ask; its header is empty without any.
func newPlan(profiles []Profile, registries []Registry) plan {
	p := plan{entries: map[string][]Registry{}, options: map[string]map[string]any{}, byID: map[string]Registry{}}
	for _, r := range registries {
		p.byID[r.ID] = r
	}
	var names []string
	for _, pr := range profiles {
		names = append(names, fmt.Sprintf("%s v%d", strings.Join(strings.FieldsFunc(pr.Name, isControl), " "), pr.Version))
		if key, ok := pr.Options["apt"]["signing_key"].(string); ok {
			p.aptKeys = append(p.aptKeys, File{Path: agentapi.AptKeyDir + "iglu-" + pr.ID + ".asc", Content: key})
		}
		for _, eco := range Ecosystems {
			for _, id := range pr.Entries[eco] {
				if r, ok := p.byID[id]; ok && r.Enabled && !slices.ContainsFunc(p.entries[eco], func(e Registry) bool { return e.ID == id }) {
					p.entries[eco] = append(p.entries[eco], r)
				}
			}
			for k, v := range pr.Options[eco] {
				if p.options[eco] == nil {
					p.options[eco] = map[string]any{}
				}
				if _, set := p.options[eco][k]; !set {
					p.options[eco][k] = v
				}
			}
		}
	}
	if len(names) == 0 {
		return p
	}
	word := "profile"
	if len(names) > 1 {
		word = "profiles"
	}
	p.header = fmt.Sprintf("Managed by Iglu, %s %s. Edits will be overwritten.", word, strings.Join(names, ", "))
	return p
}

// systemTrust is the trust store's bundle on Debian and Ubuntu.
const systemTrust = "/etc/ssl/certs/ca-certificates.crt"

// certificates are the files for the CA bundles of the registries the plan
// uses, entries and npm scopes alike: one certificate per file, because
// openssl rehash reads only the first certificate of a file.
func (p plan) certificates(bundles []CABundle) []File {
	used := map[string]bool{}
	for _, rs := range p.entries {
		for _, r := range rs {
			used[r.CABundle] = true
		}
	}
	if scopes, ok := p.options["npm"]["scopes"].(map[string]any); ok {
		for _, id := range scopes {
			if r, ok := p.byID[fmt.Sprint(id)]; ok && r.Enabled {
				used[r.CABundle] = true
			}
		}
	}
	return certificateFiles(used, bundles)
}

// CertificateFiles are the trust store files of the bundles with these ids,
// for what needs a CA without using a registry: a data source (§8.1).
func CertificateFiles(ids []string, bundles []CABundle) []File {
	used := map[string]bool{}
	for _, id := range ids {
		used[id] = true
	}
	return certificateFiles(used, bundles)
}

func certificateFiles(used map[string]bool, bundles []CABundle) []File {
	var files []File
	for _, b := range bundles {
		if !used[b.ID] {
			continue
		}
		n := 0
		for rest := []byte(b.PEM); ; {
			var block *pem.Block
			if block, rest = pem.Decode(rest); block == nil {
				break
			}
			n++
			files = append(files, File{Path: fmt.Sprintf("%s%s-%d.crt", agentapi.CADir, b.ID, n), Content: string(pem.EncodeToMemory(block))})
		}
	}
	return files
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

// text is a text option, or def when the profiles leave it unset.
func (p plan) text(eco, key, def string) string {
	if s, ok := p.options[eco][key].(string); ok {
		return s
	}
	return def
}

// hostPort is the host (with any port) a trusted-host setting names.
func hostPort(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

func (p plan) pipConf(rs []Registry) string {
	var b strings.Builder
	b.WriteString("[global]\nindex-url = " + rs[0].URL + "\n")
	list := func(key string, values []string) {
		if len(values) > 0 {
			b.WriteString(key + " =\n    " + strings.Join(values, "\n    ") + "\n")
		}
	}
	var extra, trusted []string
	for i, r := range rs {
		if i > 0 {
			extra = append(extra, r.URL)
		}
		if r.TrustedHost {
			trusted = append(trusted, hostPort(r.URL))
		}
	}
	list("extra-index-url", extra)
	list("trusted-host", trusted)
	o := p.options["pip"]
	for _, k := range []string{"timeout", "retries", "no_binary", "only_binary"} {
		if v, ok := o[k]; ok {
			fmt.Fprintf(&b, "%s = %v\n", strings.ReplaceAll(k, "_", "-"), v)
		}
	}
	if o["require_hashes"] == true {
		b.WriteString("\n[install]\nrequire-hashes = true\n")
	}
	return b.String()
}

// uvToml lists the extra indexes first and marks the primary the default,
// which uv consults last, as pip does with its extra-index-url.
func uvToml(rs []Registry) string {
	var b strings.Builder
	var insecure []string
	for _, r := range rs {
		if r.TrustedHost {
			insecure = append(insecure, quote(hostPort(r.URL)))
		}
	}
	if len(insecure) > 0 {
		b.WriteString("allow-insecure-host = [" + strings.Join(insecure, ", ") + "]\n")
	}
	for _, r := range append(slices.Clone(rs[1:]), rs[0]) {
		b.WriteString("\n[[index]]\nname = " + quote(r.ID) + "\nurl = " + quote(r.URL) + "\n")
		if r.ID == rs[0].ID {
			b.WriteString("default = true\n")
		}
	}
	return b.String()
}

func (p plan) npmrc(rs []Registry) string {
	var b strings.Builder
	b.WriteString("registry=" + rs[0].URL + "\n")
	o := p.options["npm"]
	if scopes, ok := o["scopes"].(map[string]any); ok {
		for _, scope := range sortedKeys(scopes) {
			if r, ok := p.byID[scopes[scope].(string)]; ok && r.Enabled {
				b.WriteString(scope + ":registry=" + r.URL + "\n")
			}
		}
	}
	for _, k := range []string{"strict_ssl", "always_auth", "audit", "fund", "ignore_scripts"} {
		if v, ok := o[k]; ok {
			fmt.Fprintf(&b, "%s=%v\n", strings.ReplaceAll(k, "_", "-"), v)
		}
	}
	return b.String()
}

// aptSources is a deb822 stanza per registry. The default suite is the
// base template's Debian 12 (§29). With signing keys, each stanza trusts
// all of them: apt takes several keyrings in Signed-By, and every key came
// from an admin.
func (p plan) aptSources(rs []Registry) string {
	signedBy := ""
	if len(p.aptKeys) > 0 {
		paths := make([]string, len(p.aptKeys))
		for i, k := range p.aptKeys {
			paths[i] = k.Path
		}
		signedBy = "Signed-By: " + strings.Join(paths, " ") + "\n"
	}
	stanzas := make([]string, len(rs))
	for i, r := range rs {
		stanzas[i] = "Types: deb\nURIs: " + r.URL + "\nSuites: " + p.text("apt", "suite", "bookworm") + "\nComponents: " + p.text("apt", "components", "main") + "\n" + signedBy
	}
	return strings.Join(stanzas, "\n")
}

func (p plan) condarc(rs []Registry) string {
	var b strings.Builder
	b.WriteString("channels:\n")
	for _, r := range rs {
		b.WriteString("  - " + quote(r.URL) + "\n")
	}
	o := p.options["conda"]
	if s, ok := o["channel_alias"].(string); ok {
		b.WriteString("channel_alias: " + quote(s) + "\n")
	}
	if l, ok := o["default_channels"].([]any); ok {
		b.WriteString("default_channels:\n")
		for _, c := range l {
			b.WriteString("  - " + quote(c.(string)) + "\n")
		}
	}
	if m, ok := o["custom_channels"].(map[string]any); ok {
		b.WriteString("custom_channels:\n")
		for _, k := range sortedKeys(m) {
			b.WriteString("  " + quote(k) + ": " + quote(m[k].(string)) + "\n")
		}
	}
	return b.String()
}

// shortcut: maven and gradle use the primary registry as the one mirror;
// a second one is ignored until someone needs a repository list.
// servers is the <servers> element with the mirror's credentials, if any.
func mavenSettings(r Registry, mirrorOf, servers string) string {
	return "<settings xmlns=\"http://maven.apache.org/SETTINGS/1.2.0\">\n  <mirrors>\n    <mirror>\n" +
		"      <id>iglu-" + esc(r.ID) + "</id>\n      <mirrorOf>" + esc(mirrorOf) + "</mirrorOf>\n      <url>" + esc(r.URL) + "</url>\n" +
		"    </mirror>\n  </mirrors>\n" + servers + "</settings>\n"
}

// gradleInit points every project's repositories at the mirror: with
// mirrorOf "*" it drops every other Maven repository, otherwise only those
// it names (comma-separated repository names, as in Maven).
func gradleInit(r Registry, mirrorOf string) string {
	names := make([]string, 0)
	for _, n := range strings.Split(mirrorOf, ",") {
		names = append(names, groovy(strings.TrimSpace(n)))
	}
	mirror := "    repos.maven { url igluMirror }\n"
	creds := ""
	if r.Auth != "none" && r.Auth != "" {
		// The credentials sit on tmpfs (Credentials), read at each build so
		// a rotated secret needs no new init script.
		creds = "def igluCreds = new File(" + groovy(agentapi.CredsDir+"/gradle") + ")\n"
		mirror = "    repos.maven {\n        url igluMirror\n        if (igluCreds.canRead()) {\n" +
			"            def p = new Properties()\n            igluCreds.withInputStream { p.load(it) }\n" +
			"            credentials {\n                username = p.getProperty('username')\n                password = p.getProperty('password')\n            }\n" +
			"        }\n    }\n"
	}
	return "def igluMirror = " + groovy(r.URL) + "\ndef igluMirrorOf = [" + strings.Join(names, ", ") + "]\n" + creds +
		"def igluRepos = { RepositoryHandler repos ->\n" +
		"    repos.all { ArtifactRepository repo ->\n" +
		"        if (repo instanceof MavenArtifactRepository && repo.url.toString() != igluMirror && (igluMirrorOf.contains('*') || igluMirrorOf.contains(repo.name))) {\n" +
		"            repos.remove(repo)\n        }\n    }\n" +
		mirror + "}\n" +
		"beforeSettings { settings -> igluRepos(settings.pluginManagement.repositories) }\n" +
		"allprojects {\n    igluRepos(buildscript.repositories)\n    igluRepos(repositories)\n}\n"
}

// cargoConfig replaces crates.io with the registry. One with credentials is
// a named registry, as only those take a credential provider; the provider
// prints the token from tmpfs (Credentials) at each use.
func cargoConfig(r Registry) string {
	head := "[source.crates-io]\nreplace-with = \"iglu\"\n\n"
	if r.Auth == "none" || r.Auth == "" {
		return head + "[source.iglu]\nregistry = " + quote("sparse+"+r.URL) + "\n"
	}
	return head + "[registries.iglu]\nindex = " + quote("sparse+"+r.URL) + "\ncredential-provider = " + quote("cargo:token-from-stdout cat "+agentapi.CredsDir+"/cargo") + "\n"
}

// creds is the <packageSourceCredentials> element, if any.
func nugetConfig(rs []Registry, creds string) string {
	var b strings.Builder
	b.WriteString("<configuration>\n  <packageSources>\n    <clear />\n")
	for _, r := range rs {
		b.WriteString("    <add key=\"" + esc(r.ID) + "\" value=\"" + esc(r.URL) + "\" />\n")
	}
	b.WriteString("  </packageSources>\n" + creds + "</configuration>\n")
	return b.String()
}

// goVars are the Go variables, shell- and EnvironmentFile-quoted. GOPROXY
// falls through the registries in order and never goes direct.
func (p plan) goVars(rs []Registry) []string {
	urls := make([]string, len(rs))
	for i, r := range rs {
		urls[i] = r.URL
	}
	vars := []string{"GOPROXY=" + single(strings.Join(urls, ","))}
	for _, k := range []string{"gonosumdb", "goprivate", "goflags"} {
		if s, ok := p.options["go"][k].(string); ok {
			vars = append(vars, strings.ToUpper(k)+"="+single(s))
		}
	}
	return vars
}

func cranProfile(rs []Registry) string {
	repos := make([]string, len(rs))
	for i, r := range rs {
		name := "CRAN"
		if i > 0 {
			name = fmt.Sprintf("IGLU%d", i+1)
		}
		repos[i] = name + " = " + quote(r.URL)
	}
	return "local(options(repos = c(" + strings.Join(repos, ", ") + ")))\n"
}

// quote is a JSON string, which TOML, YAML and R read the same way.
func quote(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// single single-quotes s for sh and systemd's EnvironmentFile; neither
// has an escape inside single quotes, so a quote in a URL is percent-encoded
// and option text cannot hold one (goText).
func single(s string) string { return "'" + strings.ReplaceAll(s, "'", "%27") + "'" }

func groovy(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
