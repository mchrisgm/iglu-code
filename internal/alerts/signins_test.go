package alerts

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

// geoip is a GeoIP country file that knows one half of IPv4, as MaxMind's
// format description lays it out: a search tree of one node, the data and
// what describes them.
func geoip(t *testing.T) string {
	t.Helper()
	text := func(s string) []byte { return append([]byte{0x40 | byte(len(s))}, s...) } //nolint:gosec // G115: short
	var b bytes.Buffer
	b.Write([]byte{0, 0, 17, 0, 0, 1}) // 0.0.0.0/1: the data's first byte; the rest: nothing
	b.Write(make([]byte, 16))
	b.WriteByte(0xE1) // {"country": {"iso_code": "GB"}}
	b.Write(text("country"))
	b.WriteByte(0xE1)
	b.Write(text("iso_code"))
	b.Write(text("GB"))
	b.WriteString("\xab\xcd\xefMaxMind.com")
	b.WriteByte(0xE7)
	for _, m := range []struct {
		key   string
		value []byte
	}{
		{"node_count", []byte{0xC1, 1}}, {"record_size", []byte{0xA1, 24}}, {"ip_version", []byte{0xA1, 4}},
		{"database_type", text("Test-Country")}, {"build_epoch", []byte{0x01, 0x02, 1}},
		{"binary_format_major_version", []byte{0xA1, 2}}, {"binary_format_minor_version", []byte{0xA0}},
	} {
		b.Write(text(m.key))
		b.Write(m.value)
	}
	file := filepath.Join(t.TempDir(), "country.mmdb")
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestASignInKeepsItsRangeAndCountry(t *testing.T) {
	f := newFixture(t)
	country, err := Countries(geoip(t))
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Country = country
	for _, c := range []struct{ addr, outcome, user, want string }{
		{"81.2.69.142", "success", f.owner, "81.2.0.0/16 GB success true"},
		{"::ffff:81.2.69.142", "denied", "", "81.2.0.0/16 GB denied false"},
		{"203.0.113.9", "failure", "", "203.0.0.0/16  failure false"},
		{"2001:db8:1::1", "failure", "", "2001:db8::/32  failure false"},
		{"", "failure", "", "unknown  failure false"},
	} {
		addr, _ := netip.ParseAddr(c.addr)
		if err := f.svc.SignIn(t.Context(), "microsoft", c.outcome, c.user, addr); err != nil {
			t.Fatal(err)
		}
		if got := f.row(t, `SELECT network || ' ' || country || ' ' || outcome || ' ' || (user_id IS NOT NULL) FROM sign_in_events ORDER BY id DESC LIMIT 1`); got != c.want {
			t.Errorf("%s: %q, want %q", c.addr, got, c.want)
		}
	}
	if _, err := Countries(filepath.Join(t.TempDir(), "none.mmdb")); err == nil {
		t.Error("a missing file was accepted")
	}
}
