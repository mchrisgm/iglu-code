package packages

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf16"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// netrcEcosystems are the package managers that find their credentials in
// the file NETRC names: pip and uv (through requests and uv's own reader),
// conda (requests) and go.
var netrcEcosystems = []string{"pip", "conda", "go"}

// netrcNeeds are the registries with credentials whose tools read netrc.
func (p plan) netrcNeeds() []Registry {
	var out []Registry
	for _, eco := range netrcEcosystems {
		for _, r := range p.entries[eco] {
			if r.Auth != "none" && r.Auth != "" {
				out = append(out, r)
			}
		}
	}
	return out
}

// npmNeeds are the npm registries with credentials, entries then scopes.
func (p plan) npmNeeds() []Registry {
	var out []Registry
	seen := map[string]bool{}
	add := func(r Registry) {
		if r.Enabled && r.Auth != "none" && r.Auth != "" && !seen[r.ID] {
			seen[r.ID] = true
			out = append(out, r)
		}
	}
	for _, r := range p.entries["npm"] {
		add(r)
	}
	if scopes, ok := p.options["npm"]["scopes"].(map[string]any); ok {
		for _, scope := range sortedKeys(scopes) {
			if r, ok := p.byID[fmt.Sprint(scopes[scope])]; ok {
				add(r)
			}
		}
	}
	return out
}

// CredentialNeeds are the registries the profiles use whose credentials
// reach an igloo, so the caller knows which secrets in the store to read.
func CredentialNeeds(profiles []Profile, registries []Registry) []Registry {
	p := newPlan(profiles, registries)
	return append(append(append(p.netrcNeeds(), p.npmNeeds()...), p.primaryNeeds("gradle", "cargo", "maven")...), append(p.authed("nuget"), p.authed("apt")...)...)
}

// authed are an ecosystem's registries with credentials, for tools that
// use them all (NuGet, apt).
func (p plan) authed(eco string) []Registry {
	var out []Registry
	for _, r := range p.entries[eco] {
		if r.Auth != "none" && r.Auth != "" {
			out = append(out, r)
		}
	}
	return out
}

// primaryNeeds are the primary registries with credentials of package
// managers that use only their primary (gradle, cargo).
func (p plan) primaryNeeds(ecos ...string) []Registry {
	var out []Registry
	for _, eco := range ecos {
		if rs := p.entries[eco]; len(rs) > 0 && rs[0].Auth != "none" && rs[0].Auth != "" {
			out = append(out, rs[0])
		}
	}
	return out
}

