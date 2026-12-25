package home

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// shared is what carriers and VPNs such as Tailscale give out (RFC 6598).
var shared = netip.MustParsePrefix("100.64.0.0/10")

// Near says whether a request comes from the home network, or from a VPN into
// it (extension spec §44.2). One that a proxy forwards has to be near all the
// way: whatever address a proxy names may be a visitor's from the internet, and
// the first one is only what the sender claims. No proxy has to be trusted for
// this, because a name can only take the right away.
func Near(r *http.Request) bool {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	own := ownNetworks()
	if !near(peer.Addr(), own) {
		return false
	}
	for _, from := range forwarders(r.Header) {
		addr, err := netip.ParseAddr(from)
		if err != nil || !near(addr, own) {
			return false
		}
	}
	return true
}

// near is Near for one address, on a server with the addresses own.
func near(addr netip.Addr, own []netip.Prefix) bool {
	addr = addr.Unmap()
	if addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || shared.Contains(addr) {
		return true
	}
	// Devices at home have public IPv6 addresses too, in the network that the
	// provider gave the home. A public IPv4 network has strangers in it.
	if addr.Is6() {
		for _, o := range own {
			if o.Addr().Is6() && o.Bits() >= 64 && o.Masked().Contains(addr) {
				return true
			}
		}
	}
	return false
}

func ownNetworks() []netip.Prefix {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var own []netip.Prefix
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			own = append(own, p)
		}
	}
	return own
}

// forwarders are the addresses that proxies say a request came through.
func forwarders(h http.Header) []string {
	var out []string
	for _, entry := range strings.Split(strings.Join(h.Values("X-Forwarded-For"), ","), ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			out = append(out, entry)
		}
	}
	for _, part := range strings.FieldsFunc(strings.Join(h.Values("Forwarded"), ","), func(r rune) bool { return r == ',' || r == ';' }) {
		name, value, _ := strings.Cut(strings.TrimSpace(part), "=")
		if !strings.EqualFold(name, "for") {
			continue
		}
		value = strings.Trim(value, `"`)
		if host, _, err := net.SplitHostPort(value); err == nil {
			value = host
		}
		out = append(out, strings.Trim(value, "[]"))
	}
	return out
}

// LocalName says whether a Host header is an address or a name that only a home
// network gives out. A page on the internet can make its own name point at the
// home network and so reach Iglu as its own origin (DNS rebinding), but it
// cannot make a browser send one of these (extension spec §45.2).
func LocalName(host string) bool {
	u, err := url.Parse("http://" + host)
	if err != nil || u.Host != host || u.Hostname() == "" {
		return false
	}
	name := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if _, err := netip.ParseAddr(name); err == nil || !strings.Contains(name, ".") {
		return true
	}
	for _, zone := range []string{".local", ".lan", ".home", ".internal", ".home.arpa", ".localhost"} {
		if strings.HasSuffix(name, zone) {
			return true
		}
	}
	return false
}
