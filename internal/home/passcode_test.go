package home

import (
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestAPasscodeThatIsEasyToGuessIsRefused(t *testing.T) {
	for passcode, want := range map[string]bool{
		"246810": true, "my igloo": true, "ένας χειμώνας": true, "aabbcc": true, "131313": true,
		"": false, "12345": false, "ab cd": false, // too short
		"000000": false, "zzzzzzzz": false, // one character
		"123456": false, "654321": false, "abcdefg": false, "3456789": false, // a run
		strings.Repeat("snow ", 20): false, // longer than bcrypt reads
		"iglu\x00iglu":              false,
	} {
		if err := CheckPasscode(passcode); (err == nil) != want {
			t.Errorf("CheckPasscode(%q) = %v, want it accepted: %v", passcode, err, want)
		}
	}
}

func TestOnlyDevicesOfThePrivateNetworkAreNear(t *testing.T) {
	own := []netip.Prefix{netip.MustParsePrefix("192.168.1.10/24"), netip.MustParsePrefix("2001:db8:7:1::10/64"), netip.MustParsePrefix("198.51.100.7/24")}
	for from, want := range map[string]bool{
		"192.168.1.20": true, "10.4.5.6": true, "172.20.0.9": true, "127.0.0.1": true, "::1": true, "fe80::1": true, "fd12::3": true,
		"100.101.102.103":        true,  // Tailscale
		"::ffff:192.168.1.20":    true,  // IPv4 in IPv6
		"2001:db8:7:1::99":       true,  // the same home network: homes get public IPv6 addresses
		"2001:db8:7:2::99":       false, // another customer of the provider
		"198.51.100.8":           false, // a neighbour of a rented server
		"203.0.113.5":            false,
		"::ffff:203.0.113.5":     false,
		"100.128.0.1":            false,
		"169.254.169.254":        true,
		"2606:4700:4700:0::1111": false,
	} {
		if got := near(netip.MustParseAddr(from), own); got != want {
			t.Errorf("near(%s) = %v, want %v", from, got, want)
		}
	}
	if near(netip.Addr{}, own) {
		t.Error("an unknown address is near")
	}
}

func TestARequestThatAProxyForwardsIsAsFarAsTheFarthestItNames(t *testing.T) {
	for _, c := range []struct {
		remote    string
		forwarded []string
		want      bool
	}{
		{"192.168.1.20:5000", nil, true},
		{"203.0.113.5:5000", nil, false},
		{"192.168.1.2:5000", []string{"192.168.1.30"}, true},
		{"192.168.1.2:5000", []string{"203.0.113.5"}, false},
		{"192.168.1.2:5000", []string{"192.168.1.5, 203.0.113.5"}, false}, // the first one is the sender's own claim
		{"192.168.1.2:5000", []string{"203.0.113.5", "192.168.1.5"}, false},
		{"192.168.1.2:5000", []string{"somebody"}, false},
		{"203.0.113.5:5000", []string{"192.168.1.5"}, false},
		{"nonsense", nil, false},
	} {
		r := &http.Request{RemoteAddr: c.remote, Header: http.Header{}}
		for _, f := range c.forwarded {
			r.Header.Add("X-Forwarded-For", f)
		}
		if got := Near(r); got != c.want {
			t.Errorf("Near(%s, X-Forwarded-For %q) = %v, want %v", c.remote, c.forwarded, got, c.want)
		}
	}
	r := &http.Request{RemoteAddr: "192.168.1.2:5000", Header: http.Header{"Forwarded": {"for=203.0.113.5;proto=https"}}}
	if Near(r) {
		t.Error("a proxy that says Forwarded was not heard")
	}
}

func TestTheFirstStartAnswersToNamesOfTheHomeNetworkOnly(t *testing.T) {
	for host, want := range map[string]bool{
		"192.168.1.10:8787": true, "[fd12::3]:8787": true, "[fd12::3]": true, "10.0.0.5": true, "iglu": true, "iglu:8787": true, "IGLU.local": true, "iglu.lan": true,
		"iglu.home": true, "iglu.internal:8787": true, "iglu.home.arpa": true, "localhost:8787": true, "iglu.localhost": true,
		"": false, "evil.example.com": false, "evil.example.com:8787": false, "local": true, "x.local.example.com": false, "iglu.local.": true,
		"user@iglu": false, "iglu/evil": false, ":8787": false, "iglu:80:80": false,
	} {
		if got := LocalName(host); got != want {
			t.Errorf("LocalName(%q) = %v, want %v", host, got, want)
		}
	}
}