// Credentials renders the credential files (spec §9.3) from each needed
// registry's secret value, keyed by registry id. A file goes whenever a
// variable in packages.env names it, header only if no value fits, so the
// tool reads an empty file rather than a missing one. problems says, by
// registry id, why a registry got nothing; it never holds a value.
func Credentials(profiles []Profile, registries []Registry, values map[string]string) ([]agentapi.Cred, map[string]error) {
	p := newPlan(profiles, registries)
	problems := map[string]error{}
	var out []agentapi.Cred
	head := "# " + p.header + "\n"
	if rs := p.netrcNeeds(); len(rs) > 0 {
		var b strings.Builder
		b.WriteString(head)
		for _, r := range rs {
			entry, err := netrcEntry(r, values, "")
			if err != nil {
				problems[r.ID] = err
				continue
			}
			b.WriteString(entry)
		}
		out = append(out, agentapi.Cred{Name: "netrc", Content: b.String()})
	}
	if rs := p.npmNeeds(); len(rs) > 0 {
		var b strings.Builder
		b.WriteString(head)
		for _, r := range rs {
			line, err := npmAuth(r, values)
			if err != nil {
				problems[r.ID] = err
				continue
			}
			b.WriteString(line)
		}
		out = append(out, agentapi.Cred{Name: "npmrc", Content: b.String()})
	}
	if rs := p.primaryNeeds("maven"); len(rs) > 0 {
		servers := ""
		if user, pass, err := basicPair(rs[0], values, "maven"); err != nil {
			problems[rs[0].ID] = err
		} else {
			servers = "  <servers>\n    <server>\n      <id>iglu-" + esc(rs[0].ID) + "</id>\n      <username>" + esc(user) + "</username>\n      <password>" + esc(pass) + "</password>\n    </server>\n  </servers>\n"
		}
		out = append(out, agentapi.Cred{Name: "maven", Content: "<!-- " + p.header + " -->\n" + mavenSettings(rs[0], p.text("maven", "mirror_of", "*"), servers)})
	}
	if rs := p.authed("nuget"); len(rs) > 0 {
		var b strings.Builder
		for _, r := range rs {
			user, pass, err := basicPair(r, values, "nuget")
			if err != nil {
				problems[r.ID] = err
				continue
			}
			name := xmlName(r.ID)
			b.WriteString("    <" + name + ">\n      <add key=\"Username\" value=\"" + esc(user) + "\" />\n      <add key=\"ClearTextPassword\" value=\"" + esc(pass) + "\" />\n    </" + name + ">\n")
		}
		creds := ""
		if b.Len() > 0 {
			creds = "  <packageSourceCredentials>\n" + b.String() + "  </packageSourceCredentials>\n"
		}
		out = append(out, agentapi.Cred{Name: "nuget", Content: "<!-- " + p.header + " -->\n" + nugetConfig(p.entries["nuget"], creds)})
	}
	if rs := p.authed("apt"); len(rs) > 0 {
		// No header: apt has no comments and would read its words as tokens.
		var b strings.Builder
		for _, r := range rs {
			entry, err := netrcEntry(r, values, aptMachine(r))
			if err != nil {
				problems[r.ID] = err
				continue
			}
			b.WriteString(entry)
		}
		out = append(out, agentapi.Cred{Name: "apt", Content: b.String()})
	}
	for _, r := range p.primaryNeeds("gradle", "cargo") {
		var content string
		var err error
		if r.Ecosystem == "gradle" {
			content, err = gradleProps(r, values)
			content = head + content
		} else {
			content, err = cargoToken(r, values)
		}
		if err != nil {
			problems[r.ID] = err
		}
		out = append(out, agentapi.Cred{Name: r.Ecosystem, Content: content})
	}
	return out, problems
}

// gradleProps is a Java properties file with the user and password, read
// by the init script; Gradle's Maven repositories take no token.
func gradleProps(r Registry, values map[string]string) (string, error) {
	user, pass, err := basicPair(r, values, "gradle")
	if err != nil {
		return "", err
	}
	return "username=" + propEscape(user) + "\npassword=" + propEscape(pass) + "\n", nil
}

// basicPair is a basic secret's user and password, for tools that take no
// token.
func basicPair(r Registry, values map[string]string, tool string) (string, string, error) {
	v, ok := values[r.ID]
	if !ok {
		return "", "", errNoValue
	}
	if r.Auth != "basic" {
		return "", "", fmt.Errorf("%s takes a basic secret, user:password", tool)
	}
	return userPass(v)
}

// xmlName is a registry id as an element name, as NuGet encodes a source's
// key (XmlConvert.EncodeLocalName): ids are lower-case letters, digits and
// dashes, so only a leading digit needs encoding.
func xmlName(id string) string {
	if id != "" && id[0] >= '0' && id[0] <= '9' {
		return fmt.Sprintf("_x%04X_", id[0]) + id[1:]
	}
	return id
}

// propEscape escapes a properties value: backslashes, and anything beyond
// ASCII, since Properties.load reads ISO-8859-1.
func propEscape(s string) string {
	var b strings.Builder
	for _, u := range utf16.Encode([]rune(s)) {
		switch {
		case u == '\\':
			b.WriteString(`\\`)
		case u > 0x7e:
			fmt.Fprintf(&b, `\u%04x`, u)
		default:
			b.WriteRune(rune(u))
		}
	}
	return b.String()
}

// cargoToken is what cargo sends as the Authorization header: a bearer
// token as it is, a basic secret as Basic and its base64.
func cargoToken(r Registry, values map[string]string) (string, error) {
	v, ok := values[r.ID]
	if !ok {
		return "", errNoValue
	}
	switch r.Auth {
	case "bearer":
		if strings.ContainsFunc(v, func(c rune) bool { return c <= ' ' || c == 0x7f }) {
			return "", errors.New("the secret must be one line without spaces")
		}
		return v, nil
	case "basic":
		if _, _, err := userPass(v); err != nil {
			return "", err
		}
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(v)), nil
	}
	return "", errors.New("cargo takes a basic or bearer secret, not netrc")
}

