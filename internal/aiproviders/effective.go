package aiproviders

import "slices"

// Reachable are the providers an igloo reaches (spec §12.11): those its
// owner chose that are enabled, that the owner's policies still allow, and,
// in gateway-only mode, that go through the gateway.
func Reachable(all []Provider, chosen, entitled []string, gatewayOnly bool) []Provider {
	var out []Provider
	for _, p := range all {
		if p.Enabled && slices.Contains(chosen, p.ID) && slices.Contains(entitled, p.ID) && (p.ViaGateway || !gatewayOnly) {
			out = append(out, p)
		}
	}
	return out
}

// Domains splits the catalogue's domains for the egress proxy: open are the
// reachable providers' domains, closed every other provider's, so a
// provider nobody chose stays blocked in every network mode, even where an
// egress set or open mode would otherwise let it through.
func Domains(all, reachable []Provider) (open, closed []string) {
	for _, p := range reachable {
		open = append(open, p.EgressDomains...)
	}
	for _, p := range all {
		if !slices.ContainsFunc(reachable, func(r Provider) bool { return r.ID == p.ID }) {
			closed = append(closed, p.EgressDomains...)
		}
	}
	return open, closed
}

// Extensions are the editor extensions the reachable providers add to the
// extension allowlist.
func Extensions(reachable []Provider) []string {
	var out []string
	for _, p := range reachable {
		for _, x := range p.ExtensionIDs {
			if !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	return out
}

// Choosable are the providers a person may pick for an igloo: enabled,
// allowed by their policies and, in gateway-only mode, through the gateway.
func Choosable(all []Provider, entitled []string, gatewayOnly bool) []Provider {
	var out []Provider
	for _, p := range all {
		if p.Enabled && slices.Contains(entitled, p.ID) && (p.ViaGateway || !gatewayOnly) {
			out = append(out, p)
		}
	}
	return out
}
