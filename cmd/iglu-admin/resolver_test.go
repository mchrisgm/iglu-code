package main

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// §7.4: the resolver's internal names come from the catalogue.
func TestUnboundNamesAreTheDirectHostsOfEnabledSources(t *testing.T) {
	src := func(typ string, enabled bool, targets ...datasources.Target) datasources.Source {
		return datasources.Source{Type: typ, Enabled: enabled, Targets: targets}
	}
	got := unboundNames([]datasources.Source{
		src("postgres", true, datasources.Target{Host: "DB.firm.example", Port: 5432}),
		src("mssql", true, datasources.Target{Host: "db.firm.example", Port: 1433}, datasources.Target{Host: "10.20.1.5", Port: 1433}),
		src("http_api", true, datasources.Target{Host: "api.firm.example", Port: 443, Proxied: true}),
		src("smb", true, datasources.Target{Host: "files.firm.example", Port: 445}),
		src("postgres", false, datasources.Target{Host: "off.firm.example", Port: 5432}),
		src("postgres", true, datasources.Target{Host: "evil\"\n  local-zone: x", Port: 5432}),
	}, []netip.Addr{netip.MustParseAddr("10.0.0.53")})
	want := `server:
    private-domain: "db.firm.example."
    domain-insecure: "db.firm.example."
forward-zone:
    name: "db.firm.example."
    forward-addr: 10.0.0.53
`
	if !strings.HasSuffix(got, want) || strings.Count(got, "forward-zone") != 1 {
		t.Errorf("got:\n%s", got)
	}
}

func TestResolverConfigReadsTheCatalogue(t *testing.T) {
	url := databaseWithToken(t)
	pool, err := store.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var owner string
	if err := pool.QueryRow(t.Context(), `INSERT INTO users (display_name) VALUES ('Olga') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if _, err := datasources.NewCatalog(pool, func() []netip.Prefix { return nil }).Create(t.Context(), "warehouse", datasources.Draft{
		Name: "Warehouse", Type: "postgres", Environment: "uat", Classification: "internal", Owners: []string{owner},
		Config: datasources.Config{Host: "db.firm.example", Database: "w"}, AuthModes: []string{"user_password"}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	code, out, errs := admin(map[string]string{"IGLU_DATABASE_URL": url}, "resolver-config", "-forward", "10.0.0.53")
	if code != 0 || !strings.Contains(out, `name: "db.firm.example."`) {
		t.Fatalf("exit %d\n%s%s", code, out, errs)
	}
}

func TestResolverConfigNeedsTheInternalDNSServer(t *testing.T) {
	for _, args := range [][]string{{"resolver-config"}, {"resolver-config", "-forward", "dns.firm.example"}} {
		if code, _, _ := admin(map[string]string{}, args...); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}