var errNoValue = errors.New("its secret was not read")

// userPass splits a basic secret, user:password; neither part may hold
// space, which would end a netrc token, or a control character.
func userPass(v string) (string, string, error) {
	user, pass, ok := strings.Cut(v, ":")
	if !ok || user == "" || pass == "" || strings.ContainsFunc(v, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return "", "", errors.New("a basic secret must be user:password, without spaces")
	}
	return user, pass, nil
}

// aptMachine is how apt's auth.conf names a registry: with its scheme,
// without which apt matches https only, and its path, so the entry stays
// with that repository.
func aptMachine(r Registry) string {
	u, err := url.Parse(r.URL)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host + strings.TrimSuffix(u.EscapedPath(), "/")
}

// netrcEntry is a registry's netrc lines; machine names it, the host if
// empty.
func netrcEntry(r Registry, values map[string]string, machine string) (string, error) {
	v, ok := values[r.ID]
	if !ok {
		return "", errNoValue
	}
	switch r.Auth {
	case "basic":
		user, pass, err := userPass(v)
		if err != nil {
			return "", err
		}
		if machine == "" {
			u, err := url.Parse(r.URL)
			if err != nil {
				return "", err
			}
			machine = u.Hostname()
		}
		return fmt.Sprintf("machine %s login %s password %s\n", machine, user, pass), nil
	case "netrc":
		if strings.ContainsFunc(v, func(c rune) bool { return c != '\n' && c != '\t' && isControl(c) }) {
			return "", errors.New("a netrc secret must be text")
		}
		return strings.TrimRight(v, "\n") + "\n", nil
	}
	return "", fmt.Errorf("%s gives no netrc entry; use basic or netrc for %s", r.Auth, r.Ecosystem)
}

// npmAuth is the line that gives npm the registry's credential, keyed by
// the registry's address without its scheme, as npm matches it.
func npmAuth(r Registry, values map[string]string) (string, error) {
	v, ok := values[r.ID]
	if !ok {
		return "", errNoValue
	}
	if strings.ContainsFunc(v, func(c rune) bool { return c <= ' ' || c == 0x7f }) {
		return "", errors.New("the secret must be one line without spaces")
	}
	u, err := url.Parse(r.URL)
	if err != nil {
		return "", err
	}
	key := "//" + u.Host + strings.TrimSuffix(u.EscapedPath(), "/") + "/:"
	switch r.Auth {
	case "bearer":
		return key + "_authToken=" + v + "\n", nil
	case "basic":
		if _, _, err := userPass(v); err != nil {
			return "", err
		}
		return key + "_auth=" + base64.StdEncoding.EncodeToString([]byte(v)) + "\n", nil
	}
	return "", errors.New("npm takes a basic or bearer secret, not netrc")
}

// Mask stands in for a secret in the admin preview.
const Mask = "********"

// MaskedCredentials renders the credential files as Credentials would, with
// every secret masked, so an admin can check them without reading a
// vault (spec §9.3). A registry that would get nothing says why in a
// comment.
func MaskedCredentials(profiles []Profile, registries []Registry) []agentapi.Cred {
	needs := CredentialNeeds(profiles, registries)
	values := map[string]string{}
	for _, r := range needs {
		switch r.Auth {
		case "netrc":
			values[r.ID] = "# " + r.ID + ": the netrc lines from its secret " + r.SecretName
		case "basic":
			values[r.ID] = Mask + ":" + Mask
		default:
			values[r.ID] = Mask
		}
	}
	creds, problems := Credentials(profiles, registries, values)
	encoded := base64.StdEncoding.EncodeToString([]byte(Mask + ":" + Mask))
	for i := range creds {
		c := &creds[i]
		c.Content = strings.ReplaceAll(c.Content, encoded, Mask)
		for _, r := range needs {
			if err := problems[r.ID]; err != nil && (c.Name == "npmrc") == (r.Ecosystem == "npm") {
				c.Content += "# " + r.ID + ": " + err.Error() + "\n"
			}
		}
	}
	return creds
}
