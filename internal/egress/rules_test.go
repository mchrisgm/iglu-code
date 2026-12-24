package egress

import (
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/source"
)

var registries = []string{"pypi.org", "files.pythonhosted.org", "registry.npmjs.org", "marketplace.visualstudio.com"}

func TestRulesFollowTheNetworkMode(t *testing.T) {
	none := Rules{Mode: "none", SCM: slices.Concat(providerHosts[source.GitHub], providerHosts[source.AzureDevOps])}
	blank := Rules{Mode: "none"}
	allow := Rules{Mode: "allowlist", Domains: []string{"docs.python.org", "*.example.com", "git.example.org:8443"}}
	open := Rules{Mode: "open", Blocklist: []string{"*.pastebin.com"}, Registries: registries}
	noMicrosoft := Rules{Mode: "allowlist", NoMicrosoft: true}
	for _, c := range []struct {
		name  string
		rules Rules
		host  string
		port  int
		want  bool
	}{
		{"none: source control still works", none, "github.com", 443, true},
		{"none: Azure DevOps", none, "dev.azure.com", 443, true},
		{"none: raw GitHub content", none, "objects.githubusercontent.com", 443, true},
		{"none: an igloo with no repository needs no source control", blank, "github.com", 443, false},
		{"none: anything else", none, "docs.python.org", 443, false},
		{"none: the sign-in host is not source control", none, "login.microsoftonline.com", 443, false},
		{"allowlist: a listed domain", allow, "docs.python.org", 443, true},
		{"allowlist: case and a trailing dot", allow, "Docs.Python.org.", 443, true},
		{"allowlist: a wildcard's subdomain", allow, "api.example.com", 443, true},
		{"allowlist: a wildcard's deeper subdomain", allow, "a.b.example.com", 443, true},
		{"allowlist: not the wildcard's apex", allow, "example.com", 443, false},
		{"allowlist: not a lookalike", allow, "badexample.com", 443, false},
		{"allowlist: the mandatory defaults", allow, "login.microsoftonline.com", 443, true},
		{"allowlist without Microsoft: not its sign-in", noMicrosoft, "login.microsoftonline.com", 443, false},
		{"allowlist without Microsoft: not Azure DevOps", noMicrosoft, "dev.azure.com", 443, false},
		{"allowlist without Microsoft: GitHub", noMicrosoft, "github.com", 443, true},
		{"allowlist: the Debian security mirror over plain HTTP", allow, "security.debian.org", 80, true},
		{"allowlist: an unlisted domain", allow, "pypi.org", 443, false},
		{"allowlist: a listed domain on another port", allow, "docs.python.org", 8443, false},
		{"allowlist: a port listed with its host", allow, "git.example.org", 8443, true},
		{"allowlist: a host listed with a port is not on 443", allow, "git.example.org", 443, false},
		{"open: anything", open, "news.example.org", 443, true},
		{"open: not the blocklist", open, "x.pastebin.com", 443, false},
		{"open: public registries stay blocked", open, "pypi.org", 443, false},
		{"open: npm too", open, "registry.npmjs.org", 443, false},
		{"open: plain HTTP", open, "news.example.org", 80, true},
		{"open: only 443 and 80", open, "news.example.org", 22, false},
		{"an unknown mode allows nothing", Rules{Mode: "wide"}, "github.com", 443, false},
		{"an IP literal is refused", open, "93.184.216.34", 443, false},
		{"an IPv6 literal is refused", open, "[2606:2800:220:1::]", 443, false},
		{"an empty host", open, "", 443, false},
	} {
		ok, reason := c.rules.Allows(c.host, c.port)
		if ok != c.want {
			t.Errorf("%s: Allows(%q, %d) = %v (%s)", c.name, c.host, c.port, ok, reason)
		}
		if !ok && reason == "" {
			t.Errorf("%s: a denial without a reason", c.name)
		}
	}
}

