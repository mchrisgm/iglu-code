package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"

	"github.com/oschwald/maxminddb-golang/v2"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// SignIn records an attempt to sign in for the rule about them (spec §17.1):
// the range it came from, not the address, and the country if a GeoIP file
// tells. outcome is the audit log's; user is empty when nobody signed in.
func (s *Service) SignIn(ctx context.Context, provider, outcome, user string, from netip.Addr) error {
	if outcome != audit.Success && outcome != audit.Denied {
		outcome = "failure"
	}
	country := ""
	if s.Country != nil {
		country = s.Country(from)
	}
	if err := store.New(s.db).RecordSignIn(ctx, store.RecordSignInParams{At: at(s.Now().UTC()), UserID: uuid(user), Provider: provider, Outcome: outcome,
		Network: network(from), Country: country}); err != nil {
		return fmt.Errorf("alerts: sign-in: %w", err)
	}
	return nil
}

// network is the range an address is judged by: a provider hands people new
// addresses of the same few /16s, or of one IPv6 /32.
func network(addr netip.Addr) string {
	addr = addr.Unmap()
	bits := 32
	if addr.Is4() {
		bits = 16
	}
	p, err := addr.WithZone("").Prefix(bits)
	if err != nil || !p.IsValid() {
		return "unknown"
	}
	return p.String()
}

// Countries reads a GeoIP country database (.mmdb: MaxMind's GeoLite2 and
// DB-IP's free file both have country.iso_code) and returns what looks an
// address up in it, as a two-letter code or empty. The file is read once, so
// a new one takes a restart.
func Countries(file string) (func(netip.Addr) string, error) {
	db, err := maxminddb.Open(file)
	if err != nil {
		return nil, fmt.Errorf("alerts: GeoIP file: %w", err)
	}
	return func(addr netip.Addr) string {
		if !addr.IsValid() {
			return ""
		}
		var code string
		if err := db.Lookup(addr.Unmap()).DecodePath(&code, "country", "iso_code"); err != nil {
			slog.Warn("a country could not be looked up", "event", "alerts.geoip_failed", "error", err.Error())
			return ""
		}
		return code
	}, nil
}
