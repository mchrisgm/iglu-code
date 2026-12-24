// Package egress is the egress proxy's policy layer (§7.5): it decides, per
// igloo, which hosts and ports a CONNECT or plain HTTP request may reach.
package egress

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// Deny reasons, logged with every refused request.
const (
	DenyBadHost        = "bad_host"
	DenyIPLiteral      = "ip_literal"
	DenyBlocklist      = "blocklisted"
	DenyPublicRegistry = "public_registry_blocked"
	DenyNotAllowed     = "not_allowed"
	DenyMode           = "unknown_mode"
	DenyAIProvider     = "ai_provider_not_chosen"
)

// MandatoryDefaults are allowed in allowlist mode whatever the settings say.
// The Debian security mirror is also reached over plain HTTP by apt. With no
// network access an igloo gets only the hosts of Rules.SCM (§7.5 none).
var MandatoryDefaults = []string{
	"github.com", "*.githubusercontent.com",
	"security.debian.org", "security.debian.org:80",
}

// MicrosoftHosts are allowed with them while Microsoft sign-in is set up,
// which Azure DevOps needs (extension spec §38.3).
var MicrosoftHosts = []string{"dev.azure.com", "*.visualstudio.com", "login.microsoftonline.com"}

// Rules is one igloo's egress policy, built from its stored settings, its
// owner's entitlements and the global egress settings.
type Rules struct {
	Mode             string   // none | allowlist | open
	NoMicrosoft      bool     // Microsoft sign-in is not set up, so its hosts are no default
	SCM              []string // none mode: the hosts of the igloo's repository providers
	Domains          []string // allowlist mode: egress sets and extra domains, as host or host:port
	Always           []string // allowed in every mode, such as Iglu's own host
	Blocklist        []string // global: refused in every mode, before anything else
	Registries       []string // global: the public package registries
	PublicRegistries bool     // packages.allow_public_registries
	// AIOpen are the domains of the AI providers the igloo reaches, allowed
	// in every mode; AIClosed every other catalogue provider's, refused in
	// every mode (spec §12.11).
	AIOpen, AIClosed []string
	// Data is the HTTPS targets of the igloo's attached data sources
	// (§8.6), allowed in every mode; they may resolve to internal addresses
	// inside DataNetworks (DATA_ALLOWED_CIDRS).
	Data         []string
	DataNetworks []netip.Prefix
	// DataSource is the slug of the source each entry of Data belongs to.
	DataSource map[string]string
	// Collab is the collaboration server while someone is invited into the
	// igloo (spec §12.19), exactly as host:port. It usually runs on Iglu's own
	// host, so it may resolve to addresses that no other rule opens.
	Collab []string
	// Internal is the igloo's own registry and AI provider hosts, which may
	// resolve to internal addresses inside InternalNetworks
	// (network.internal_service_cidrs). It allows nothing by itself.
	Internal         []string
	InternalNetworks []netip.Prefix
}

// Allows reports whether host:port may be reached, and why not when it may
// not. An entry without a port means 443; open mode allows 443 and 80.
func (r Rules) Allows(host string, port int) (bool, string) {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if a, ok := literal(host); ok {
		// Only an attached data source, a profile registry or the collaboration
		// server given by address (§7.5); the address is still checked before
		// it is dialled.
		if listed(r.Data, a, port) || listed(r.Always, a, port) || listed(r.Collab, a, port) {
			return true, ""
		}
		return false, DenyIPLiteral
	}
	if host == "" || strings.ContainsAny(host, "/@:[] ") {
		return false, DenyBadHost
	}
	if matchAny(r.Blocklist, host, port, true) {
		return false, DenyBlocklist
	}
	if matchAny(r.AIOpen, host, port, false) {
		return true, ""
	}
	if matchAny(r.AIClosed, host, port, true) {
		return false, DenyAIProvider
	}
	if !r.PublicRegistries && matchAny(r.Registries, host, port, true) {
		return false, DenyPublicRegistry
	}
	if matchAny(r.Always, host, port, false) || matchAny(r.Data, host, port, false) || matchAny(r.Collab, host, port, false) {
		return true, ""
	}
	switch r.Mode {
	case "none":
		if matchAny(r.SCM, host, port, false) {
			return true, ""
		}
	case "allowlist":
		if matchAny(MandatoryDefaults, host, port, false) || !r.NoMicrosoft && matchAny(MicrosoftHosts, host, port, false) || matchAny(r.Domains, host, port, false) {
			return true, ""
		}
	case "open":
		if port == 443 || port == 80 {
			return true, ""
		}
	default:
		return false, DenyMode
	}
	return false, DenyNotAllowed
}

// matchAny reports whether any entry covers host and port. anyPort makes an
// entry without a port match every port, as block lists should.
func matchAny(entries []string, host string, port int, anyPort bool) bool {
	for _, e := range entries {
		name, want := e, 443
		if i := strings.LastIndexByte(e, ':'); i > 0 {
			p, err := strconv.Atoi(e[i+1:])
			if err != nil {
				continue
			}
			name, want = e[:i], p
		} else if anyPort {
			want = port
		}
		if want == port && matchHost(strings.ToLower(name), host) {
			return true
		}
	}
	return false
}

// matchHost matches a name or a "*." wildcard, which covers subdomains at any
// depth but not the apex.
func matchHost(pattern, host string) bool {
	if rest, ok := strings.CutPrefix(pattern, "*."); ok {
		return strings.HasSuffix(host, "."+rest)
	}
	return pattern == host
}

// internalAllowed reports whether host may resolve to the internal address
// a: an attached data source's target inside the data networks, or one of
// the igloo's registry or AI provider hosts inside the internal service
// networks. A name a domain set or an extra domain allows is neither.
func (r Rules) internalAllowed(host string, port int, a netip.Addr) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	within := func(networks []netip.Prefix) bool {
		return slices.ContainsFunc(networks, func(p netip.Prefix) bool { return p.Contains(a.Unmap()) })
	}
	return covers(r.Data, host, port) && within(r.DataNetworks) || covers(r.Internal, host, port) && within(r.InternalNetworks)
}

// Source is the slug of the attached data source at host:port, or nothing.
func (r Rules) Source(host string, port int) string {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, e := range r.Data {
		if covers([]string{e}, host, port) {
			return r.DataSource[e]
		}
	}
	return ""
}

// covers reports whether an entry is host:port, a name or an address.
func covers(entries []string, host string, port int) bool {
	if a, ok := literal(host); ok {
		return listed(entries, a, port)
	}
	return matchAny(entries, host, port, false)
}

// literal reads host as an IP address, with or without brackets.
func literal(host string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	return a, err == nil
}

// listed reports whether an entry is exactly this address and port.
func listed(entries []string, a netip.Addr, port int) bool {
	return slices.ContainsFunc(entries, func(e string) bool {
		if ap, err := netip.ParseAddrPort(e); err == nil {
			return ap.Addr() == a && int(ap.Port()) == port
		}
		b, err := netip.ParseAddr(e)
		return err == nil && b == a && port == 443
	})
}