func TestPublicRegistriesCanBeAllowed(t *testing.T) {
	r := Rules{Mode: "open", Registries: registries, PublicRegistries: true}
	if ok, reason := r.Allows("files.pythonhosted.org", 443); !ok {
		t.Errorf("allowed public registries: %s", reason)
	}
	r = Rules{Mode: "allowlist", Domains: []string{"pypi.org"}, Registries: registries}
	if ok, _ := r.Allows("pypi.org", 443); ok {
		t.Error("a public registry listed by hand got through with public registries off")
	}
	if ok, reason := r.Allows("marketplace.visualstudio.com", 443); ok || reason != "public_registry_blocked" {
		t.Errorf("a public registry under a mandatory wildcard: %v %q", ok, reason)
	}
	r.Blocklist = []string{"github.com"}
	if ok, _ := r.Allows("github.com", 443); ok {
		t.Error("the blocklist does not win over the mandatory defaults")
	}
}

func TestAttachedDataIsAllowedInEveryMode(t *testing.T) {
	for _, mode := range []string{"none", "allowlist", "open"} {
		r := Rules{Mode: mode, Data: []string{"api.firm.example", "warehouse.firm.example:8443"}, Blocklist: []string{"warehouse.firm.example"}}
		if ok, why := r.Allows("api.firm.example", 443); !ok {
			t.Errorf("%s: an attached source refused: %s", mode, why)
		}
		if ok, _ := r.Allows("api.firm.example", 8080); ok && mode != "open" {
			t.Errorf("%s: another port allowed", mode)
		}
		if ok, why := r.Allows("warehouse.firm.example", 8443); ok || why != DenyBlocklist {
			t.Errorf("%s: the block list comes first, got %v %s", mode, ok, why)
		}
	}
}

// §7.5: an IP literal passes only on an exact match with a data source or a
// profile registry.
func TestAnIPLiteralPassesOnlyWhenListedExactly(t *testing.T) {
	r := Rules{Mode: "open", Domains: []string{"10.0.0.7"},
		Always: []string{"10.0.0.5", entryOf("https://[fd00::5]:8443/pypi/"), entryOf("http://10.0.0.6/")},
		Data:   []string{"93.184.216.34:8443"}, Internal: []string{"10.0.0.5"}}
	for _, tc := range []struct {
		host string
		port int
		ok   bool
	}{
		{"10.0.0.5", 443, true}, {"10.0.0.5", 80, false}, {"fd00::5", 8443, true}, {"[fd00::5]", 8443, true}, {"fd00::5", 443, false},
		{"10.0.0.6", 80, true}, {"93.184.216.34", 8443, true}, {"93.184.216.34", 443, false},
		{"10.0.0.7", 443, false},        // a domain list is no allowed set
		{"::ffff:10.0.0.5", 443, false}, // exact
		{"10.0.0.50", 443, false}, {"8.8.8.8", 443, false},
	} {
		if ok, why := r.Allows(tc.host, tc.port); ok != tc.ok || (!ok && why != DenyIPLiteral) {
			t.Errorf("%s:%d = %v %q", tc.host, tc.port, ok, why)
		}
	}
}

// §19.5: a connection is counted against the data source whose target it is.
func TestATargetBelongsToItsDataSource(t *testing.T) {
	r := Rules{Mode: "open", Data: []string{"api.firm.example", "10.20.1.5:8443"},
		DataSource: map[string]string{"api.firm.example": "prices", "10.20.1.5:8443": "ticks"}}
	for _, tc := range []struct {
		host string
		port int
		want string
	}{
		{"API.firm.example.", 443, "prices"}, {"10.20.1.5", 8443, "ticks"},
		{"api.firm.example", 8443, ""}, {"10.20.1.5", 443, ""}, {"github.com", 443, ""},
	} {
		if got := r.Source(tc.host, tc.port); got != tc.want {
			t.Errorf("%s:%d = %q, want %q", tc.host, tc.port, got, tc.want)
		}
	}
}
